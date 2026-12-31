package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

func (s *Server) handleAddMount(w http.ResponseWriter, r *http.Request, world string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	defer r.Body.Close()
	dir := strings.TrimSpace(r.URL.Query().Get("path"))
	if err := minecraft.ValidateMountPath(dir); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Check before staging a potentially large ZIP and again under lock.
	if !s.canAct(identity(r), world, "update") {
		deny(w)
		return
	}
	var archive io.ReaderAt
	var size int64
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.ContentLength != 0 || mediaType == "application/zip" {
		if mediaType != "application/zip" {
			writeError(w, http.StatusUnsupportedMediaType, "expected a folder ZIP or an empty request body")
			return
		}
		limitMiB, err := prismUploadLimitMiB()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		limit := limitMiB << 20
		limitMessage := fmt.Sprintf("folder ZIP exceeds %d MiB", limitMiB)
		if r.ContentLength > limit {
			writeError(w, http.StatusRequestEntityTooLarge, limitMessage)
			return
		}
		select {
		case s.prism.slots <- struct{}{}:
			defer func() { <-s.prism.slots }()
		default:
			writeError(w, http.StatusTooManyRequests, "too many uploads in progress")
			return
		}
		file, err := os.CreateTemp("", "mcrun-mount-*.zip")
		if err != nil {
			s.logger.Printf("failed to stage folder upload: %v", err)
			writeError(w, http.StatusInternalServerError, "failed to stage folder ZIP")
			return
		}
		defer os.Remove(file.Name())
		defer file.Close()
		body := http.MaxBytesReader(w, r.Body, limit)
		size, err = io.Copy(file, body)
		if err != nil {
			var limitErr *http.MaxBytesError
			if errors.As(err, &limitErr) {
				writeError(w, http.StatusRequestEntityTooLarge, limitMessage)
				return
			}
			s.logger.Printf("failed to read folder upload: %v", err)
			writeError(w, http.StatusBadRequest, "could not read folder ZIP")
			return
		}
		archive = file
	}

	unlock := s.lockWorld(w, r, world, "update")
	if unlock == nil {
		return
	}
	defer unlock()
	cfg := &minecraft.MinecraftConfig{WorldName: world}
	if !s.checkQuota(w, identity(r), cfg, false, false) {
		return
	}
	meta, err := minecraft.AddServerMountWithBudget(world, dir, archive, size, cfg.StorageBudget)
	switch {
	case errors.Is(err, minecraft.ErrStorageQuota):
		writeError(w, 422, err.Error())
	case err == nil:
		redact(meta)
		writeJSON(w, http.StatusCreated, meta)
	case errors.Is(err, minecraft.ErrInvalidMountPath), errors.Is(err, minecraft.ErrInvalidMountArchive), errors.Is(err, minecraft.ErrOutsideDataDir):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, minecraft.ErrMountConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, fmt.Sprintf("no provisioned server found for %s", world))
	default:
		s.logger.Printf("failed to add folder mount to %s: %v", world, err)
		writeError(w, http.StatusInternalServerError, "failed to add folder mount")
	}
}
