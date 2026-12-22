package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

const testPassword = "temporary-test-password"
const loginBody = `{"username":"tester","password":"` + testPassword + `"}`

func adminTestServer(t *testing.T) *Server {
	t.Helper()
	server := NewServer("127.0.0.1", 0)
	asAdministrator(t, server)
	return server
}

// Exercise the real middleware without putting credentials in world fixtures.
func asAdministrator(t *testing.T, s *Server) {
	t.Helper()
	s.access.local.Directory = t.TempDir()
	if err := s.access.local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	cookie := loginTestAdmin(t, s, "/auth/login")
	handler := s.httpServer.Handler
	s.httpServer.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(cookie)
		handler.ServeHTTP(w, r)
	})
}

func loginTestAdmin(t *testing.T, s *Server, path string) *http.Cookie {
	t.Helper()
	res := prismTestRequest(s, "POST", path, "application/json", []byte(loginBody))
	cookies := res.Result().Cookies()
	if res.Code != 200 || len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure ||
		cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/" ||
		!strings.Contains(res.Body.String(), `"role":"admin"`) || strings.Contains(res.Body.String(), testPassword) {
		t.Fatalf("login: %d %s", res.Code, res.Body)
	}
	return cookies[0]
}

func TestManagementRequiresSession(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "sign in", 0600)
	s, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "/api"} {
		for _, path := range []string{"/servers", "/servers/demo/logs", "/servers/demo/prism-pack", "/servers/demo/rcon", "/servers/demo/stop", "/servers/demo", "/imports/prism", "/imports/prism/id", "/mods/modrinth/search", "/capabilities", "/auth/session", "/account", "/accounts", "/accounts/tester", "/account/password", "/lan-worlds"} {
			for _, method := range []string{"GET", "POST", "PATCH", "DELETE"} {
				res := prismTestRequest(s, method, prefix+path, "", nil)
				if res.Code != 401 {
					t.Fatalf("%s %s%s: %d", method, prefix, path, res.Code)
				}
			}
		}
		if prismTestRequest(s, "GET", prefix+"/healthz", "", nil).Code != 200 {
			t.Fatal("health check blocked")
		}
	}
	if err := s.access.local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s.logger.SetOutput(&logs)
	request := func(method, path string, cookie *http.Cookie, origin string, status int) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(loginBody))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
	}
	cookie := loginTestAdmin(t, s, "/api/auth/login")
	request("GET", "/auth/session", cookie, "", 200)
	request("GET", "/api/servers", cookie, "", 200)
	request("POST", "/api/auth/login", cookie, "https://other.example", 403)
	request("POST", "/servers/demo/stop", cookie, "https://other.example", 403)
	request("POST", "/auth/logout", cookie, "https://other.example", 403)
	request("POST", "/api/auth/logout", cookie, "", 204)
	request("GET", "/servers", cookie, "", 401)
	if strings.Contains(logs.String(), testPassword) || strings.Contains(logs.String(), cookie.Value) {
		t.Fatal("secret logged")
	}
	cookie = loginTestAdmin(t, s, "/auth/login")
	if err := s.access.local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	request("GET", "/api/servers", cookie, "", 401)
	cookie = loginTestAdmin(t, s, "/auth/login")
	if err := s.access.local.SetAdmin("backup", testPassword); err != nil {
		t.Fatal(err)
	}
	if err := s.access.local.RemoveAccount("tester"); err != nil {
		t.Fatal(err)
	}
	request("GET", "/api/servers", cookie, "", 401)
}

func TestLoginFailuresAndExpiry(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	s := NewServer("127.0.0.1", 0)
	if err := s.access.local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		body   string
		status int
	}{
		{strings.Replace(loginBody, "tester", "missing", 1), 401},
		{strings.Replace(loginBody, testPassword, "wrong", 1), 401},
		{`{"role":"admin"}`, 400},
		{strings.Repeat(" ", 8193) + loginBody, 400},
	} {
		res := prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(test.body))
		if res.Code != test.status || len(res.Result().Cookies()) > 0 {
			t.Fatalf("sign in: %d", res.Code)
		}
	}
	s.access.sessions.Lifetime = -time.Second
	cookie := loginTestAdmin(t, s, "/auth/login")
	req := httptest.NewRequest("GET", "/servers", nil)
	req.AddCookie(cookie)
	res := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(res, req)
	if res.Code != 401 {
		t.Fatal("expired session accepted")
	}
	for range 5 {
		s.access.recordLogin("tester", false, time.Now())
	}
	if prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(loginBody)).Code != 429 {
		t.Fatal("missing login throttle")
	}
}

func TestStaleRoleRejected(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	s := NewServer("127.0.0.1", 0)
	if err := s.access.local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	id, revision, ok := s.access.local.Authenticate("tester", testPassword)
	if !ok {
		t.Fatal("login failed")
	}
	id.Role = "player"
	w := httptest.NewRecorder()
	s.access.sessions.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.access.startSession(w, r, id, revision)
	})).ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	r := httptest.NewRequest("GET", "/servers", nil)
	r.AddCookie(w.Result().Cookies()[0])
	w = httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("session role mismatch was not rejected")
	}
}

func TestAnnouncerCredential(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCRUN_DIR", dir)
	t.Setenv("MCRUN_LAN_DISCOVERY", "compose")
	path := filepath.Join(dir, "token")
	t.Setenv("MCRUN_LAN_TOKEN_FILE", path)
	s := NewServer("127.0.0.1", 0)
	if err := s.access.startAnnouncerAccess(); err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(path)
	if err != nil || len(token) == 0 {
		t.Fatal("missing LAN token")
	}
	t.Setenv("MCRUN_LAN_DISCOVERY", "off")
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/lan-worlds", 200}, {"POST", "/lan-worlds", 401}, {"GET", "/servers", 401},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Header.Set("Authorization", "Bearer "+string(token))
		w := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s %s returned %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestRconPasswordIsWriteOnly(t *testing.T) {
	s, cfg := packServer(t)
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/servers", ""}, {"PATCH", "/servers/alpine", `{"maxMemory":"4G"}`},
	} {
		res := prismTestRequest(s, tc.method, tc.path, "application/json", []byte(tc.body))
		if res.Code != 200 || !json.Valid(res.Body.Bytes()) || strings.Contains(res.Body.String(), cfg.RconPassword) || strings.Contains(res.Body.String(), "rconPassword") {
			t.Fatalf("%s %s returned status %d or exposed password", tc.method, tc.path, res.Code)
		}
	}
	meta, err := minecraft.LoadWorldMetadata(cfg.WorldName)
	if err != nil || meta.RconPassword != cfg.RconPassword {
		t.Fatal("lost saved password")
	}
}
