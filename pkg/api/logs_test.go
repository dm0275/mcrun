package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerLogs(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, world := range []string{"forge", "hidden"} {
		if err := os.Mkdir(filepath.Join(home, world), 0o755); err != nil {
			t.Fatal(err)
		}
		writePrismTestFile(t, filepath.Join(home, "docker-compose-"+world+".yaml"), "services: {}\n", 0o644)
	}
	writePrismTestFile(t, filepath.Join(home, ".mcrunignore"), "hidden\n", 0o644)
	writePrismTestFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
set -eu
case "$1" in
  ps)
    test "$2 $3 $4 $5" = "--all --no-trunc --filter label=com.docker.compose.service=forge"
    printf 'another-minecraft\tother-id\t%s/docker-compose-forge.yaml\n' "$MCRUN_DIR"
    printf 'forge-minecraft\tforeign-id\t/another/docker-compose-forge.yaml\n'
    if test "$MODE" != missing; then
      printf 'forge-minecraft\tgame-id\t%s/docker-compose-forge.yaml\n' "$MCRUN_DIR"
    fi ;;
  logs)
    test "$2" = --tail && test "$4" = game-id || exit 1
    case "$MODE" in
      fail) echo 'sensitive Docker error' >&2; exit 1 ;;
      large) printf '%0524300dEND' 0 ;;
      progress) printf '10%%\r50%%\r100%%\r\nDone\r\n' ;;
      *) printf '\033[32m[INFO]\033[0m tail=%s\n' "$3"; echo '[WARN] message' >&2 ;;
    esac ;;
  *) exit 1 ;;
esac
`, 0o755)

	s := NewServer("127.0.0.1", 0)
	const path = "/servers/forge/logs"
	for _, tc := range []struct {
		method, url, mode string
		status            int
		want              string
	}{
		{"GET", path, "", 200, "[INFO] tail=200\n[WARN] message\n"},
		{"GET", path + "?tail=50", "", 200, "[INFO] tail=50\n[WARN] message\n"},
		{"GET", path + "?tail=1000", "", 200, "[INFO] tail=1000\n[WARN] message\n"},
		{"GET", path + "?tail=2", "progress", 200, "100%\nDone\n"},
		{"GET", path + "?tail=1", "", 200, "[WARN] message\n"},
		{"GET", path, "missing", 204, ""},
		{"GET", path, "fail", 503, "Could not read server logs"},
		{"POST", path, "", 405, "method not allowed"},
		{"GET", "/servers/hidden/logs", "", 404, "server not found"},
		{"GET", "/servers/unknown/logs", "", 404, "server not found"},
		{"GET", "/servers/-bad/logs", "", 400, "world name"},
	} {
		t.Run(tc.method+" "+tc.url+" "+tc.mode, func(t *testing.T) {
			t.Setenv("MODE", tc.mode)
			res := prismTestRequest(s, tc.method, tc.url, "", nil)
			body := res.Body.String()
			if res.Code != tc.status || !strings.Contains(body, tc.want) || strings.Contains(body, "sensitive") {
				t.Fatalf("got %d %q, want %d containing %q", res.Code, body, tc.status, tc.want)
			}
			if res.Code == http.StatusOK && (res.Header().Get("Cache-Control") != "no-store" ||
				res.Header().Get("Content-Type") != "text/plain; charset=utf-8" || body != tc.want) {
				t.Fatalf("unexpected log response %v %q", res.Header(), body)
			}
		})
	}
	for _, value := range []string{"", "0", "-1", "1001", "all", "50&tail=100"} {
		res := prismTestRequest(s, http.MethodGet, path+"?tail="+value, "", nil)
		if res.Code != http.StatusBadRequest {
			t.Errorf("tail=%q returned %d", value, res.Code)
		}
	}
	t.Setenv("MODE", "large")
	res := prismTestRequest(s, http.MethodGet, path, "", nil)
	if res.Code != 200 || res.Body.Len() != 512<<10 || !strings.HasSuffix(res.Body.String(), "END") ||
		res.Header().Get("X-Logs-Truncated") != "true" {
		t.Fatalf("oversized log response: %d %v, %d bytes", res.Code, res.Header(), res.Body.Len())
	}
}
