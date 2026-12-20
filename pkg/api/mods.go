package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/dm0275/mcrun/pkg/mods"
)

func (s *Server) handleModrinth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	q := r.URL.Query()
	target := mods.Target{Loader: q.Get("loader"), GameVersion: q.Get("gameVersion")}
	if err := target.Validate(); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	var data any
	var err error
	switch r.URL.Path {
	case "/mods/modrinth/search":
		query := strings.TrimSpace(q.Get("q"))
		if query == "" || len(query) > 256 {
			writeError(w, 400, "enter a search term up to 256 bytes")
			return
		}
		data, err = s.catalog.Search(ctx, target, query)
	case "/mods/modrinth/versions":
		id := q.Get("projectId")
		if !mods.ValidIdentifier(id) {
			writeError(w, 400, "invalid project ID")
			return
		}
		data, err = s.catalog.Versions(ctx, target, id)
	default:
		writeError(w, 404, "unknown catalog action")
		return
	}
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, data)
}

func modLimit() (int64, error) {
	value := os.Getenv("MCRUN_MOD_MAX_UPLOAD_MIB")
	if value == "" {
		return 128 << 20, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 512 {
		return 0, errors.New("MCRUN_MOD_MAX_UPLOAD_MIB must be between 1 and 512")
	}
	return int64(n) << 20, nil
}

// Multipart requests carry the same JSON config plus browser-selected files.
// The HTTP server cleans up temporary multipart files after this request.
func (s *Server) decodeServerForm(w http.ResponseWriter, r *http.Request, world string, dest any) ([]mods.Spec, bool) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	// A third-party browser form can submit multipart data to a LAN address.
	// Require a header that forces a CORS preflight on cross-origin requests.
	if r.Header.Get("Origin") != "" && kind != "application/json" && r.Header.Get("X-Mcrun-Upload") != "1" {
		writeError(w, http.StatusForbidden, "submit uploads through the mcrun dashboard")
		return nil, false
	}
	if kind != "multipart/form-data" {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(dest); err != nil {
			writeError(w, 400, "invalid JSON payload")
			return nil, false
		}
		return nil, true
	}
	// Reject unauthorized uploads before buffering multipart data. The save
	// path checks the final action set again under the provisioning lock.
	id := identity(r)
	role := s.access.policy.For(id.Role)
	if !role.Allows("upload") || world == "" && !role.Allows("mods.own") || world != "" && !s.canAct(id, world, "mods") {
		deny(w)
		return nil, false
	}
	limit, err := modLimit()
	if err != nil {
		writeError(w, 500, err.Error())
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			writeError(w, 413, "upload exceeds 512 MiB")
		} else {
			writeError(w, 400, "invalid multipart request")
		}
		return nil, false
	}
	config := r.MultipartForm.Value["config"]
	files := r.MultipartForm.File["files"]
	if len(config) != 1 || len(config[0]) > 1<<20 || json.Unmarshal([]byte(config[0]), dest) != nil || len(files) == 0 || len(files) > 100 || len(r.MultipartForm.File) != 1 {
		writeError(w, 400, "expected a JSON config and 1 to 100 JAR files")
		return nil, false
	}
	var uploads []mods.Spec
	for _, part := range files {
		f := part
		_, params, _ := mime.ParseMediaType(f.Header.Get("Content-Disposition"))
		if !mods.ValidJarName(f.Filename) || params["filename"] != f.Filename {
			writeError(w, 400, "select a .jar file with a plain filename")
			return nil, false
		}
		if f.Size > limit {
			writeError(w, 413, fmt.Sprintf("%s exceeds the %d MiB file limit", f.Filename, limit>>20))
			return nil, false
		}
		uploads = append(uploads, mods.Spec{Source: mods.SourceLocal, FileName: f.Filename, OpenUpload: func() (io.ReadCloser, error) { return f.Open() }})
	}
	return uploads, true
}

var errRevoked = errors.New("account revoked")

func (s *Server) saveWithMods(w http.ResponseWriter, r *http.Request, cfg *minecraft.MinecraftConfig, changed bool, compose bool) bool {
	var saveErr error
	save := func() error {
		// Recheck after potentially slow downloads before publishing files.
		if !s.revalidate(w, r) {
			return errRevoked
		}
		if cfg.StorageBudget != nil {
			if _, err := minecraft.RemainingStorage(cfg.RootDir, *cfg.StorageBudget); err != nil {
				return err
			}
		}
		if compose {
			saveErr = minecraft.GenerateComposeFile(cfg)
			if saveErr != nil {
				return saveErr
			}
		}
		saveErr = minecraft.SaveServerMetadata(cfg)
		return saveErr
	}
	var err error
	if changed {
		limit, e := modLimit()
		if e != nil {
			writeError(w, 500, e.Error())
			return false
		}
		providers := map[string]mods.Provider{mods.SourceModrinth: s.catalog, mods.SourceLocal: mods.LocalProvider{}}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		err = minecraft.ApplyMods(ctx, cfg, providers, limit, save)
	} else {
		err = save()
	}
	if err == nil {
		return true
	}
	if errors.Is(err, errRevoked) {
		return false
	}
	if saveErr != nil {
		s.logger.Printf("failed to save configuration: %v", err)
		writeError(w, 500, "failed to save server configuration")
	} else {
		writeError(w, 422, err.Error())
	}
	return false
}
