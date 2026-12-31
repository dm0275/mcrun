package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
)

type revokingDirectory struct {
	identityDirectory
	revoke func()
}

func (d *revokingDirectory) Current(id auth.Identity, revision string) bool {
	valid := d.identityDirectory.Current(id, revision)
	if valid && d.revoke != nil {
		d.revoke()
		d.revoke = nil
	}
	return valid
}

func TestRevokedRequestsCannotCommit(t *testing.T) {
	for _, action := range []string{"create", "delete", "access"} {
		t.Run(action, func(t *testing.T) {
			home := setupLifecycle(t)
			s := NewServer("127.0.0.1", 0)
			admin := account(t, s, "root", auth.Admin)
			if err := s.access.local.SetAdmin("backup", testPassword); err != nil {
				t.Fatal(err)
			}
			if action != "create" {
				admin("POST", "/servers", `{"worldName":"sample"}`, 201)
			}
			// Deterministically change the account after the initial middleware
			// check and before the request acquires the provisioning lock.
			s.access.directories[auth.LocalIssuer] = &revokingDirectory{&s.access.local, func() {
				var err error
				switch action {
				case "delete":
					err = s.access.local.ChangeRole("root", auth.Player)
				case "access":
					err = s.access.local.SetAdmin("root", testPassword)
				case "create":
					err = s.access.local.RemoveAccount("root")
				}
				if err != nil {
					t.Fatal(err)
				}
			}}
			switch action {
			case "create":
				admin("POST", "/servers", `{"worldName":"sample"}`, 401)
				if _, err := os.Stat(filepath.Join(home, "sample")); !os.IsNotExist(err) {
					t.Fatal("revoked create wrote a world")
				}
			case "delete":
				admin("DELETE", "/servers/sample", "", 401)
				if _, err := minecraft.LoadWorldMetadata("sample"); err != nil {
					t.Fatal(err)
				}
			case "access":
				admin("DELETE", "/servers/sample/access", `{"username":"sam"}`, 401)
			}
		})
	}
}

func TestRestrictedPrismFolders(t *testing.T) {
	home := setupLifecycle(t)
	s := NewServer("127.0.0.1", 0)
	owner := account(t, s, "owner", auth.Creator)
	id, _ := s.access.local.Lookup("owner")
	archive := makePrismTestZIP(t, map[string]string{
		"mmc-pack.json":              prismTestProfile("47.4.10"),
		"minecraft/mods/example.jar": "demo",
		"minecraft/config/test.toml": "test",
	})
	path := filepath.Join(t.TempDir(), "instance.zip")
	if err := os.WriteFile(path, archive, 0600); err != nil {
		t.Fatal(err)
	}
	s.prism.slots <- struct{}{}
	s.prism.save("pack", path, int64(len(archive)), id.Principal)
	defer s.prism.remove("pack", id.Principal)
	s.access.policy.Creator.Capabilities = slices.DeleteFunc(s.access.policy.Creator.Capabilities, func(c string) bool { return c == "update.own" })
	const start = `{"worldName":"sample","prismImportId":"pack"`
	for _, folders := range []string{"", `,"prismMountDirs":["config"]`} {
		owner("POST", "/servers", start+folders+"}", 403)
		if _, err := os.Stat(filepath.Join(home, "sample")); !os.IsNotExist(err) {
			t.Fatal("restricted import wrote data")
		}
	}
	owner("POST", "/servers", start+`,"prismMountDirs":[]}`, 201)
	meta, err := minecraft.LoadWorldMetadata("sample")
	if err != nil || len(meta.MountDirs) != 0 || meta.Owner == nil || !id.Matches(*meta.Owner) {
		t.Fatal("mod-only import changed folders or owner")
	}
}

func TestQuotaRequiresReadableOwnership(t *testing.T) {
	home := setupLifecycle(t)
	s := NewServer("127.0.0.1", 0)
	owner := account(t, s, "owner", auth.Creator)
	owner("POST", "/servers", `{"worldName":"sample"}`, 201)
	file := filepath.Join(home, "sample", "metadata.json")
	for _, bad := range []string{"{", `{"worldName":"another"}`, `{"worldName":"sample","owner":{}}`, ""} {
		if bad == "" {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		} else {
			writePrismTestFile(t, file, bad, 0600)
		}
		if msg := owner("POST", "/servers", `{"worldName":"next"}`, 422); !strings.Contains(msg, "verify world quotas") {
			t.Fatal(msg)
		}
	}
}

func TestLoginBackoffIsPerAccount(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	s := NewServer("127.0.0.1", 0)
	if err := s.access.local.SetAccount("tester", testPassword, auth.Player); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		res := prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(strings.Replace(loginBody, testPassword, "incorrect", 1)))
		if res.Code != 401 {
			t.Fatalf("login returned %d", res.Code)
		}
	}
	res := prismTestRequest(s, "POST", "/auth/login", "application/json", []byte(loginBody))
	if res.Code != 429 || res.Header().Get("Retry-After") == "" {
		t.Fatal("missing per-account delay")
	}
	account(t, s, "other", auth.Player)
	now := time.Now()
	if s.access.retryAfter("tester", now.Add(time.Minute)) > 0 {
		t.Fatal("delay did not expire")
	}
	s.access.recordLogin("tester", false, now.Add(time.Minute))
	if s.access.retryAfter("tester", now.Add(time.Minute)) != time.Minute {
		t.Fatal("backoff did not increase")
	}
	s.access.recordLogin("tester", true, now.Add(2*time.Minute))
	if _, exists := s.access.failures["tester"]; exists {
		t.Fatal("success did not clear failures")
	}
}

func TestPortPrivacyAndAudit(t *testing.T) {
	setupLifecycle(t)
	s := NewServer("127.0.0.1", 0)
	var log bytes.Buffer
	s.logger.SetOutput(&log)
	owner := account(t, s, "alex", auth.Creator)
	user := account(t, s, "sam", auth.Creator)
	owner("POST", "/servers", `{"worldName":"sample","port":"25565"}`, 201)
	if body := user("POST", "/servers", `{"worldName":"other","port":"25565"}`, 400); strings.Contains(body, "sample") {
		t.Fatal("port error leaked another world")
	}
	owner("POST", "/servers/sample/access", `{"username":"sam"}`, 200)
	user("POST", "/servers/sample/rcon", `{"command":"sensitive command"}`, 403)
	owner("DELETE", "/imports/prism/private-upload-token", "", 204)
	owner("DELETE", "/servers/sample", "", 202)
	for _, secret := range []string{testPassword, "private-upload-token", "sensitive command"} {
		if strings.Contains(log.String(), secret) {
			t.Fatal("sensitive data logged")
		}
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(log.String(), "\n") {
		_, raw, found := strings.Cut(line, "audit ")
		if !found {
			continue
		}
		var e auditEvent
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		if e.Actor.Subject == "" {
			t.Fatal("missing actor")
		}
		if e.Action == "auth/login" && e.Status == 200 {
			seen["login"] = true
		}
		if e.World != "sample" {
			continue
		}
		if e.Action == "access" && e.Actor.Username == "alex" && e.Target == "sam" && e.Status == 200 {
			seen["access"] = true
		}
		if e.Action == "rcon" && e.Actor.Username == "sam" && e.Status == 403 {
			seen["denied"] = true
		}
		if e.Method == http.MethodDelete && e.Actor.Username == "alex" && e.Status == 202 {
			seen["delete"] = true
		}
	}
	if len(seen) != 4 {
		t.Fatalf("incomplete audit %v", seen)
	}
}

func TestLegacyRconCannotAuthenticate(t *testing.T) {
	home := setupLifecycle(t)
	s := adminTestServer(t)
	writePrismTestFile(t, filepath.Join(home, "sample", "metadata.json"), `{"worldName":"sample","enableRcon":true,"rconPassword":"minecraft"}`, 0600)
	req := httptest.NewRequest("POST", "/servers/sample/rcon", strings.NewReader(`{"command":"list"}`))
	rec := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(rec, req)
	if rec.Code != 409 {
		t.Fatalf("legacy secret accepted: %d", rec.Code)
	}
}

func TestAuditLeavesResponseBodyToHTTP(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	s := NewServer("127.0.0.1", 0)
	var log bytes.Buffer
	s.logger.SetOutput(&log)
	handler := s.auditRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("private console output"))
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/servers/sample/rcon", nil))
	if rec.Code != 200 || rec.Body.String() != "private console output" || rec.Header().Get("Content-Type") != "text/plain" ||
		!strings.Contains(log.String(), `"status":200`) || strings.Contains(log.String(), "private console output") {
		t.Fatal("audit changed the response or logged its body")
	}
}
