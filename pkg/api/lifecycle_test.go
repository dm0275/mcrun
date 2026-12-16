package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Keep the API's Docker commands inside a temporary directory. The browser
// integration test uses the same state transitions as the HTTP tests.
func setupLifecycle(t *testing.T) string {
	t.Helper()
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	t.Setenv("MCRUN_LAN_DISCOVERY", "off")
	t.Setenv("MCRUN_GAME_HOST", "localhost")
	t.Setenv("PATH", bin)
	t.Setenv("DOCKER_FAILURE", "")
	t.Setenv("DOCKER_STATE", filepath.Join(bin, "state"))
	script := `#!/bin/sh
set -eu
case "$1" in
  ps) exit 0 ;;
  inspect)
    if [ -f "$DOCKER_STATE" ]; then
      read -r status < "$DOCKER_STATE"
      echo "$status"
    else
      echo "No such object" >&2
      exit 1
    fi ;;
  compose)
    [ "$2" = -f ] && [ "$3" = "$MCRUN_DIR/docker-compose-sample.yaml" ] && [ -f "$3" ] || exit 2
    case "$4" in
      config)
        if [ "$DOCKER_FAILURE" = config ]; then echo '{"services":{}}'; exit 0; fi
        echo '{"services":{"sample":{"container_name":"sample-minecraft","image":"dm0275/minecraft-server:1.20.1"}}}' ;;
      up)
        [ "$5" = -d ] || exit 2
        if [ "$DOCKER_FAILURE" = up ]; then echo "port is already allocated" >&2; exit 1; fi
        echo running > "$DOCKER_STATE" ;;
      down)
        if [ "$DOCKER_FAILURE" = down ]; then exit 1; fi
        echo stopped > "$DOCKER_STATE" ;;
      *) exit 2 ;;
    esac ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestServerLifecycle(t *testing.T) {
	home := setupLifecycle(t)
	server := NewServer("127.0.0.1", 0)
	request := func(method, path, body string, want int, status string) {
		t.Helper()
		req := httptest.NewRequest(method, "/servers"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		server.httpServer.Handler.ServeHTTP(res, req)
		var reply struct{ WorldName, Status, Error string }
		if err := json.Unmarshal(res.Body.Bytes(), &reply); err != nil || res.Code != want {
			t.Fatalf("%s %s: expected HTTP %d, got %d %s", method, path, want, res.Code, res.Body)
		}
		if want >= 400 {
			if reply.Error == "" || reply.Status != "" {
				t.Fatalf("expected error for %s: %s", path, res.Body)
			}
		} else if reply.WorldName != "sample" || reply.Status != status || reply.Error != "" {
			t.Fatalf("unexpected result for %s: %s", path, res.Body)
		}
	}
	request("POST", "/sample/start", "", http.StatusNotFound, "")
	request("POST", "/sample/stop", "", http.StatusNotFound, "")
	request("POST", "", `{"worldName":"sample"}`, http.StatusCreated, "starting")
	request("POST", "/sample/stop", "", http.StatusAccepted, "stopping")
	t.Setenv("DOCKER_FAILURE", "config")
	request("POST", "/sample/start", "", http.StatusBadRequest, "")
	t.Setenv("DOCKER_FAILURE", "up")
	request("POST", "/sample/start", "", http.StatusConflict, "")
	t.Setenv("DOCKER_FAILURE", "")
	request("POST", "/sample/start", "", http.StatusAccepted, "starting")

	compose := filepath.Join(home, "docker-compose-sample.yaml")
	world := filepath.Join(home, "sample")
	save := filepath.Join(world, "world", "level.dat")
	if err := os.WriteFile(save, []byte("progress"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_FAILURE", "down")
	request("POST", "/sample/stop", "", http.StatusInternalServerError, "")
	request("DELETE", "/sample", "", http.StatusInternalServerError, "")
	if got, err := os.ReadFile(save); err != nil || string(got) != "progress" {
		t.Fatalf("failed delete lost world data: %v", err)
	}
	if _, err := os.Stat(compose); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DOCKER_FAILURE", "")
	request("DELETE", "/sample", "", http.StatusAccepted, "deleted")
	for _, name := range []string{world, compose} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s to be gone: %v", name, err)
		}
	}
	request("DELETE", "/sample", "", http.StatusNotFound, "")
}
