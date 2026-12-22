package api

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

func TestDashboardServerAccess(t *testing.T) {
	home := setupLifecycle(t)
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "test", 0600)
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
	alex := account(t, s, "alex", auth.Creator)
	sam := account(t, s, "sam", auth.Creator)
	lee := account(t, s, "lee", auth.Player)
	operator := account(t, s, "op", auth.Operator)
	account(t, s, "other", auth.Admin)
	const access = "/accounts/alex/access"
	const pw = `"currentPassword":"` + testPassword + `"}`
	const assign = `{"action":"assign","world":"sample",` + pw
	const revoke = `{"action":"revoke","world":"sample",` + pw
	const transfer = `{"action":"transfer","world":"sample","disposition":"transfer","recipient":"sam",` + pw
	const remove = `{"disposition":"admin","confirmation":"alex",` + pw
	tag := func(path string) string {
		t.Helper()
		return admin("GET", path, "", "", 200).Header().Get("ETag")
	}
	for _, prefix := range []string{"", "/api"} {
		for _, client := range []accountClient{alex, sam, lee, operator} {
			client("GET", prefix+access, "", 403)
			client("PATCH", prefix+access, transfer, 403)
			client("DELETE", prefix+"/accounts/alex", remove, 403)
		}
		if rec := prismTestRequest(s, "DELETE", prefix+"/accounts/alex", "application/json", []byte(remove)); rec.Code != 401 {
			t.Fatal(rec.Code)
		}
	}
	for _, name := range []string{"other", "tester"} {
		admin("GET", "/accounts/"+name+"/access", "", "", 409)
		admin("DELETE", "/accounts/"+name, "*", strings.Replace(remove, "alex", name, 1), 409)
	}
	alex("POST", "/servers", `{"worldName":"sample","minMemory":"1G","maxMemory":"2G"}`, 201)
	const member = "/api/accounts/lee/access"
	old := tag(member)
	admin("PATCH", member, "", assign, 428)
	admin("PATCH", member, old, strings.Replace(assign, testPassword, "secret-wrong", 1), 403)
	admin("PATCH", member, old, assign, 204)
	if !strings.Contains(lee("GET", "/servers", "", 200), "sample") {
		t.Fatal("assignment missing")
	}
	admin("PATCH", member, old, revoke, 412)
	admin("PATCH", member, tag(member), revoke, 204)
	if strings.Contains(lee("GET", "/servers", "", 200), "sample") {
		t.Fatal("still assigned")
	}
	old = tag(access)
	alex("POST", "/servers/sample/access", `{"username":"lee"}`, 200)
	alex("POST", "/servers/sample/access", `{"username":"sam"}`, 200)
	admin("PATCH", access, old, transfer, 412)
	admin("PATCH", access, tag(access), assign, 409)
	admin("PATCH", access, tag(access), strings.Replace(transfer, `"sam"`, `"lee"`, 1), 409)
	admin("PATCH", access, tag(access), strings.Replace(transfer, `"sam"`, `"alex"`, 1), 400)
	old = tag(access)
	if err := local.RemoveAccount("sam"); err != nil {
		t.Fatal(err)
	}
	sam = account(t, s, "sam", auth.Creator)
	admin("PATCH", access, old, transfer, 412)
	alex("POST", "/servers/sample/access", `{"username":"sam"}`, 200)
	admin("PATCH", "/api"+access, tag(access), transfer, 204)
	alex("DELETE", "/servers/sample", "", 403)
	if !strings.Contains(sam("GET", "/account", "", 200), `"owned":["sample"]`) {
		t.Fatal("transfer missing")
	}
	meta, err := minecraft.LoadWorldMetadata("sample")
	other, _ := local.Lookup("lee")
	if err != nil || len(meta.Assigned) != 1 || !other.Matches(meta.Assigned[0]) {
		t.Fatal("unexpected membership", meta, err)
	}
	const control = `{"action":"transfer","world":"sample","disposition":"admin",` + pw
	admin("PATCH", "/accounts/sam/access", tag("/accounts/sam/access"), control, 204)
	admin("PATCH", access, tag(access), strings.Replace(assign, "assign", "adopt", 1), 204)
	admin("PATCH", "/accounts/sam/access", tag("/accounts/sam/access"), strings.Replace(assign, "assign", "adopt", 1), 409)
	admin("DELETE", "/accounts/alex", tag(access), strings.Replace(remove, "alex", "sam", 1), 400)
	admin("DELETE", "/accounts/alex", tag(access), `{"confirmation":"alex",`+pw, 400)
	admin("DELETE", "/accounts/alex", tag(access), remove, 204)
	alex("GET", "/servers", "", 401)
	meta, err = minecraft.LoadWorldMetadata("sample")
	if err != nil || meta.Owner != nil || len(meta.Assigned) != 1 || minecraft.GetServerStatus("sample") != "running" {
		t.Fatal("account deletion affected running world", err)
	}
	if !strings.Contains(lee("GET", "/servers", "", 200), "sample") {
		t.Fatal("lost unrelated grant")
	}
	if strings.Contains(logs.String(), testPassword) || strings.Contains(logs.String(), "secret-wrong") || !strings.Contains(logs.String(), `"recipient":"sam"`) || !strings.Contains(logs.String(), `"action":"account/delete"`) {
		t.Fatal("invalid audit events")
	}
	if _, err := os.Stat(filepath.Join(home, "docker-compose-sample.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestDashboardDeleteAndTransferBatch(t *testing.T) {
	home := setupLifecycle(t)
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "test", 0600)
	s, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}
	local := s.access.local
	if err := local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	admin := dashboardAdmin(t, s)
	alex := account(t, s, "alex", auth.Creator)
	account(t, s, "sam", auth.Creator)
	src, _ := local.Lookup("alex")
	dst, _ := local.Lookup("sam")
	write := func(name string, owner auth.Principal, member auth.Principal) {
		data, err := json.Marshal(minecraft.ServerMetadata{WorldName: name, Owner: &owner, Assigned: []auth.Principal{member}, MaxMemory: "2G", MinMemory: "1G"})
		if err != nil {
			t.Fatal(err)
		}
		writePrismTestFile(t, filepath.Join(home, name, "metadata.json"), string(data), 0600)
	}
	write("sample", src.Principal, dst.Principal)
	write("private", src.Principal, dst.Principal)
	write("another", dst.Principal, src.Principal)
	writePrismTestFile(t, filepath.Join(home, ".mcrunignore"), "private\nanother\n", 0600)
	writePrismTestFile(t, os.Getenv("DOCKER_STATE"), "running\n", 0600)
	const path = "/accounts/alex"
	const pw = `"currentPassword":"` + testPassword + `"}`
	const remove = `{"confirmation":"alex","disposition":"transfer","recipient":"sam",` + pw
	tag := func() string {
		t.Helper()
		rec := admin("GET", path+"/access", "", "", 200)
		for _, bad := range []string{"private", "another", "subject", "revision"} {
			if strings.Contains(rec.Body.String(), bad) {
				t.Fatal(rec.Body)
			}
		}
		if !strings.Contains(rec.Body.String(), `"hiddenOwned":1`) || !strings.Contains(rec.Body.String(), `"hiddenAssigned":1`) {
			t.Fatal(rec.Body)
		}
		return rec.Header().Get("ETag")
	}
	admin("PATCH", path+"/access", tag(), `{"action":"transfer","world":"private","disposition":"admin",`+pw, 409)
	for _, tc := range []struct {
		q       auth.Quotas
		message string
	}{
		{auth.Quotas{MaxOwned: 2}, "2 servers"},
		{auth.Quotas{MaxMemoryMiB: 1024}, "per server"},
		{auth.Quotas{MaxTotalMemoryMiB: 5000}, "combined"},
		{auth.Quotas{MaxRunning: 2}, "running"},
		{auth.Quotas{MaxStorageMiB: 1}, "storage"},
	} {
		s.access.policy.Creator.Quotas = tc.q
		if tc.q.MaxStorageMiB > 0 {
			writePrismTestFile(t, filepath.Join(home, "private", "world.dat"), strings.Repeat("x", 1<<20), 0600)
		}
		res := admin("DELETE", path, tag(), remove, 422)
		if !strings.Contains(res.Body.String(), tc.message) {
			t.Fatal(res.Body)
		}
		m, err := minecraft.LoadWorldMetadata("sample")
		if err != nil || m.Owner == nil || !src.Matches(*m.Owner) || len(m.Assigned) != 1 {
			t.Fatal("partial change")
		}
		alex("GET", "/servers", "", 200)
	}
	s.access.policy.Creator.Quotas = auth.Quotas{MaxOwned: 3, MaxRunning: 3, MaxTotalMemoryMiB: 6144, MaxStorageMiB: 2}
	before := tag()
	admin("PATCH", path, admin("GET", path, "", "", 200).Header().Get("ETag"), `{"action":"suspend",`+pw, 204)
	admin("DELETE", path, before, remove, 412)
	var events bytes.Buffer
	s.logger.SetOutput(&events)
	admin("DELETE", "/api"+path, tag(), remove, 204)
	_, raw, found := strings.Cut(events.String(), "audit ")
	var event auditEvent
	if !found || json.Unmarshal([]byte(raw), &event) != nil || event.Action != "account/delete" ||
		event.Disposition != "transfer" || event.Recipient != "sam" || event.Target != "alex" ||
		event.HiddenOwned != 1 || event.HiddenAssigned != 1 || len(event.Worlds) != 1 || event.Worlds[0] != "sample" ||
		strings.Contains(raw, "private") || strings.Contains(raw, "another") {
		t.Fatal("missing or unsafe deletion audit")
	}
	if _, ok := local.Account("alex"); ok {
		t.Fatal("account survived")
	}
	for _, name := range []string{"sample", "private", "another"} {
		m, err := minecraft.LoadWorldMetadata(name)
		if err != nil || m.Owner == nil || !dst.Matches(*m.Owner) || len(m.Assigned) != 0 {
			t.Fatal("incomplete transfer", name, err)
		}
	}
	var link auth.IssuedLink
	res := admin("POST", "/account-links", "", `{"action":"invite","username":"invited","role":"player","worlds":["sample"],`+pw, 200)
	if err := json.Unmarshal(res.Body.Bytes(), &link); err != nil || link.Token == "" {
		t.Fatal("missing invitation")
	}
	preview := admin("GET", "/accounts/invited/access", "", "", 200)
	admin("DELETE", "/accounts/invited", preview.Header().Get("ETag"), `{"confirmation":"invited","disposition":"admin",`+pw, 204)
	if err := local.RedeemLink(link.Token, testPassword); err == nil {
		t.Fatal("deleted invitation still usable")
	}
	m, err := minecraft.LoadWorldMetadata("sample")
	if err != nil || len(m.Assigned) != 0 {
		t.Fatal("pending grant survived")
	}
}

func TestTransferPermissions(t *testing.T) {
	a := accessControl{}
	a.policy.Creator.Capabilities = []string{"view.own"}
	user := auth.LocalAccount{Identity: auth.Identity{Role: auth.Creator}}
	if a.canOwn(user) {
		t.Fatal("missing create grant")
	}
	a.policy.Creator.Capabilities = []string{"create", "view.own"}
	if !a.canOwn(user) {
		t.Fatal("valid creator")
	}
	user.Suspended = true
	if a.canOwn(user) {
		t.Fatal("suspended recipient")
	}
	user.Suspended = false
	user.Pending = true
	if a.canOwn(user) {
		t.Fatal("pending recipient")
	}
	for _, m := range []minecraft.ServerMetadata{{EnableRcon: true}, {MountDirs: []string{"config"}}, {ImportedMods: []string{"mod.jar"}}} {
		if canReceiveServer(a.policy.Creator, &m) {
			t.Fatal("missing configuration permissions")
		}
	}
}
