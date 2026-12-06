package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardRoutes(t *testing.T) {
	ui := t.TempDir()
	t.Setenv("MCRUN_DIR", t.TempDir())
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

	for _, test := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", http.StatusOK, index},
		{"/app.js", http.StatusOK, "dashboardAsset"},
		{"/healthz", http.StatusOK, `"status":"ok"`},
		{"/api/healthz", http.StatusOK, `"status":"ok"`},
		{"/api/servers", http.StatusOK, "[]"},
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
