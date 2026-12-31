package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/dm0275/mcrun/pkg/mods"
	"github.com/dm0275/mcrun/pkg/mods/modrinth"
)

// Server exposes an HTTP API for provisioning Minecraft servers via mcrun.
type Server struct {
	access           *accessControl
	catalog          *modrinth.Client
	addr             string
	rconHost         string
	httpServer       *http.Server
	logger           *log.Logger
	prism            prismUploads
	packDownloads    chan struct{}
	lanAvailable     atomic.Bool
	legacyLANMu      sync.Mutex
	legacyLANRetired bool
}

type UpdateServerRequest struct {
	MaxMemory         string      `json:"maxMemory"`
	MinMemory         string      `json:"minMemory"`
	Mods              []mods.Spec `json:"mods"`
	DisabledPrismMods []string    `json:"disabledPrismMods"`
	ExpectedUpdatedAt *time.Time  `json:"expectedUpdatedAt"`
	EnableRcon        *bool       `json:"enableRcon"`
	RconPort          string      `json:"rconPort"`
	RconPassword      string      `json:"rconPassword"`
}

// NewServer returns a configured API server listening on host:port.
func NewServer(host string, port int) *Server {
	return newServer(host, port, nil)
}

// NewServerWithUI serves a built dashboard when uiDir is set.
func NewServerWithUI(host string, port int, uiDir string) (*Server, error) {
	if uiDir == "" {
		return NewServer(host, port), nil
	}
	ui := os.DirFS(uiDir)
	index, err := fs.Stat(ui, "index.html")
	if err != nil {
		return nil, fmt.Errorf("load dashboard from %q: %w", uiDir, err)
	}
	if !index.Mode().IsRegular() {
		return nil, fmt.Errorf("dashboard index in %q must be a regular file", uiDir)
	}
	return newServer(host, port, ui), nil
}

func newServer(host string, port int, ui fs.FS) *Server {
	addr := fmt.Sprintf("%s:%d", host, port)
	rconHost := strings.TrimSpace(os.Getenv("MCRUN_RCON_HOST"))
	if rconHost == "" {
		rconHost = "127.0.0.1"
	}
	dir, err := minecraft.McRunHomeDir()
	if err != nil {
		log.Printf("Cannot load account directory, sign-in unavailable: %v", err)
	}
	s := &Server{
		access:        newAccessControl(dir),
		catalog:       modrinth.New(),
		addr:          addr,
		rconHost:      rconHost,
		logger:        log.New(os.Stdout, "[api] ", log.LstdFlags),
		prism:         newPrismUploads(),
		packDownloads: make(chan struct{}, 2),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/auth/login", s.access.login)
	mux.HandleFunc("/auth/session", s.access.session)
	mux.HandleFunc("/auth/logout", s.access.logout)
	mux.HandleFunc("/account", s.accountDetails)
	mux.HandleFunc("/account/password", s.access.changePassword)
	mux.HandleFunc("/account-links", s.manageLink)
	mux.HandleFunc("/auth/link/inspect", s.access.publicLink)
	mux.HandleFunc("/auth/link/redeem", s.access.publicLink)
	mux.HandleFunc("/accounts", s.access.listAccounts)
	mux.HandleFunc("/accounts/{username}", s.accountDetails)
	mux.HandleFunc("/accounts/{username}/access", s.accountAccess)
	mux.HandleFunc("/capabilities", s.handleCapabilities)
	mux.HandleFunc("/lan-worlds", s.handleLANWorlds)
	mux.HandleFunc("/mods/modrinth/", s.handleModrinth)
	mux.HandleFunc("/servers", s.handleServers)
	mux.HandleFunc("/servers/", s.handleServerByName)
	mux.HandleFunc("/imports/prism", s.handlePrismUpload)
	mux.HandleFunc("/imports/prism/", s.handlePrismDiscard)

	apiHandler := s.auditRequests(s.access.protect(mux))
	handler := apiHandler
	if ui != nil {
		web := http.NewServeMux()
		web.Handle("/api/", http.StripPrefix("/api", apiHandler))
		static := http.FileServer(http.FS(ui))
		web.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if _, pattern := mux.Handler(r); pattern != "" {
				apiHandler.ServeHTTP(w, r)
				return
			}
			static.ServeHTTP(w, r)
		})
		handler = web
	}

	s.httpServer = &http.Server{
		Addr:              addr,
		ReadHeaderTimeout: 10 * time.Second,
		Handler:           s.securityHeaders(handler),
	}

	return s
}

// Addr returns the server listening address.
func (s *Server) Addr() string {
	return s.addr
}

// Start begins serving requests. If the provided context is cancelled the server
// attempts a graceful shutdown.
func (s *Server) Start(ctx context.Context) error {
	if s.access.policyErr != nil {
		return fmt.Errorf("load .authorization.yaml: %w", s.access.policyErr)
	}
	if err := s.access.startAnnouncerAccess(); err != nil {
		return fmt.Errorf("prepare LAN inventory access: %w", err)
	}
	startupCtx := ctx
	if startupCtx == nil {
		startupCtx = context.Background()
	}
	if err := s.retireLegacyLANAnnouncers(startupCtx); err != nil {
		s.logger.Printf("LAN announcer migration will retry on inventory request: %v", err)
	}
	serveDone := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		if ctx == nil {
			return
		}

		select {
		case <-ctx.Done():
		case <-serveDone:
			return
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
			s.logger.Printf("error shutting down API server: %v", err)
		}
	}()

	s.logger.Printf("HTTP API listening on %s", s.addr)
	err := s.httpServer.ListenAndServe()
	close(serveDone)
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) || err == nil {
		return nil
	}

	return err
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && (r.URL.Path == "/lan-worlds" || r.URL.Path == "/api/lan-worlds") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		LANDiscovery bool   `json:"lanDiscovery"`
		GameHost     string `json:"gameHost,omitempty"`
	}{LANDiscovery: s.lanDiscoveryAvailable(), GameHost: strings.TrimSpace(os.Getenv("MCRUN_GAME_HOST"))})
}

func (s *Server) lanDiscoveryAvailable() bool {
	if s.lanAvailable.Load() {
		return true
	}
	available := minecraft.LANDiscoveryAvailable()
	if available {
		s.lanAvailable.Store(true)
	}
	return available
}

func (s *Server) retireLegacyLANAnnouncers(ctx context.Context) error {
	s.legacyLANMu.Lock()
	defer s.legacyLANMu.Unlock()
	if s.legacyLANRetired {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := minecraft.RetireLegacyLANAnnouncers(ctx); err != nil {
		return err
	}
	s.legacyLANRetired = true
	return nil
}

func (s *Server) handleLANWorlds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !s.lanDiscoveryAvailable() {
		writeJSON(w, http.StatusOK, []minecraft.LANWorld{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	if err := s.retireLegacyLANAnnouncers(ctx); err != nil {
		s.logger.Printf("failed to retire legacy LAN announcers: %v", err)
		writeError(w, http.StatusServiceUnavailable, "waiting to retire legacy LAN announcers")
		return
	}
	worlds, err := minecraft.LANWorlds(ctx)
	if err != nil {
		s.logger.Printf("failed to list LAN worlds: %v", err)
		writeError(w, http.StatusServiceUnavailable, "LAN inventory unavailable")
		return
	}
	writeJSON(w, http.StatusOK, worlds)
}

func (s *Server) handleServers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleListServers(w, r)
	case http.MethodPost:
		s.handleCreateServer(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleServerByName(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/servers/")
	path = strings.Trim(path, "/")
	if path == "" {
		writeError(w, http.StatusNotFound, "world name missing")
		return
	}

	parts := strings.Split(path, "/")
	worldName := parts[0]
	if worldName == "" {
		writeError(w, http.StatusNotFound, "world name missing")
		return
	}
	if err := minecraft.ValidateWorldName(worldName); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	audit(r).World = worldName
	if len(parts) == 1 && r.Method == http.MethodPatch {
		s.handleUpdateServer(w, r, worldName)
		return
	}

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodDelete:
			s.handleDeleteServer(w, r, worldName)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}

	action := parts[1]
	if len(parts) == 2 && action == "access" {
		s.handleAccess(w, r, worldName)
		return
	}
	if action == "prism-pack" && (len(parts) == 2 || len(parts) == 3 && parts[2] == "mods") {
		s.handlePrismPack(w, r, worldName, len(parts) == 3)
		return
	}
	if len(parts) == 2 && action == "logs" {
		s.handleServerLogs(w, r, worldName)
		return
	}
	if len(parts) == 2 && action == "lan-discovery" {
		s.handleLANDiscovery(w, r, worldName)
		return
	}
	if len(parts) == 2 && action == "mounts" {
		s.handleAddMount(w, r, worldName)
		return
	}
	if len(parts) == 2 && action == "stop" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleStopServer(w, r, worldName)
		return
	}

	if len(parts) == 2 && action == "start" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleStartServer(w, r, worldName)
		return
	}

	if len(parts) == 2 && action == "rcon" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleRconCommand(w, r, worldName)
		return
	}

	writeError(w, http.StatusNotFound, "unknown server action")
}

func (s *Server) handleServerLogs(w http.ResponseWriter, r *http.Request, world string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	tail := 200
	if values, ok := r.URL.Query()["tail"]; ok {
		n, err := strconv.Atoi(values[0])
		if len(values) != 1 || err != nil || n < 1 || n > minecraft.MaxLogLines {
			writeError(w, http.StatusBadRequest, "tail must be an integer from 1 to 1000")
			return
		}
		tail = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	unlock := s.lockWorld(w, r, world, "logs")
	if unlock == nil {
		return
	}
	text, truncated, err := minecraft.ServerLogs(ctx, world, tail)
	unlock()
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, minecraft.ErrOutsideDataDir):
		writeError(w, http.StatusNotFound, "server not found")
	case errors.Is(err, minecraft.ErrNoLogContainer):
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "Could not read server logs. Check Docker and try again.")
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if truncated {
			w.Header().Set("X-Logs-Truncated", "true")
		}
		io.WriteString(w, text)
	}
}

func (s *Server) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()

	var req CreateServerRequest
	uploads, ok := s.decodeServerForm(w, r, "", &req)
	if !ok {
		return
	}

	req.Mods = append(req.Mods, uploads...)
	config, err := req.ToMinecraftConfig()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	audit(r).World = config.WorldName
	unlock := s.lockProvisioning(w, r)
	if unlock == nil {
		return
	}
	defer unlock()
	if !s.authorizeCreate(w, r, config, req, len(uploads) > 0) {
		return
	}
	if req.PrismImportID != "" {
		s.createPrismServer(w, r, req, config)
		return
	}
	meta, err := minecraft.LoadWorldMetadata(config.WorldName)
	if errors.Is(err, minecraft.ErrOutsideDataDir) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err == nil {
		if meta.PrismForgeVersion != "" {
			writeError(w, http.StatusConflict, "a Prism server with that name already exists; use Start or Edit to manage it")
			return
		}
		config.ExistingMods = meta.Mods
		config.Mods = append(append([]mods.Spec(nil), meta.Mods...), config.Mods...)
		if config.Port == "" {
			config.Port = meta.Port
		}
		if req.EnableRcon == nil {
			config.EnableRcon = meta.EnableRcon
		}
		if config.RconPort == "" {
			config.RconPort = meta.RconPort
		}
		if strings.TrimSpace(req.RconPassword) == "" && meta.RconPassword != "" {
			config.RconPassword = meta.RconPassword
		}
	}
	if !assignServerPorts(w, r, config) {
		return
	}
	if !s.prepareServer(w, r, config) {
		if config.Owner != nil && identity(r).Role != auth.Admin && config.RootDir != "" {
			// The create check proved both names were free under this lock.
			if err := minecraft.DeleteServerResources(config.WorldName); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.logger.Printf("clean up failed create: %v", err)
			}
		}
		return
	}
	if err := minecraft.StartServer(config); err != nil {
		s.logger.Printf("failed to start server: %v", err)
		if errors.Is(err, minecraft.ErrPortBind) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to start minecraft server")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{
		"worldName": config.WorldName,
		"status":    "starting",
		"type":      req.TypeOrDefault(),
	})
}

func assignServerPorts(w http.ResponseWriter, r *http.Request, config *minecraft.MinecraftConfig) bool {
	if err := minecraft.AssignServerPorts(config); err != nil {
		if identity(r).Role != auth.Admin {
			writeError(w, http.StatusBadRequest, "game or RCON port unavailable or invalid")
			return false
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func (s *Server) lockProvisioning(w http.ResponseWriter, r *http.Request) func() {
	unlock, err := minecraft.LockProvisioning()
	if err != nil {
		s.logger.Printf("failed to lock server provisioning: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to prepare server configuration")
		return nil
	}
	// Account roles and revisions can change while reading uploads or
	// waiting for another world operation. Never reuse an earlier grant.
	if !s.revalidate(w, r) {
		unlock()
		return nil
	}
	return unlock
}

func (s *Server) revalidate(w http.ResponseWriter, r *http.Request) bool {
	if id, ok := s.access.identity(r); !ok || id != identity(r) {
		writeError(w, http.StatusUnauthorized, "sign in to continue")
		return false
	}
	return true
}

func (s *Server) prepareServer(w http.ResponseWriter, r *http.Request, config *minecraft.MinecraftConfig) bool {
	if err := minecraft.SetupDirectories(config); err != nil {
		if errors.Is(err, minecraft.ErrOutsideDataDir) {
			writeError(w, http.StatusBadRequest, err.Error())
			return false
		}
		s.logger.Printf("failed to setup directories: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to prepare server directories")
		return false
	}

	if config.LocalServerConfig {
		if err := minecraft.GenerateServerConfig(config.ServerConfigFile); err != nil {
			s.logger.Printf("failed to create server.properties: %v", err)
			writeError(w, http.StatusInternalServerError, "failed to generate server configuration")
			return false
		}
	}

	return s.saveWithMods(w, r, config, len(config.Mods) > 0, true)
}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	servers, err := minecraft.ListServers()
	if err != nil {
		s.logger.Printf("failed to list servers: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to list servers")
		return
	}

	writeJSON(w, http.StatusOK, s.visibleServers(identity(r), servers))
}

func (s *Server) handleStopServer(w http.ResponseWriter, r *http.Request, worldName string) {
	defer r.Body.Close()
	unlock := s.lockWorld(w, r, worldName, "stop")
	if unlock == nil {
		return
	}
	defer unlock()

	cfg := minecraft.NewMinecraftConfig()
	cfg.WorldName = worldName
	composeFile, err := minecraft.GetComposeFile(cfg)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("server %s not found", worldName))
			return
		}
		s.logger.Printf("failed to locate compose file: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to locate server definition")
		return
	}

	if err := minecraft.StopServer(composeFile); err != nil {
		s.logger.Printf("failed to stop server: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to stop minecraft server")
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"worldName": worldName,
		"status":    "stopping",
	})
}

func (s *Server) handleLANDiscovery(w http.ResponseWriter, r *http.Request, worldName string) {
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	defer r.Body.Close()
	var request struct {
		ShowInLANGames *bool `json:"showInLanGames"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&request); err != nil || request.ShowInLANGames == nil {
		writeError(w, http.StatusBadRequest, "showInLanGames must be a boolean")
		return
	}
	unlock := s.lockWorld(w, r, worldName, "update")
	if unlock == nil {
		return
	}
	defer unlock()
	enabled := *request.ShowInLANGames
	if err := minecraft.SetWorldLANDiscovery(worldName, enabled); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("server %s not found", worldName))
			return
		}
		if errors.Is(err, minecraft.ErrUnsafeCompose) || errors.Is(err, minecraft.ErrOutsideDataDir) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.logger.Printf("failed to update LAN discovery: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to update LAN discovery")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"showInLanGames": enabled})
}

func (s *Server) handleStartServer(w http.ResponseWriter, r *http.Request, worldName string) {
	defer r.Body.Close()
	unlock := s.lockWorld(w, r, worldName, "start")
	if unlock == nil {
		return
	}
	defer unlock()

	if !s.checkQuota(w, identity(r), &minecraft.MinecraftConfig{WorldName: worldName}, false, true) {
		return
	}
	if err := minecraft.StartServerFromCompose(worldName); err != nil {
		s.logger.Printf("failed to start server: %v", err)
		if errors.Is(err, minecraft.ErrUnsafeCompose) || errors.Is(err, minecraft.ErrOutsideDataDir) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("server %s not found", worldName))
			return
		}
		if errors.Is(err, minecraft.ErrPortBind) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to start minecraft server")
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"worldName": worldName,
		"status":    "starting",
	})
}

func (s *Server) handleDeleteServer(w http.ResponseWriter, r *http.Request, worldName string) {
	defer r.Body.Close()
	unlock := s.lockWorld(w, r, worldName, "delete")
	if unlock == nil {
		return
	}
	defer unlock()

	cfg := minecraft.NewMinecraftConfig()
	cfg.WorldName = worldName
	composeFile, err := minecraft.GetComposeFile(cfg)
	if err == nil {
		if err := minecraft.StopServer(composeFile); err != nil {
			s.logger.Printf("failed to stop server before delete: %v", err)
			writeError(w, http.StatusInternalServerError, "failed to stop minecraft server")
			return
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		s.logger.Printf("failed to locate compose file: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to locate server definition")
		return
	}

	if err := minecraft.DeleteServerResources(worldName); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("server %s not found", worldName))
			return
		}
		s.logger.Printf("failed to delete server resources: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to delete server resources")
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"worldName": worldName,
		"status":    "deleted",
	})
}

func (s *Server) handleUpdateServer(w http.ResponseWriter, r *http.Request, worldName string) {
	defer r.Body.Close()

	var req UpdateServerRequest
	uploads, ok := s.decodeServerForm(w, r, worldName, &req)
	if !ok {
		return
	}

	actions := []string{}
	if req.Mods != nil || req.DisabledPrismMods != nil || len(uploads) > 0 {
		actions = append(actions, "mods")
	}
	if req.Mods == nil && len(uploads) == 0 || req.MaxMemory != "" || req.MinMemory != "" || req.EnableRcon != nil || req.RconPort != "" || req.RconPassword != "" {
		actions = append(actions, "update")
	}
	if req.EnableRcon != nil || req.RconPort != "" || req.RconPassword != "" {
		actions = append(actions, "rcon")
	}
	if len(uploads) > 0 && !s.access.policy.For(identity(r).Role).Allows("upload") {
		deny(w)
		return
	}
	unlock := s.lockWorld(w, r, worldName, actions...)
	if unlock == nil {
		return
	}
	defer unlock()

	meta, err := minecraft.LoadWorldMetadata(worldName)
	if err != nil {
		if errors.Is(err, minecraft.ErrOutsideDataDir) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("server %s not found", worldName))
			return
		}
		s.logger.Printf("failed to load metadata: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to load server metadata")
		return
	}

	if req.ExpectedUpdatedAt != nil && !req.ExpectedUpdatedAt.Equal(meta.UpdatedAt) {
		writeError(w, http.StatusConflict, "Server configuration changed. Discard your draft and review the latest mods before saving.")
		return
	}
	if len(uploads) > 0 {
		if req.Mods == nil {
			req.Mods = append([]mods.Spec(nil), meta.Mods...)
		}
		req.Mods = append(req.Mods, uploads...)
	}
	cfg, err := configForType(meta.Type)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cfg.WorldName = worldName
	cfg.Version = meta.Version
	cfg.Image = meta.Image
	cfg.Port = meta.Port
	cfg.MountDirs = meta.MountDirs
	cfg.PrismForgeVersion = meta.PrismForgeVersion
	cfg.ImportedMods = meta.ImportedMods
	cfg.Mods = meta.Mods
	cfg.ExistingMods = meta.Mods
	cfg.EnableRcon = meta.EnableRcon
	cfg.RconPort = meta.RconPort
	if strings.TrimSpace(meta.RconPassword) != "" {
		cfg.RconPassword = meta.RconPassword
	}
	if strings.TrimSpace(meta.MaxMemory) != "" {
		cfg.MaxMemory = meta.MaxMemory
	}
	if strings.TrimSpace(meta.MinMemory) != "" {
		cfg.MinMemory = meta.MinMemory
	}

	if err := cfg.ValidateProvisioning(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := minecraft.SetupDirectories(cfg); err != nil {
		if errors.Is(err, minecraft.ErrOutsideDataDir) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.logger.Printf("failed to setup directories for %s: %v", worldName, err)
		writeError(w, http.StatusInternalServerError, "failed to prepare server directories")
		return
	}

	if strings.TrimSpace(req.MaxMemory) != "" {
		cfg.MaxMemory = req.MaxMemory
	}
	if strings.TrimSpace(req.MinMemory) != "" {
		cfg.MinMemory = req.MinMemory
	}
	if req.EnableRcon != nil {
		cfg.EnableRcon = *req.EnableRcon
	}
	if strings.TrimSpace(req.RconPort) != "" {
		cfg.RconPort = req.RconPort
	}
	if strings.TrimSpace(req.RconPassword) != "" {
		cfg.RconPassword = req.RconPassword
	}
	if !s.checkQuota(w, identity(r), cfg, false, false) {
		return
	}
	if cfg.EnableRcon && (!meta.EnableRcon || cfg.RconPort != meta.RconPort) && !assignServerPorts(w, r, cfg) {
		return
	}
	if req.Mods != nil {
		cfg.Mods = make([]mods.Spec, 0, len(req.Mods))
		for _, modSpec := range req.Mods {
			modSpec = modSpec.Normalized()
			if err := modSpec.Validate(); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			cfg.Mods = append(cfg.Mods, modSpec)
		}
	}

	var restorePrismMods func() error
	if req.DisabledPrismMods != nil {
		restorePrismMods, err = minecraft.SetDisabledPrismMods(cfg, req.DisabledPrismMods, meta.DisabledPrismMods)
		if err != nil {
			status := http.StatusConflict
			if errors.Is(err, minecraft.ErrInvalidPrismModSelection) || errors.Is(err, minecraft.ErrOutsideDataDir) {
				status = http.StatusBadRequest
			}
			writeError(w, status, err.Error())
			return
		}
		defer func() {
			if restorePrismMods != nil {
				if err := restorePrismMods(); err != nil {
					s.logger.Printf("failed to restore bundled mods: %v", err)
				}
			}
		}()
	}

	// The dedicated mod editor only changes files and metadata. Keep the
	// exact existing Compose configuration for these edits.
	modsOnly := req.Mods != nil &&
		req.MaxMemory == "" && req.MinMemory == "" && req.EnableRcon == nil && req.RconPort == "" && req.RconPassword == ""
	if !s.saveWithMods(w, r, cfg, req.Mods != nil, !modsOnly) {
		return
	}
	restorePrismMods = nil

	updatedMeta, metaErr := minecraft.LoadServerMetadata(cfg.RootDir)
	redact(updatedMeta)
	if metaErr != nil {
		s.logger.Printf("failed to reload metadata: %v", metaErr)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"worldName": worldName,
		"status":    "updated",
		"metadata":  updatedMeta,
	})
}

func (s *Server) handleRconCommand(w http.ResponseWriter, r *http.Request, worldName string) {
	defer r.Body.Close()

	var payload struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<15)).Decode(&payload); err != nil || strings.TrimSpace(payload.Command) == "" {
		writeError(w, http.StatusBadRequest, "command is required")
		return
	}

	unlock := s.lockWorld(w, r, worldName, "rcon")
	if unlock == nil {
		return
	}
	defer unlock()
	meta, err := minecraft.LoadWorldMetadata(worldName)
	if err != nil {
		if errors.Is(err, minecraft.ErrOutsideDataDir) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, fmt.Sprintf("server %s not found", worldName))
			return
		}
		s.logger.Printf("failed to load metadata: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to load server metadata")
		return
	}

	if !meta.EnableRcon {
		writeError(w, http.StatusBadRequest, "RCON is not enabled for this server")
		return
	}

	rconPort := strings.TrimSpace(meta.RconPort)
	if rconPort == "" {
		rconPort = "25575"
	}
	if !minecraft.UsableRconPassword(meta.RconPassword) {
		writeError(w, http.StatusConflict, "save the server settings and restart to rotate the RCON password")
		return
	}
	host := s.rconHost
	if host == "container" {
		endpoint, disconnect, err := minecraft.ConnectRconNetwork(r.Context(), worldName)
		if err != nil {
			s.logger.Printf("RCON network unavailable: %v", err)
			writeError(w, http.StatusBadGateway, "private RCON network unavailable, save settings and restart the world")
			return
		}
		defer disconnect()
		host, rconPort = endpoint, "25575"
	}
	resp, err := minecraft.SendRconCommand(host, rconPort, meta.RconPassword, payload.Command)
	if err != nil {
		s.logger.Printf("rcon command failed: %v", err)
		if identity(r).Role != auth.Admin {
			writeError(w, http.StatusBadGateway, "RCON command failed")
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"response": resp,
	})
}

func configForType(serverType string) (*minecraft.MinecraftConfig, error) {
	switch strings.ToLower(strings.TrimSpace(serverType)) {
	case "", "vanilla":
		return minecraft.NewMinecraftConfig(), nil
	case "forge":
		return minecraft.NewMinecraftForgeConfig(), nil
	case "fabric":
		return minecraft.NewMinecraftFabricConfig(), nil
	default:
		return nil, fmt.Errorf("unsupported server type %q", serverType)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("failed to encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
