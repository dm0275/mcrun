package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

func TestUpdateServerRconPortConflict(t *testing.T) {
	bin := t.TempDir()
	writePrismTestFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
if [ "$1" = inspect ] && [ "$4" = existing-minecraft ]; then
    echo running
else
    echo 'No such object' >&2
    exit 1
fi
`, 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, tt := range []struct {
		name       string
		enabled    bool
		body       string
		wantStatus int
		wantPort   string
	}{
		{"disable RCON with a port conflict", true, `{"enableRcon":false}`, http.StatusOK, ""},
		{"switch to a free port", true, `{"rconPort":"25576"}`, http.StatusOK, "25576"},
		{"automatically assign a port when enabling RCON", false, `{"enableRcon":true}`, http.StatusOK, "25576"},
		{"reject enabling RCON on an occupied port", false, `{"enableRcon":true,"rconPort":"25575"}`, http.StatusBadRequest, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MCRUN_DIR", t.TempDir())
			existing := minecraft.NewMinecraftForgeConfig()
			existing.WorldName = "existing"
			existing.EnableRcon = true
			cfg := minecraft.NewMinecraftForgeConfig()
			cfg.WorldName = "target"
			cfg.Port = "25566"
			cfg.EnableRcon = tt.enabled
			for _, config := range []*minecraft.MinecraftConfig{existing, cfg} {
				if err := minecraft.SetupDirectories(config); err != nil {
					t.Fatal(err)
				}
				if err := minecraft.SaveServerMetadata(config); err != nil {
					t.Fatal(err)
				}
			}

			server := NewServer("127.0.0.1", 0)
			res := prismTestRequest(server, http.MethodPatch, "/servers/target", "application/json", []byte(tt.body))
			if res.Code != tt.wantStatus {
				t.Fatalf("update: got %d, want %d, body %s", res.Code, tt.wantStatus, res.Body)
			}
			if tt.wantStatus == http.StatusBadRequest && !strings.Contains(res.Body.String(), "RCON port 25575 is reserved by server existing") {
				t.Fatalf("expected port conflict in response, got %s", res.Body)
			}
			meta, err := minecraft.LoadWorldMetadata(cfg.WorldName)
			if err != nil {
				t.Fatal(err)
			}
			if meta.EnableRcon != (tt.wantPort != "") || meta.RconPort != tt.wantPort {
				t.Fatalf("saved RCON enabled=%t, port=%q, expected port=%q", meta.EnableRcon, meta.RconPort, tt.wantPort)
			}
		})
	}
}
