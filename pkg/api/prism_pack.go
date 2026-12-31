package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

var packHostname = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// Match the dashboard connection address. The HTTP listener's port never
// replaces the game's published port, including behind a reverse proxy.
func packGameHost(r *http.Request) string {
	host := strings.TrimSpace(os.Getenv("MCRUN_GAME_HOST"))
	if host == "" {
		host = r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if len(host) > 253 || (net.ParseIP(host) == nil && !packHostname.MatchString(host)) {
		return ""
	}
	return host
}

func (s *Server) handlePrismPack(w http.ResponseWriter, r *http.Request, world string, settings bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && !(settings && r.Method == http.MethodPatch) {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var selection struct {
		ExcludedMods      []string  `json:"excludedMods"`
		ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	}
	if r.Method == http.MethodPatch {
		defer r.Body.Close()
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&selection); err != nil ||
			selection.ExcludedMods == nil || selection.ExpectedUpdatedAt.IsZero() {
			writeError(w, http.StatusBadRequest, "expected excludedMods and expectedUpdatedAt")
			return
		}
	}
	var file *os.File
	host := packGameHost(r)
	if !settings {
		if host == "" {
			writeError(w, http.StatusBadRequest, "set MCRUN_GAME_HOST to a game hostname or IP address")
			return
		}
		select {
		case s.packDownloads <- struct{}{}:
			defer func() { <-s.packDownloads }()
		default:
			writeError(w, http.StatusTooManyRequests, "too many pack downloads in progress")
			return
		}
		var err error
		file, err = os.CreateTemp("", "mcrun-player-*.zip")
		if err != nil {
			s.logger.Printf("stage player pack: %v", err)
			writeError(w, http.StatusInternalServerError, "could not stage player pack")
			return
		}
		defer os.Remove(file.Name())
		defer file.Close()
	}

	// Finish the snapshot before responding, then release the lock so a
	// slow download cannot block server management.
	action := "pack"
	if settings {
		action = "mods"
	}
	unlock := s.lockWorld(w, r, world, action)
	if unlock == nil {
		return
	}
	pack, err := minecraft.LoadPrismPack(world, settings)
	if err == nil {
		switch {
		case !settings:
			err = pack.WriteZIP(r.Context(), file, host)
		case r.Method == http.MethodPatch:
			err = pack.SaveSelection(selection.ExcludedMods, selection.ExpectedUpdatedAt)
		}
	}
	unlock()
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, "server or mods directory not found")
	case errors.Is(err, minecraft.ErrOutsideDataDir):
		writeError(w, http.StatusBadRequest, "invalid player pack path")
	case errors.Is(err, minecraft.ErrPackSelection):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, minecraft.ErrPackChanged):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, minecraft.ErrUnsupportedPack), errors.Is(err, minecraft.ErrPackPort),
		errors.Is(err, minecraft.ErrPackLoader), errors.Is(err, minecraft.ErrPackTooLarge):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case err != nil:
		s.logger.Printf("Prism player pack for %s: %v", world, err)
		writeError(w, http.StatusInternalServerError, "could not prepare Prism player pack")
	case settings:
		writeJSON(w, http.StatusOK, pack)
	default:
		name := world + "-prism.zip"
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, name, time.Time{}, file)
	}
}
