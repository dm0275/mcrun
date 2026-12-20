package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

const (
	defaultPrismUploadMiB = 2048
	prismUploadTTL        = 30 * time.Minute
)

var prismWorldName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

type prismUploads struct {
	mu    sync.Mutex
	files map[string]prismUpload
	slots chan struct{}
}

type prismUpload struct {
	owner auth.Principal
	path  string
	size  int64
	timer *time.Timer
}

func newPrismUploads() prismUploads {
	return prismUploads{files: make(map[string]prismUpload), slots: make(chan struct{}, 4)}
}

func (uploads *prismUploads) save(id, path string, size int64, owner auth.Principal) {
	uploads.mu.Lock()
	defer uploads.mu.Unlock()
	uploads.files[id] = prismUpload{owner: owner,
		path: path,
		size: size,
		timer: time.AfterFunc(prismUploadTTL, func() {
			uploads.remove(id, owner)
		}),
	}
}

func (uploads *prismUploads) open(id string, owner auth.Principal) (*os.File, int64, error) {
	uploads.mu.Lock()
	defer uploads.mu.Unlock()
	upload, ok := uploads.files[id]
	if !ok || !upload.owner.Matches(owner) {
		return nil, 0, os.ErrNotExist
	}
	file, err := os.Open(upload.path)
	return file, upload.size, err
}

func (uploads *prismUploads) remove(id string, owner auth.Principal) {
	uploads.mu.Lock()
	defer uploads.mu.Unlock()
	if upload, ok := uploads.files[id]; ok && upload.owner.Matches(owner) {
		upload.timer.Stop()
		os.Remove(upload.path)
		delete(uploads.files, id)
		<-uploads.slots
	}
}

func prismUploadLimitMiB() (int64, error) {
	configured := strings.TrimSpace(os.Getenv("MCRUN_PRISM_MAX_UPLOAD_MIB"))
	if configured == "" {
		return defaultPrismUploadMiB, nil
	}
	mib, err := strconv.ParseInt(configured, 10, 64)
	if err != nil || mib <= 0 || mib > math.MaxInt64/(1<<20) {
		return 0, fmt.Errorf("MCRUN_PRISM_MAX_UPLOAD_MIB must be a positive whole number of MiB that fits in the upload size limit")
	}
	return mib, nil
}

func (s *Server) handlePrismUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/zip" {
		writeError(w, http.StatusUnsupportedMediaType, "expected an application/zip request body")
		return
	}
	limitMiB, err := prismUploadLimitMiB()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	maxPrismUpload := limitMiB << 20
	exceedsLimit := fmt.Sprintf("Prism ZIP exceeds %d MiB", limitMiB)
	if r.ContentLength > maxPrismUpload {
		writeError(w, http.StatusRequestEntityTooLarge, exceedsLimit)
		return
	}
	select {
	case s.prism.slots <- struct{}{}:
	default:
		writeError(w, http.StatusTooManyRequests, "too many Prism uploads; discard an unused import or try again later")
		return
	}
	keep := false
	defer func() {
		if !keep {
			<-s.prism.slots
		}
	}()

	file, err := os.CreateTemp("", "mcrun-prism-*.zip")
	if err != nil {
		s.logger.Printf("failed to stage Prism upload: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to stage Prism ZIP")
		return
	}
	defer func() {
		file.Close()
		if !keep {
			os.Remove(file.Name())
		}
	}()
	body := http.MaxBytesReader(w, r.Body, maxPrismUpload)
	defer body.Close()
	size, err := io.Copy(file, body)
	if err != nil {
		var limitErr *http.MaxBytesError
		if errors.As(err, &limitErr) {
			writeError(w, http.StatusRequestEntityTooLarge, exceedsLimit)
			return
		}
		s.logger.Printf("failed to write Prism upload: %v", err)
		writeError(w, http.StatusBadRequest, "could not read Prism ZIP upload")
		return
	}
	pack, err := minecraft.ReadPrismArchive(file, size)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := checkPrismVersions(pack); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		s.logger.Printf("failed to assign Prism import ID: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to register Prism import")
		return
	}
	id := hex.EncodeToString(token[:])
	if !s.revalidate(w, r) {
		return
	}
	s.prism.save(id, file.Name(), size, identity(r).Principal)
	keep = true
	writeJSON(w, http.StatusCreated, struct {
		ID                string `json:"id"`
		ImageForgeVersion string `json:"imageForgeVersion,omitempty"`
		*minecraft.PrismArchive
	}{ID: id, ImageForgeVersion: minecraft.PrismImageForgeVersion(r.Context()), PrismArchive: pack})
}

func (s *Server) handlePrismDiscard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.prism.remove(strings.TrimPrefix(r.URL.Path, "/imports/prism/"), identity(r).Principal)
	w.WriteHeader(http.StatusNoContent)
}

func checkPrismVersions(pack *minecraft.PrismArchive) error {
	if pack.MinecraftVersion == "" || pack.ForgeVersion == "" {
		return fmt.Errorf("the Prism instance must declare Minecraft and Forge versions")
	}
	if pack.MinecraftVersion != minecraft.PrismMinecraftVersion {
		return fmt.Errorf(
			"this pack requests Minecraft %s; the server image provides Minecraft %s",
			pack.MinecraftVersion, minecraft.PrismMinecraftVersion,
		)
	}
	return nil
}

func (s *Server) createPrismServer(w http.ResponseWriter, r *http.Request, req CreateServerRequest, cfg *minecraft.MinecraftConfig) {
	if !prismWorldName.MatchString(cfg.WorldName) || strings.EqualFold(cfg.WorldName, "cache") {
		writeError(w, http.StatusBadRequest, "choose a world name starting with a letter or number and using only letters, numbers, dots, underscores or hyphens")
		return
	}

	defaults := minecraft.NewMinecraftForgeConfig()
	tag := minecraft.PrismImageTag
	if (req.Type != "" && cfg.ServerType != "forge") ||
		(req.Version != "" && cfg.Version != tag) {
		writeError(w, http.StatusBadRequest, "Prism imports require the default Forge 1.20.1 image")
		return
	}
	file, size, err := s.prism.open(req.PrismImportID, identity(r).Principal)
	if err != nil {
		writeError(w, http.StatusNotFound, "Prism upload expired or was discarded; select the ZIP again")
		return
	}
	defer file.Close()
	pack, err := minecraft.ReadPrismArchive(file, size)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := checkPrismVersions(pack); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	selectedMods, err := pack.SelectedMods(req.PrismMods)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	selectedMountDirs, err := pack.SelectedMountDirs(req.PrismMountDirs)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg.ServerType = "forge"
	cfg.Version = tag
	cfg.Image = defaults.Image
	cfg.EnableCmdBlock = defaults.EnableCmdBlock
	if req.EnableCmdBlock != nil {
		cfg.EnableCmdBlock = *req.EnableCmdBlock
	}
	cfg.PrismForgeVersion = pack.ForgeVersion
	cfg.ImportedMods = selectedMods
	cfg.MountDirs = selectedMountDirs
	// The archive can add default folders even if no mount list was supplied.
	if len(cfg.MountDirs) > 0 && !s.access.policy.For(identity(r).Role).Allows("update.own") {
		deny(w)
		return
	}
	home, err := minecraft.McRunHomeDir()
	if err != nil {
		s.logger.Printf("failed to resolve Prism server directory: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to prepare server directory")
		return
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		s.logger.Printf("failed to create mcrun home: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to prepare server directory")
		return
	}
	root := filepath.Join(home, cfg.WorldName)
	compose := filepath.Join(home, "docker-compose-"+cfg.WorldName+".yaml")
	for _, target := range []string{root, compose} {
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				writeError(w, http.StatusConflict, "a server with that name already exists")
				return
			}
			s.logger.Printf("failed to check existing Prism server: %v", err)
			writeError(w, http.StatusInternalServerError, "failed to check for an existing server")
			return
		}
	}
	if !assignServerPorts(w, r, cfg) {
		return
	}
	staging, err := os.MkdirTemp(home, ".prism-server-")
	if err != nil {
		s.logger.Printf("failed to stage Prism server directory: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to prepare server directory")
		return
	}
	defer os.RemoveAll(staging)
	if req.PrismWorld != "" {
		if err := pack.ExtractWorld(staging, req.PrismWorld); err != nil {
			s.logger.Printf("failed to extract Prism world: %v", err)
			writeError(w, http.StatusBadRequest, "could not import the selected world from the Prism ZIP")
			return
		}
	}
	if err := pack.Extract(staging, selectedMods, selectedMountDirs...); err != nil {
		s.logger.Printf("failed to extract Prism ZIP: %v", err)
		writeError(w, http.StatusBadRequest, "failed to extract Prism ZIP")
		return
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			writeError(w, http.StatusConflict, "a server with that name already exists")
			return
		}
		s.logger.Printf("failed to create Prism server directory: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to prepare server directory")
		return
	}
	prepared := false
	defer func() {
		if !prepared {
			os.Remove(compose)
			os.RemoveAll(root)
		}
	}()
	if err := installPrismFiles(staging, root); err != nil {
		s.logger.Printf("failed to install Prism server: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to install Prism server")
		return
	}
	if !s.prepareServer(w, r, cfg) {
		return
	}
	prepared = true
	s.prism.remove(req.PrismImportID, identity(r).Principal)

	result := map[string]string{"worldName": cfg.WorldName, "type": "forge", "status": "starting"}
	if err := minecraft.StartServer(cfg); err != nil {
		s.logger.Printf("failed to start imported Prism server: %v", err)
		result["status"] = "created"
		result["warning"] = "The Prism server was created, but Docker could not start it. Check Docker, then use Start in the dashboard."
		if errors.Is(err, minecraft.ErrPortBind) {
			result["warning"] = "The Prism server was created, but a host TCP port is already in use. Free the port, then use Start in the dashboard."
		}
	}
	writeJSON(w, http.StatusCreated, result)
}

func installPrismFiles(staging, root string) error {
	dirs, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if err := os.Rename(filepath.Join(staging, dir.Name()), filepath.Join(root, dir.Name())); err != nil {
			return err
		}
	}
	return nil
}
