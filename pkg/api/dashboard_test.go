package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDashboardRoutes(t *testing.T) {
	ui := t.TempDir()
	t.Setenv("MCRUN_DIR", t.TempDir())
	t.Setenv("MCRUN_LAN_DISCOVERY", "off")
	t.Setenv("MCRUN_GAME_HOST", "minecraft.example.test")
	index := `<div id="root"></div>`
	if err := os.WriteFile(filepath.Join(ui, "index.html"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "app.js"), []byte("dashboardAsset"), 0o644); err != nil {
		t.Fatal(err)
	}
	server, err := NewServerWithUI("127.0.0.1", 0, ui)
	if err != nil {
		t.Fatal(err)
	}

	asAdministrator(t, server)

	for _, test := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", http.StatusOK, index},
		{"/app.js", http.StatusOK, "dashboardAsset"},
		{"/healthz", http.StatusOK, `"status":"ok"`},
		{"/api/healthz", http.StatusOK, `"status":"ok"`},
		{"/api/capabilities", http.StatusOK, `"lanDiscovery":false,"gameHost":"minecraft.example.test"`},
		{"/api/servers", http.StatusOK, "[]"},
		{"/api/lan-worlds", http.StatusOK, "[]"},
		{"/api/app.js", http.StatusNotFound, "404 page not found"},
	} {
		t.Run(test.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, test.path, nil)
			res := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(res, req)
			if res.Code != test.status || !strings.Contains(res.Body.String(), test.body) {
				t.Fatalf("got response %d %q, want %d containing %q", res.Code, res.Body.String(), test.status, test.body)
			}
		})
	}
}

func TestLANInventoryWaitsForLegacyRetirement(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Compose LAN discovery requires Linux")
	}
	t.Setenv("MCRUN_DIR", t.TempDir())
	t.Setenv("MCRUN_LAN_DISCOVERY", "compose")
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writePrismTestFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
case "$1" in
  info) printf 'linux\tDebian\t6.12.76-amd64\n' ;;
  ps) test "$MCRUN_TEST_MIGRATION_READY" = yes ;;
  *) exit 1 ;;
esac
`, 0o755)
	s := adminTestServer(t)
	t.Setenv("MCRUN_TEST_MIGRATION_READY", "no")
	res := prismTestRequest(s, http.MethodGet, "/lan-worlds", "", nil)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("inventory while migration fails: %d %s", res.Code, res.Body.String())
	}
	t.Setenv("MCRUN_TEST_MIGRATION_READY", "yes")
	res = prismTestRequest(s, http.MethodGet, "/lan-worlds", "", nil)
	if res.Code != http.StatusOK || strings.TrimSpace(res.Body.String()) != "[]" {
		t.Fatalf("inventory after migration: %d %s", res.Code, res.Body.String())
	}
}
