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

func TestDashboardInvitations(t *testing.T) {
	home := setupLifecycle(t)
	writePrismTestFile(t, filepath.Join(home, ".authorization.yaml"), "player: {minPasswordLength: 8}", 0600)
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "test", 0600)
	s, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s.logger.SetOutput(&logs)
	admin := account(t, s, "root", auth.Admin)
	const path = "/account-links"
	const invite = `{"action":"invite","role":"player","username":"sam","worlds":["sample"],"currentPassword":"` + testPassword + `"}`
	for _, prefix := range []string{"", "/api"} {
		if res := prismTestRequest(s, "POST", prefix+path, "application/json", []byte(invite)); res.Code != 401 {
			t.Fatal(res.Code)
		}
		for _, role := range []string{auth.Creator, auth.Operator, auth.Player} {
			account(t, s, role, role)("POST", prefix+path, invite, 403)
		}
	}
	admin("POST", path, strings.Replace(invite, "player", "admin", 1), 400)
	admin("POST", path, strings.Replace(invite, testPassword, "bad-password", 1), 403)
	admin("POST", path, invite, 400)
	if _, ok := s.access.local.Lookup("sam"); ok {
		t.Fatal("invalid assignment created account")
	}
	admin("POST", "/servers", `{"worldName":"sample"}`, 201)
	var issued auth.IssuedLink
	if err := json.Unmarshal([]byte(admin("POST", "/api"+path, invite, 200)), &issued); err != nil || issued.Token == "" {
		t.Fatal("no invitation")
	}
	admin("POST", path, invite, 409)
	admin("POST", path, `{"action":"reset","username":"root","currentPassword":"`+testPassword+`"}`, 409)
	admin("POST", path, `{"action":"reset","username":"sam","currentPassword":"`+testPassword+`"}`, 409)
	for _, endpoint := range []string{"/accounts", "/accounts/sam"} {
		data := admin("GET", endpoint, "", 200)
		if !strings.Contains(data, `"pending":true`) || strings.Contains(data, issued.Token) || strings.Contains(data, "linkDigest") {
			t.Fatal("bad pending account response")
		}
	}
	payload := `{"token":"` + issued.Token + `","password":"newpass8"}`
	inspect := prismTestRequest(s, "POST", "/api/auth/link/inspect", "application/json", []byte(`{"token":"`+issued.Token+`"}`))
	if inspect.Code != 200 || !strings.Contains(inspect.Body.String(), `"minimumPasswordLength":8`) || inspect.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("bad preview")
	}
	const redeem = "/auth/link/redeem"
	cross := httptest.NewRequest("POST", redeem, strings.NewReader(payload))
	cross.Header.Set("Content-Type", "application/json")
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(rec, cross)
	if rec.Code != 403 {
		t.Fatal("cross-site redemption")
	}
	if res := prismTestRequest(s, "POST", redeem, "text/plain", []byte(payload)); res.Code != 415 {
		t.Fatal(res.Code)
	}
	if res := prismTestRequest(s, "POST", redeem, "application/json", []byte(`{"role":"admin",`+payload[1:])); res.Code != 400 {
		t.Fatal(res.Code)
	}
	if res := prismTestRequest(s, "POST", redeem, "application/json", []byte(payload)); res.Code != 204 || len(res.Result().Cookies()) > 0 {
		t.Fatal("activation response")
	}
	if res := prismTestRequest(s, "POST", redeem, "application/json", []byte(payload)); res.Code != 400 {
		t.Fatal("replay")
	}
	user, _, ok := s.access.local.Authenticate("sam", "newpass8")
	if !ok || user.Role != auth.Player || !s.canAct(user, "sample", "view") || s.canAct(user, "sample", "delete") {
		t.Fatal("wrong activated access")
	}
	if !strings.Contains(logs.String(), `"action":"account-links/invite"`) {
		t.Fatal("missing account audit")
	}
	for _, secret := range []string{testPassword, "bad-password", issued.Token, "newpass8"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("credential in audit")
		}
	}
}
