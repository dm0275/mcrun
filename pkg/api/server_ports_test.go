package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

func TestCreateServerPortAssignment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	bin := t.TempDir()
	writePrismTestFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
case "$1" in
    ps) printf 'gateway\t0.0.0.0:25567-25568->25567-25568/tcp, [::]:25577->25577/tcp, 0.0.0.0:25569->25569/udp\n' ;;
    inspect) echo 'No such object' >&2; exit 1 ;;
    compose) exit 0 ;;
esac
`, 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	server := NewServer("127.0.0.1", 0)
	request := func(path, body string, status int) string {
		t.Helper()
		res := prismTestRequest(server, http.MethodPost, path, "application/json", []byte(body))
		if res.Code != status {
			t.Fatalf("POST %s: got %d, want %d, body %s", path, res.Code, status, res.Body)
		}
		return res.Body.String()
	}
	checkPorts := func(world, game, rcon string) {
		t.Helper()
		meta, err := minecraft.LoadWorldMetadata(world)
		if err != nil {
			t.Fatal(err)
		}
		if meta.Port != game || meta.RconPort != rcon || meta.EnableRcon != (rcon != "") {
			t.Fatalf("%s ports: got game %s and RCON %s, want %s and %s", world, meta.Port, meta.RconPort, game, rcon)
		}
		compose, err := os.ReadFile(filepath.Join(home, "docker-compose-"+world+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(compose), `"`+game+`:25565"`) ||
			(rcon != "" && !strings.Contains(string(compose), `"`+rcon+`:25575"`)) {
			t.Fatalf("assigned ports missing from %s Compose file", world)
		}
	}

	request("/servers", `{"worldName":"alpha","enableRcon":true}`, http.StatusCreated)
	checkPorts("alpha", "25565", "25575")
	request("/servers/alpha/stop", "", http.StatusAccepted)
	writePrismTestFile(t, filepath.Join(home, ".mcrunignore"), "alpha\nlegacy\n", 0o644)
	if err := os.Mkdir(filepath.Join(home, "legacy"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePrismTestFile(t, filepath.Join(home, "docker-compose-legacy.yaml"), "services:\n  legacy:\n    ports:\n      - '25592:25565'\n", 0o644)
	server = NewServer("127.0.0.1", 0)
	request("/servers", `{"worldName":"bravo","port":"25576","enableRcon":true}`, http.StatusCreated)
	checkPorts("bravo", "25576", "25578")
	request("/servers", `{"worldName":"charlie","enableRcon":true,"rconPort":"25566"}`, http.StatusCreated)
	checkPorts("charlie", "25569", "25566")
	request("/servers", `{"worldName":"alpha"}`, http.StatusCreated)
	checkPorts("alpha", "25565", "25575")

	for _, tt := range []struct{ options, want string }{
		{`"port":"25575"`, "game port 25575 is reserved by server alpha"},
		{`"enableRcon":true,"rconPort":"25565"`, "RCON port 25565 is reserved by server alpha"},
		{`"port":"25567"`, "game port 25567 is published by container gateway"},
		{`"port":"25592"`, "game port 25592 is reserved by server legacy"},
		{`"port":"25580","enableRcon":true,"rconPort":"25580"`, "game port and RCON port must differ"},
		{`"port":"65536"`, "game port must be Auto or a number"},
	} {
		body := request("/servers", `{"worldName":"invalid",`+tt.options+`}`, http.StatusBadRequest)
		if !strings.Contains(body, tt.want) {
			t.Errorf("expected %q in %s", tt.want, body)
		}
	}

	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, world := range []string{"delta", "echo"} {
		go func(world string) {
			other := NewServer("127.0.0.1", 0)
			body := []byte(`{"worldName":"` + world + `"}`)
			responses <- prismTestRequest(other, http.MethodPost, "/servers", "application/json", body)
		}(world)
	}
	for i := 0; i < cap(responses); i++ {
		if res := <-responses; res.Code != http.StatusCreated {
			t.Errorf("concurrent create: %d %s", res.Code, res.Body)
		}
	}
	ports := make(map[string]bool)
	for _, world := range []string{"delta", "echo"} {
		meta, err := minecraft.LoadWorldMetadata(world)
		if err != nil {
			t.Fatal(err)
		}
		ports[meta.Port] = true
	}
	if !ports["25570"] || !ports["25571"] {
		t.Fatalf("concurrent creation picked the wrong ports: %v", ports)
	}
}
