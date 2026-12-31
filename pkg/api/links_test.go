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
	admin := account(t, s, "tester", auth.Admin)
	withTag := dashboardAdmin(t, s)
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
	withTag("POST", path, "*", `{"action":"reset","username":"tester","currentPassword":"`+testPassword+`"}`, 409)
	pendingTag := withTag("GET", "/accounts/sam", "", "", 200).Header().Get("ETag")
	withTag("POST", path, pendingTag, `{"action":"reset","username":"sam","currentPassword":"`+testPassword+`"}`, 409)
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
	var recorded bool
	for _, line := range strings.Split(logs.String(), "\n") {
		_, raw, ok := strings.Cut(line, "audit ")
		if !ok {
			continue
		}
		var event auditEvent
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			t.Fatal(err)
		}
		if event.Action == "account-links/invite" && event.Status == 200 && event.Target == "sam" &&
			event.Role == "player" && len(event.Worlds) == 1 && event.Worlds[0] == "sample" {
			recorded = true
		}
	}
	if !recorded {
		t.Fatal("missing account audit")
	}
	for _, secret := range []string{testPassword, "bad-password", issued.Token, "newpass8"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("credential in audit")
		}
	}
}

func TestLinkChangesRequireReviewedAccount(t *testing.T) {
	setupLifecycle(t)
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "test", 0600)
	s, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}
	l := s.access.local
	if err := l.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	admin := dashboardAdmin(t, s)
	const path = "/account-links"
	const params = `"username":"sam","currentPassword":"` + testPassword + `"}`
	const invite = `{"action":"invite","role":"player",` + params
	const reset = `{"action":"reset",` + params
	const reissue = `{"action":"reissue",` + params
	const revoke = `{"action":"revoke",` + params
	tag := func() string {
		t.Helper()
		value := admin("GET", "/api/accounts/sam", "", "", 200).Header().Get("ETag")
		if value == "" {
			t.Fatal("missing profile version")
		}
		return value
	}
	admin("POST", path, "", invite, 200)
	old := tag()
	admin("POST", path, "", reissue, 428)
	var latest auth.IssuedLink
	if err := json.Unmarshal(admin("POST", "/api"+path, old, reissue, 200).Body.Bytes(), &latest); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{reissue, revoke} {
		admin("POST", path, old, body, 412)
	}
	if err := l.RedeemLink(latest.Token, testPassword); err != nil {
		t.Fatal("stale edit invalidated replacement invitation")
	}
	old = tag()
	if err := l.RemoveAccount("sam"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccount("sam", testPassword, auth.Creator); err != nil {
		t.Fatal(err)
	}
	admin("POST", path, "", reset, 428)
	admin("POST", "/api"+path, old, reset, 412)
	if user, ok := l.Account("sam"); !ok || user.LinkExpires != 0 {
		t.Fatal("replacement account received reset")
	}
	current := tag()
	admin("POST", path, current, reset, 200)
	admin("POST", path, current, revoke, 412)
	admin("POST", path, tag(), revoke, 204)
}

func TestAssignmentEligibilityAcrossForms(t *testing.T) {
	home := setupLifecycle(t)
	writePrismTestFile(t, filepath.Join(home, ".authorization.yaml"), "player: {capabilities: []}", 0600)
	s := NewServer("127.0.0.1", 0)
	admin := account(t, s, "tester", auth.Admin)
	owner := account(t, s, "owner", auth.Creator)
	account(t, s, "lee", auth.Player)
	account(t, s, "sam", auth.Operator)
	owner("POST", "/servers", `{"worldName":"sample"}`, 201)
	const path = "/servers/sample/access"
	const member = `{"username":"sam"}`
	owner("POST", path, member, 200)
	if err := s.access.local.SetSuspended("sam", true); err != nil {
		t.Fatal(err)
	}
	owner("DELETE", path, member, 200)
	for _, client := range []accountClient{owner, admin} {
		client("POST", path, member, 400)
		client("POST", path, `{"username":"lee"}`, 400)
	}
	admin("POST", "/account-links", `{"action":"invite","role":"player","username":"guest","worlds":["sample"],"currentPassword":"`+testPassword+`"}`, 400)
	if _, ok := s.access.local.Lookup("guest"); ok {
		t.Fatal("invalid invitation created account")
	}
	if err := s.access.local.SetSuspended("sam", false); err != nil {
		t.Fatal(err)
	}
	if data := owner("GET", path, "", 200); !strings.Contains(data, `"members":[]`) {
		t.Fatal("grant saved for suspended user", data)
	}
	owner("POST", path, member, 200)
}
