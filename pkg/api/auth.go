package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/dm0275/mcrun/pkg/auth"
)

type identityKey struct{}

// An OIDC provider can supply its own session validation and principal
// lookup without changing the world policy or the stored ownership keys.
type identityDirectory interface {
	Current(auth.Identity, string) bool
	Resolve(auth.Principal) (auth.Identity, bool)
}

type accessControl struct {
	directories map[string]identityDirectory
	local       auth.Local
	policy      auth.Policy
	policyErr   error
	sessions    *scs.SessionManager
	lanToken    string
	logins      chan struct{}
	profiles    chan struct{}
	mu          sync.Mutex
	failures    map[string]loginFailure
}

func newAccessControl(directory string) *accessControl {
	sessions := scs.New()
	sessions.Cookie.Name = "__Host-mcrun"
	sessions.Cookie.Secure = true
	sessions.Cookie.HttpOnly = true
	sessions.Cookie.SameSite = http.SameSiteStrictMode
	sessions.Cookie.Persist = false
	sessions.HashTokenInStore = true
	sessions.Lifetime = 12 * time.Hour
	policy, err := auth.LoadPolicy(directory)
	a := &accessControl{policy: policy, policyErr: err,
		local:    auth.Local{Directory: directory},
		sessions: sessions,
		logins:   make(chan struct{}, 2),
		profiles: make(chan struct{}, 2),
		failures: make(map[string]loginFailure),
	}
	a.directories = map[string]identityDirectory{auth.LocalIssuer: &a.local}
	return a
}

func (a *accessControl) resolve(p auth.Principal) (auth.Identity, bool) {
	dir := a.directories[p.Issuer]
	if dir == nil {
		return auth.Identity{}, false
	}
	id, ok := dir.Resolve(p)
	return id, ok && id.Matches(p) && auth.ValidRole(id.Role)
}

// Compose shares only this short-lived inventory credential with the
// unprivileged announcer. Rotate it whenever the API process starts.
func (a *accessControl) startAnnouncerAccess() error {
	path := os.Getenv("MCRUN_LAN_TOKEN_FILE")
	if path == "" || strings.TrimSpace(os.Getenv("MCRUN_LAN_DISCOVERY")) != "compose" {
		return nil
	}
	a.lanToken = rand.Text()
	// The private volume is read-only in the announcer, which runs as nobody.
	return os.WriteFile(path, []byte(a.lanToken), 0644)
}

// Both URL prefixes pass through this handler after stripping /api.
// Unrecognized routes stay admin-only. World handlers check their action under the provisioning lock.
func (a *accessControl) protect(next http.Handler) http.Handler {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/auth/logout":
			if id, ok := a.identity(r); ok {
				audit(r).Actor = id.Principal
			}
			next.ServeHTTP(w, r)
			return
		case "/healthz", "/auth/login", "/auth/link/inspect", "/auth/link/redeem":
			next.ServeHTTP(w, r)
			return
		case "/lan-worlds":
			if r.Method == http.MethodGet && a.lanToken != "" && subtle.ConstantTimeCompare(
				[]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.lanToken)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
		}
		id, ok := a.identity(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "sign in to continue")
			return
		}
		audit(r).Actor = id.Principal
		if !a.allowRoute(id, r) {
			writeError(w, http.StatusForbidden, "permission denied")
			return
		}
		ctx := context.WithValue(r.Context(), identityKey{}, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
	return http.NewCrossOriginProtection().Handler(a.sessions.LoadAndSave(handler))
}

func (a *accessControl) identity(r *http.Request) (auth.Identity, bool) {
	ctx := r.Context()
	id := auth.Identity{
		Principal: auth.Principal{Issuer: a.sessions.GetString(ctx, "issuer"), Username: a.sessions.GetString(ctx, "username"),
			Subject: a.sessions.GetString(ctx, "subject")},
		Role: a.sessions.GetString(ctx, "role"),
	}
	dir := a.directories[id.Issuer]
	return id, dir != nil && auth.ValidRole(id.Role) && dir.Current(id, a.sessions.GetString(ctx, "revision"))
}

type loginFailure struct {
	count int
	last  time.Time
	until time.Time
}

// Keep the global work bound separate from per-username backoff. Track
// unknown users the same way, without trusting proxy-supplied addresses.
func (a *accessControl) retryAfter(name string, now time.Time) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.failures[name].until.Sub(now)
}

func (a *accessControl) recordLogin(name string, ok bool, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ok {
		delete(a.failures, name)
		return
	}
	const limit = 2048
	f, found := a.failures[name]
	if !found && len(a.failures) >= limit {
		var oldest string
		var first time.Time
		for key, entry := range a.failures {
			if first.IsZero() || entry.last.Before(first) {
				oldest, first = key, entry.last
			}
		}
		delete(a.failures, oldest)
	}
	if now.Sub(f.last) >= 15*time.Minute {
		f.count = 0
	}
	f.last = now
	f.count++
	if f.count >= 5 {
		f.until = now.Add(30 * time.Second << min(f.count-5, 3))
	}
	a.failures[name] = f
}

// Sign-in and current-password verification share the same cost and rate limits.
func (a *accessControl) beginPasswordCheck(w http.ResponseWriter, key string) bool {
	if delay := a.retryAfter(key, time.Now()); delay > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(delay/time.Second)+1))
		writeError(w, 429, "too many sign-in attempts, try again later")
		return false
	}
	select {
	case a.logins <- struct{}{}:
		return true
	default:
		writeError(w, 429, "sign-in busy, try again shortly")
		return false
	}
}

func (a *accessControl) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method not allowed")
		return
	}
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/json" {
		writeError(w, 415, "expected JSON credentials")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, 400, "invalid sign-in request")
		return
	}
	key := input.Username
	if !auth.ValidUsername(key) {
		key = ""
	}
	audit(r).Target = key
	if !a.beginPasswordCheck(w, key) {
		return
	}
	defer func() { <-a.logins }()
	id, revision, ok := a.local.Authenticate(input.Username, input.Password)
	a.recordLogin(key, ok, time.Now())
	if !ok {
		writeError(w, 401, "incorrect username or password")
		return
	}
	audit(r).Actor = id.Principal
	a.startSession(w, r, id, revision)
}

// A future OIDC callback can start the same session after verifying the
// provider identity and resolving its locally authorized role.
func (a *accessControl) startSession(w http.ResponseWriter, r *http.Request, id auth.Identity, revision string) {
	ctx := r.Context()
	if err := a.sessions.RenewToken(ctx); err != nil {
		writeError(w, 500, "could not create session")
		return
	}
	a.sessions.Put(ctx, "username", id.Username)
	a.sessions.Put(ctx, "issuer", id.Issuer)
	a.sessions.Put(ctx, "subject", id.Subject)
	a.sessions.Put(ctx, "role", id.Role)
	a.sessions.Put(ctx, "revision", revision)
	a.writeIdentity(w, id)
}

func (a *accessControl) session(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	a.writeIdentity(w, identity(r))
}

func (a *accessControl) logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method not allowed")
		return
	}
	if err := a.sessions.Destroy(r.Context()); err != nil {
		writeError(w, 500, "could not end session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func identity(r *http.Request) auth.Identity {
	return r.Context().Value(identityKey{}).(auth.Identity)
}

func (a *accessControl) writeIdentity(w http.ResponseWriter, id auth.Identity) {
	writeJSON(w, 200, struct {
		auth.Identity
		auth.Role
	}{id, a.policy.For(id.Role)})
}

func (a *accessControl) allowRoute(id auth.Identity, r *http.Request) bool {
	if a.policyErr != nil {
		return false
	}
	if id.Role == auth.Admin {
		return true
	}
	role := a.policy.For(id.Role)
	switch path := r.URL.Path; {
	case path == "/account", path == "/account/password", path == "/auth/session", path == "/capabilities", strings.HasPrefix(path, "/servers/"):
		return true
	case path == "/servers":
		return r.Method == http.MethodGet || r.Method == http.MethodPost && role.Allows("create") && role.Allows("view.own")
	case strings.HasPrefix(path, "/mods/modrinth/"):
		return role.Allows("mods.own") || role.Allows("mods.assigned")
	case path == "/imports/prism" || strings.HasPrefix(path, "/imports/prism/"):
		return role.Allows("create") && role.Allows("view.own") && role.Allows("import") && role.Allows("mods.own")
	default:
		return false
	}
}
