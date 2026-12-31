//go:build integration

package api

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Run with npm run test:integration from ui. Only the Go process needs the
// isolated Docker stub. Keep the original PATH for Playwright and Chromium.
func TestDashboardIntegration(t *testing.T) {
	ui, err := filepath.Abs("../../ui")
	if err != nil {
		t.Fatal(err)
	}
	browserEnv := os.Environ()
	home := setupLifecycle(t)
	server, err := NewServerWithUI("127.0.0.1", 0, filepath.Join(ui, "dist"))
	if err != nil {
		t.Fatal(err)
	}
	if err := server.access.local.SetAdmin("tester", testPassword); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"creator", "operator", "player"} {
		if err := server.access.local.SetAccount(role, testPassword, role); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.access.local.SetAccount("retiring", testPassword, "creator"); err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.httpServer.Handler)
	defer httpServer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(ui, "node_modules", ".bin", "playwright"),
		"test", "--config=playwright.integration.config.ts")
	cmd.Dir = ui
	cmd.Env = append(browserEnv, "MCRUN_TEST_URL="+httpServer.URL)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sample", "docker-compose-sample.yaml", "rejected"} {
		if _, err := os.Stat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected server resource after browser test: %s (%v)", name, err)
		}
	}
}
