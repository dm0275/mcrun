package minecraft

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateComposeFile(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	cfg := NewMinecraftConfig()
	cfg.WorldName = "server1"
	cfg.EnableCmdBlock = true
	cfg.Seed = "1"
	if err := SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfg.dockerComposeFile); err != nil {
		t.Fatal(err)
	}

	cfg.WorldDir = t.TempDir()
	if err := GenerateComposeFile(cfg); err == nil {
		t.Fatal("generated a Compose file with a world path outside MCRUN_DIR")
	}
}

func TestGetComposeFile(t *testing.T) {
	mcRunDir := t.TempDir()

	type args struct {
		mcconfig *MinecraftConfig
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantErr bool
	}{
		{
			name: "success",
			args: args{
				mcconfig: &MinecraftConfig{
					WorldName: "server1",
					McRunDir:  mcRunDir,
				},
			},
			want:    fmt.Sprintf("%s/docker-compose-server1.yaml", mcRunDir),
			wantErr: false,
		},
		{
			name: "failure",
			args: args{
				mcconfig: &MinecraftConfig{
					WorldName: "server1",
					McRunDir:  "/invalid/dir",
				},
			},
			want:    "",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MCRUN_DIR", tt.args.mcconfig.McRunDir)

			if !tt.wantErr {
				os.Create(fmt.Sprintf("%s/docker-compose-server1.yaml", tt.args.mcconfig.McRunDir))
			}

			got, err := GetComposeFile(tt.args.mcconfig)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetComposeFile() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("GetComposeFile() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStartServer(t *testing.T) {
	cfg := provisionTestWorld(t)
	cfg.MinMemory, cfg.MaxMemory = "2G", "6G"
	installComposeStub(t, cfg.dockerComposeFile, `
[ "$#" -eq 5 ] && [ "$4" = up ] && [ "$5" = -d ] || exit 2
[ "$JAVA_MIN_MEM" = 2G ] && [ "$JAVA_MAX_MEM" = 6G ] || exit 3
`)
	if err := StartServer(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMPOSE_FAILURE", "port is already allocated")
	if err := StartServer(cfg); !errors.Is(err, ErrPortBind) {
		t.Fatalf("expected port conflict, got %v", err)
	}
	t.Setenv("COMPOSE_FAILURE", "daemon unavailable")
	if err := StartServer(cfg); err == nil || errors.Is(err, ErrPortBind) {
		t.Fatalf("expected a non-port error, got %v", err)
	}
}

func TestStopServer(t *testing.T) {
	cfg := provisionTestWorld(t)
	installComposeStub(t, cfg.dockerComposeFile, `[ "$#" -eq 4 ] && [ "$4" = down ] || exit 2`)
	if err := StopServer(cfg.dockerComposeFile); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMPOSE_FAILURE", "daemon unavailable")
	if err := StopServer(cfg.dockerComposeFile); err == nil {
		t.Fatal("stop succeeded after Compose failed")
	}
}

func installComposeStub(t *testing.T, composeFile, check string) {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("COMPOSE_FAILURE", "")
	t.Setenv("EXPECTED_COMPOSE", composeFile)
	script := `#!/bin/sh
set -eu
[ "$1" = compose ] && [ "$2" = -f ] && [ "$3" = "$EXPECTED_COMPOSE" ] || exit 1
` + check + `
if [ -n "$COMPOSE_FAILURE" ]; then
	echo "$COMPOSE_FAILURE" >&2
	exit 1
fi
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}
