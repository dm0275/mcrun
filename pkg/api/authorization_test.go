package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

type accountClient func(method, path, body string, status int) string

func account(t *testing.T, s *Server, name, role string) accountClient {
	t.Helper()
	if err := s.access.local.SetAccount(name, testPassword, role); err != nil {
		t.Fatal(err)
	}
	res := prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(strings.Replace(loginBody, "tester", name, 1)))
	if res.Code != 200 || len(res.Result().Cookies()) != 1 || !strings.Contains(res.Body.String(), `"role":"`+role+`"`) {
		t.Fatalf("login: %d %s", res.Code, res.Body)
	}
	cookie := res.Result().Cookies()[0]
	return func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s %s: got %d want %d: %s", name, method, path, rec.Code, status, rec.Body)
		}
		return strings.TrimSpace(rec.Body.String())
	}
}

func TestRoleBoundaries(t *testing.T) {
	home := setupLifecycle(t)
	ui := t.TempDir()
	writePrismTestFile(t, filepath.Join(ui, "index.html"), "session", 0600)
	s, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}
	owner := account(t, s, "alex", auth.Creator)
	other := account(t, s, "chris", auth.Creator)
	admin := account(t, s, "root", auth.Admin)
	op := account(t, s, "helper", auth.Operator)
	player := account(t, s, "sam", auth.Player)
	const world = "/servers/sample"
	const create = `{"worldName":"sample","owner":{"username":"chris"},"assigned":[{"username":"sam"}]}`
	writePrismTestFile(t, filepath.Join(home, "docker-compose-legacy.yaml"), "reserved", 0600)
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), filepath.Join(home, "linked")); err != nil {
		t.Fatal(err)
	}
	owner("POST", "/servers", `{"worldName":"legacy"}`, 409)
	owner("POST", "/servers", `{"worldName":"linked"}`, 409)
	owner("POST", "/servers", `{"worldName":"../invalid"}`, 400)
	owner("POST", "/api/servers", create, 201)
	meta, err := minecraft.LoadWorldMetadata("sample")
	if err != nil || meta.Owner == nil || meta.Owner.Username != "alex" || len(meta.Assigned) != 0 {
		t.Fatal("creator not recorded from session")
	}
	other("POST", "/servers", create, 409)
	owner("POST", "/servers", create, 409)
	for _, c := range []accountClient{op, player, other} {
		if body := c("GET", "/api/servers", "", 200); body != "[]" {
			t.Fatalf("leaked %s", body)
		}
		c("DELETE", world, "", 403)
		c("POST", "/api"+world+"/stop", "", 403)
		c("PATCH", world, `{"maxMemory":"1G"}`, 403)
		c("GET", world+"/prism-pack", "", 403)
		c("GET", world+"/access", "", 403)
		c("GET", "/lan-worlds", "", 403)
	}
	player("POST", "/imports/prism", "", 403)
	player("POST", "/servers", create, 403)
	owner("POST", world+"/access", `{"username":"chris"}`, 200)
	other("DELETE", world, "", 403)
	other("POST", world+"/access", `{"username":"sam"}`, 403)
	other("PATCH", world, `{"mods":[]}`, 403)
	owner("POST", world+"/access", `{"username":"sam"}`, 200)
	admin("POST", world+"/access", `{"username":"helper"}`, 200)
	owner("PATCH", world, `{"maxMemory":"4G"}`, 200)
	owner("PATCH", world, `{"mods":[]}`, 200)
	if body := owner("POST", world+"/mounts?path=extra", "", 201); strings.Contains(body, "assigned") || strings.Contains(body, "owner") {
		t.Fatalf("private fields in folder response: %s", body)
	}
	body := player("GET", "/servers", "", 200)
	for _, bad := range []string{home, "path", "alex", "helper", "rcon", "maxMemory", "assigned", "mods", "image"} {
		if strings.Contains(body, bad) {
			t.Fatalf("player received %s", body)
		}
	}
	if !strings.Contains(body, `"capabilities":["view","pack"]`) {
		t.Fatal(body)
	}
	player("GET", world+"/prism-pack", "", 422)
	player("PATCH", world+"/prism-pack/mods", `{"excludedMods":[],"expectedUpdatedAt":"2026-01-01T00:00:00Z"}`, 403)
	player("GET", world+"/logs", "", 403)
	player("POST", world+"/start", "", 403)
	player("POST", world+"/rcon", `{"command":"list"}`, 403)
	op("POST", world+"/stop", "", 202)
	op("POST", world+"/start", "", 202)
	op("POST", world+"/rcon", `{"command":"list"}`, 400)
	op("PATCH", world, `{"mods":[]}`, 403)
	op("PATCH", world+"/lan-discovery", `{"showInLanGames":true}`, 403)
	op("POST", world+"/mounts?path=extra", "", 403)
	op("POST", world+"/access", `{"username":"chris"}`, 403)
	op("DELETE", world, "", 403)
	owner("DELETE", world+"/access", `{"username":"sam"}`, 200)
	player("GET", world+"/prism-pack", "", 403)
	owner("DELETE", world, "", 202)
	admin("POST", "/servers", create, 201)
	owner("DELETE", world, "", 403)
	admin("DELETE", world, "", 202)
}

func TestQuotaAndReusedUsername(t *testing.T) {
	home := setupLifecycle(t)
	writePrismTestFile(t, filepath.Join(home, ".authorization.yaml"), "creator:\n  quotas: {maxOwned: 1, maxMemoryMiB: 4096, maxStorageMiB: 1}\n", 0600)
	s := NewServer("127.0.0.1", 0)
	c := account(t, s, "host", auth.Creator)
	c("POST", "/servers", `{"worldName":"sample","maxMemory":"100G"}`, 422)
	c("POST", "/servers", `{"worldName":"sample","maxMemory":"default"}`, 422)
	c("POST", "/servers", `{"worldName":"sample"}`, 201)
	c("PATCH", "/servers/sample", `{"minMemory":"12G"}`, 422)
	c("PATCH", "/servers/sample", `{"maxMemory":"5G"}`, 422)
	writePrismTestFile(t, filepath.Join(home, ".mcrunignore"), "sample\n", 0600)
	c("POST", "/servers", `{"worldName":"another"}`, 422)
	if err := os.WriteFile(filepath.Join(home, "sample", "world", "save"), make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	c("POST", "/servers/sample/start", "", 422)
	c("PATCH", "/servers/sample", `{"maxMemory":"4G"}`, 422)
	reset := account(t, s, "host", auth.Creator)
	c("GET", "/servers", "", 401)
	reset("GET", "/servers/sample/access", "", 200)
	if err := s.access.local.RemoveAccount("host"); err != nil {
		t.Fatal(err)
	}
	replacement := account(t, s, "host", auth.Creator)
	replacement("DELETE", "/servers/sample", "", 403)
}

func TestScopedQuotas(t *testing.T) {
	home := setupLifecycle(t)
	s := NewServer("127.0.0.1", 0)
	owner := account(t, s, "owner", auth.Creator)
	owner("POST", "/servers", `{"worldName":"sample"}`, 201)
	meta, err := minecraft.LoadWorldMetadata("sample")
	if err != nil {
		t.Fatal(err)
	}
	meta.WorldName = "extra"
	data, _ := json.Marshal(meta)
	if err := os.Mkdir(filepath.Join(home, "extra"), 0700); err != nil {
		t.Fatal(err)
	}
	writePrismTestFile(t, filepath.Join(home, "extra", "metadata.json"), string(data), 0600)
	op := account(t, s, "helper", auth.Operator)
	owner("POST", "/servers/sample/access", `{"username":"helper"}`, 200)
	s.access.policy.Creator.Quotas.MaxRunning = 1
	op("POST", "/servers/sample/start", "", 422)
	owner("POST", "/servers", `{"worldName":"third"}`, 422)
	s.access.policy.Creator.Quotas.MaxTotalMemoryMiB = 6000
	owner("PATCH", "/servers/sample", `{"maxMemory":"4G"}`, 422)
	s.access.policy.Creator.Capabilities = []string{"view.own", "mods.own"}
	owner("PATCH", "/servers/sample", `{"mods":[],"maxMemory":"3G"}`, 403)
	owner("POST", "/servers", `{"worldName":"third"}`, 403)
	owner("POST", "/imports/prism", "", 403)
	owner("DELETE", "/servers/sample", "", 403)
}

func TestPrismUploadsBelongToOnePrincipal(t *testing.T) {
	uploads := newPrismUploads()
	path := filepath.Join(t.TempDir(), "archive")
	writePrismTestFile(t, path, "example", 0600)
	p := auth.Principal{Issuer: "local", Subject: "first"}
	other := auth.Principal{Issuer: "https://id.example", Subject: "first"}
	uploads.slots <- struct{}{}
	uploads.save("id", path, 7, p)
	defer uploads.remove("id", p)
	uploads.remove("id", other)
	if _, _, err := uploads.open("id", other); !os.IsNotExist(err) {
		t.Fatal("upload shared across accounts")
	}
	f, _, err := uploads.open("id", p)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}
