package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCreateRejectsDisallowedProvisioning(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MCRUN_DIR", dataDir)
	server := NewServer("127.0.0.1", 0)

	for _, test := range []struct {
		name    string
		body    string
		message string
	}{
		{"image repository", `{"worldName":"forge-world","type":"forge","image":"alpine"}`, "server images must use"},
		{"invalid image tag", `{"worldName":"forge-world","version":"other/image"}`, "valid Docker image tag"},
		{"parent path", `{"worldName":".."}`, "world name must start"},
		{"absolute mount", `{"worldName":"forge-world","mountDirs":["/tmp"]}`, "must be a relative directory"},
		{"parent mount", `{"worldName":"forge-world","mountDirs":["../other"]}`, "must be a relative directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/servers", strings.NewReader(test.body))
			result := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(result, req)
			if result.Code != http.StatusBadRequest || !strings.Contains(result.Body.String(), test.message) {
				t.Fatalf("create: %d %s", result.Code, result.Body)
			}
		})
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil || len(entries) > 0 {
		t.Fatalf("forbidden requests changed MCRUN_DIR: %v, %v", entries, err)
	}
}
