package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/auth"
)

func TestDashboardAccountManagement(t *testing.T) {
	home := setupLifecycle(t)
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "test", 0600)
	writePrismTestFile(t, filepath.Join(home, ".authorization.yaml"), "player: {minPasswordLength: 8}", 0600)
	s, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s.logger.SetOutput(&logs)
	local := s.access.local
	if err := local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	admin := dashboardAdmin(t, s)
	tag := func(name string) string {
		t.Helper()
		return admin("GET", "/api/accounts/"+name, "", "", 200).Header().Get("ETag")
	}
	const suspend = `{"action":"suspend","currentPassword":"` + testPassword + `"}`
	const reactivate = `{"action":"reactivate","currentPassword":"` + testPassword + `"}`
	const promote = `{"action":"role","role":"operator","currentPassword":"` + testPassword + `"}`
	const reset = `{"action":"reset","username":"alex","currentPassword":"` + testPassword + `"}`
	const path = "/accounts/alex"
	creator := account(t, s, "alex", auth.Creator)
	player := account(t, s, "lee", auth.Player)
	operator := account(t, s, "sam", auth.Operator)
	for _, prefix := range []string{"", "/api"} {
		for _, client := range []accountClient{player, creator, operator} {
			client("PATCH", prefix+path, suspend, 403)
		}
		if res := prismTestRequest(s, "PATCH", prefix+path, "application/json", []byte(suspend)); res.Code != 401 {
			t.Fatal(res.Code)
		}
	}
	account(t, s, "other", auth.Admin)
	for _, name := range []string{"tester", "other"} {
		admin("PATCH", "/accounts/"+name, "*", suspend, 409)
		admin("PATCH", "/accounts/"+name, "*", promote, 409)
	}
	admin("PATCH", path, "", suspend, 428)
	admin("PATCH", path, "*", strings.Replace(promote, "operator", "admin", 1), 400)
	admin("PATCH", path, "*", `{"role":"creator",`+suspend[1:], 400)
	admin("PATCH", path, "*", `{"username":"other",`+suspend[1:], 400)
	admin("PATCH", path, tag("alex"), strings.Replace(suspend, testPassword, "wrong-secret", 1), 403)
	admin("POST", "/account-links", "", `{"action":"invite","username":"pending","role":"player","currentPassword":"`+testPassword+`"}`, 200)
	admin("PATCH", "/accounts/pending", "*", suspend, 409)

	creator("POST", "/servers", `{"worldName":"sample"}`, 201)
	creator("POST", "/servers/sample/access", `{"username":"lee"}`, 200)
	meta := filepath.Join(home, "sample", "metadata.json")
	before, err := os.ReadFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := local.Lookup("alex")
	oldTag := tag("alex")
	var link auth.IssuedLink
	if err := json.Unmarshal(admin("POST", "/account-links", oldTag, reset, 200).Body.Bytes(), &link); err != nil || link.Token == "" {
		t.Fatal("missing reset link")
	}
	admin("PATCH", path, oldTag, suspend, 412)
	admin("PATCH", "/api"+path, tag("alex"), suspend, 204)
	creator("GET", "/servers", "", 401)
	if res := prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(strings.Replace(loginBody, "tester", "alex", 1))); res.Code != 401 {
		t.Fatal("suspended sign-in")
	}
	admin("POST", "/account-links", tag("alex"), reset, 409)
	if err := local.RedeemLink(link.Token, "different-password"); err == nil {
		t.Fatal("used reset while suspended")
	}
	profile := admin("GET", path, "", "", 200)
	for _, field := range []string{`"suspended":true`, `"owned":["sample"]`, `"running":1`} {
		if !strings.Contains(profile.Body.String(), field) {
			t.Fatal(profile.Body.String())
		}
	}
	if resolved, ok := s.access.resolve(owner.Principal); !ok || resolved != owner {
		t.Fatal("lost owner for quota checks")
	}
	player("GET", "/servers", "", 200)
	admin("PATCH", path, tag("alex"), reactivate, 204)
	creator("GET", "/servers", "", 401)
	if err := local.RedeemLink(link.Token, "different-password"); err == nil {
		t.Fatal("old reset link reactivated")
	}
	if current, _, ok := local.Authenticate("alex", testPassword); !ok || current != owner {
		t.Fatal("reactivation changed identity")
	}

	admin("PATCH", "/accounts/lee", tag("lee"), promote, 204)
	player("GET", "/servers", "", 401)
	updated, _, ok := local.Authenticate("lee", testPassword)
	if !ok || updated.Role != auth.Operator || !s.canAct(updated, "sample", "stop") || s.canAct(updated, "sample", "delete") {
		t.Fatal("wrong operator capabilities")
	}
	if after, err := os.ReadFile(meta); err != nil || !bytes.Equal(before, after) {
		t.Fatal("world metadata changed")
	}
	if err := local.SetAccount("short", "password", auth.Player); err != nil {
		t.Fatal(err)
	}
	admin("PATCH", "/accounts/short", tag("short"), promote, 422)
	if id, _, ok := local.Authenticate("short", "password"); !ok || id.Role != auth.Player {
		t.Fatal("invalid promotion modified user")
	}
	if !strings.Contains(logs.String(), `"action":"account/suspend","target":"alex"`) ||
		!strings.Contains(logs.String(), `"action":"account/role","target":"lee","role":"operator"`) ||
		!strings.Contains(logs.String(), `"action":"account/reactivate"`) {
		t.Fatal("missing audit details")
	}
	for _, secret := range []string{testPassword, "wrong-secret", oldTag, link.Token} {
		if secret == "" || strings.Contains(logs.String(), secret) {
			t.Fatal("missing edit tag or leaked account secret")
		}
	}
}

func dashboardAdmin(t *testing.T, s *Server) func(string, string, string, string, int) *httptest.ResponseRecorder {
	t.Helper()
	cookie := loginTestAdmin(t, s, "/auth/login")
	return func(method, path, tag, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", tag)
		rec := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, rec.Code, want, rec.Body)
		}
		return rec
	}
}
