package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/auth"
)

func TestAccountDirectory(t *testing.T) {
	home := setupLifecycle(t)
	writePrismTestFile(t, filepath.Join(home, ".authorization.yaml"), "creator: {quotas: {maxOwned: 7}}\nplayer: {minPasswordLength: 8}", 0600)
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "test", 0600)
	s, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}
	admin := account(t, s, "admin", auth.Admin)
	creator := account(t, s, "creator", auth.Creator)
	player := account(t, s, "player", auth.Player)
	operator := account(t, s, "operator", auth.Operator)
	writePrismTestFile(t, filepath.Join(home, ".admin-broken.json"), "invalid", 0600)
	for _, prefix := range []string{"", "/api"} {
		for _, path := range []string{"/accounts", "/accounts/admin", "/accounts/missing"} {
			for _, client := range []accountClient{creator, player, operator} {
				client("GET", prefix+path, "", 403)
			}
		}
		admin("DELETE", prefix+"/accounts/player", "", 400)
		admin("POST", prefix+"/accounts", "", 405)
		admin("GET", prefix+"/accounts/missing", "", 404)
	}
	list := admin("GET", "/api/accounts", "", 200)
	var users []map[string]string
	if err := json.Unmarshal([]byte(list), &users); err != nil || len(users) != 4 {
		t.Fatal(list)
	}
	for _, u := range users {
		if len(u) != 3 || u["username"] != u["role"] || u["issuer"] != "local" {
			t.Fatal(list)
		}
	}
	creator("POST", "/servers", `{"worldName":"sample","maxMemory":"3G"}`, 201)
	creator("POST", "/servers/sample/access", `{"username":"player"}`, 200)
	owner, _ := s.access.local.Lookup("creator")
	ref, err := json.Marshal(owner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	writePrismTestFile(t, filepath.Join(home, "hidden", "metadata.json"), `{"worldName":"hidden","maxMemory":"2G","owner":`+string(ref)+`}`, 0600)
	writePrismTestFile(t, filepath.Join(home, ".mcrunignore"), "hidden\n", 0600)
	view := creator("GET", "/account", "", 200)
	if view != admin("GET", "/api/accounts/creator", "", 200) {
		t.Fatal("admin and creator profiles disagree")
	}
	var detail accountDetails
	if err := json.Unmarshal([]byte(view), &detail); err != nil || detail.Usage == nil ||
		detail.Usage.Owned != 2 || detail.Usage.MemoryMiB == nil || *detail.Usage.MemoryMiB != 5120 ||
		detail.Usage.StorageBytes == nil || *detail.Usage.StorageBytes <= 0 ||
		len(detail.Owned) != 1 || detail.Owned[0] != "sample" || detail.Quotas.MaxOwned != 7 {
		t.Fatal(view)
	}
	for _, bad := range []string{"hidden", "player", "subject", "salt", "hash", "revision", home} {
		if strings.Contains(view, bad) {
			t.Fatalf("exposed %q in %s", bad, view)
		}
	}
	profile := player("GET", "/api/account?username=admin", "", 200)
	if !strings.Contains(profile, `"assigned":["sample"]`) || !strings.Contains(profile, `"minimumPasswordLength":8`) || strings.Contains(profile, "creator") {
		t.Fatal(profile)
	}
	if body := operator("GET", "/account", "", 200); strings.Contains(body, "sample") {
		t.Fatal(body)
	}
}

func TestSelfServicePassword(t *testing.T) {
	home := setupLifecycle(t)
	writePrismTestFile(t, filepath.Join(home, ".authorization.yaml"), "player: {minPasswordLength: 8}", 0600)
	s := NewServer("127.0.0.1", 0)
	var log bytes.Buffer
	s.logger.SetOutput(&log)
	user := account(t, s, "tester", auth.Player)
	before, _ := s.access.local.Lookup("tester")
	second := prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(loginBody))
	if second.Code != 200 {
		t.Fatal(second.Code)
	}
	const path = "/account/password"
	const change = `{"currentPassword":"` + testPassword + `","newPassword":"changed8"}`
	user("GET", path, "", 405)
	user("POST", path, change+`{}`, 400)
	user("POST", path, `{"role":"admin",`+change[1:], 400)
	user("POST", path, `{"username":"other",`+change[1:], 400)
	user("POST", path, strings.Replace(change, testPassword, "wrong-current", 1), 403)
	user("POST", path, strings.Replace(change, "changed8", "too few chars", 1), 422)
	user("POST", path, strings.Replace(change, "changed8", "short", 1), 422)
	user("POST", path, change, 204)
	user("GET", "/auth/session", "", 401)
	req := httptest.NewRequest("GET", "/account", nil)
	req.AddCookie(second.Result().Cookies()[0])
	rec := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatal("second session still valid")
	}
	if _, _, ok := s.access.local.Authenticate("tester", testPassword); ok {
		t.Fatal("old password still valid")
	}
	after, _, ok := s.access.local.Authenticate("tester", "changed8")
	if !ok || before != after {
		t.Fatal("identity or role changed")
	}
	if s.access.local.ChangeRole("tester", auth.Operator) == nil {
		t.Fatal("short password promotion")
	}
	if !strings.Contains(log.String(), `"action":"account/password"`) {
		t.Fatal("missing password audit")
	}
	for _, secret := range []string{testPassword, "wrong-current", "changed8"} {
		if strings.Contains(log.String(), secret) {
			t.Fatal("credential in audit")
		}
	}
}

func TestPasswordChangeBackoff(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	s := NewServer("127.0.0.1", 0)
	user := account(t, s, "tester", auth.Admin)
	for range 5 {
		user("POST", "/account/password", `{"currentPassword":"wrong","newPassword":"example"}`, 403)
	}
	user("POST", "/account/password", `{"currentPassword":"wrong","newPassword":"example"}`, 429)
	if res := prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(loginBody)); res.Code != 429 {
		t.Fatal("login did not share backoff")
	}
}
