package minecraft

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupDirectoriesRejectsExternalSymlinks(t *testing.T) {
	for _, name := range []string{"world", "mods", "config", "server.properties", "metadata.json"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("MCRUN_DIR", home)
			cfg := NewMinecraftForgeConfig()
			cfg.WorldName = "forge-world"
			cfg.MountDirs = []string{"config"}
			world := filepath.Join(home, cfg.WorldName)
			if err := os.Mkdir(world, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), filepath.Join(world, name)); err != nil {
				t.Fatal(err)
			}
			if err := SetupDirectories(cfg); !errors.Is(err, ErrOutsideDataDir) {
				t.Fatalf("expected an error for an external %s symlink, got %v", name, err)
			}
		})
	}
}

func TestValidateResolvedCompose(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "forge-world")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(root, "external")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name    string
		image   string
		source  string
		wantErr bool
	}{
		{"approved", ServerImage + ":forge-1.20.1", filepath.Join(root, "mods"), false},
		{"other image", "alpine:latest", filepath.Join(root, "mods"), true},
		{"external path", ServerImage + ":forge-1.20.1", outside, true},
		{"external symlink", ServerImage + ":forge-1.20.1", link, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := map[string]any{
				"container_name": "forge-world-minecraft",
				"image":          test.image,
				"volumes": []map[string]string{
					{"type": "bind", "source": test.source, "target": "/opt/minecraft/mods"},
				},
			}
			body, err := json.Marshal(map[string]any{"services": map[string]any{"forge-world": service}})
			if err != nil {
				t.Fatal(err)
			}
			if err := validateResolvedCompose(body, home, "forge-world"); (err != nil) != test.wantErr {
				t.Fatalf("validateResolvedCompose() = %v, want error %v", err, test.wantErr)
			}
		})
	}
}

func TestProvisioningAcceptsWorldRelativeMounts(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	cfg := NewMinecraftForgeConfig()
	cfg.WorldName = "Forge-World_1.20"
	cfg.MountDirs = []string{"config/extra"}
	if err := SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cfg.dockerComposeFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `target: "/opt/minecraft/config/extra"`) {
		t.Fatal("Compose file is missing the nested mount")
	}
}

func TestProvisioningPreservesSharedMountAndLinkedComposeContents(t *testing.T) {
	cfg := provisionTestWorld(t)
	backup := filepath.Join(cfg.McRunDir, "saved-compose.yaml")
	if err := os.Link(cfg.dockerComposeFile, backup); err != nil {
		t.Fatal(err)
	}
	before := readTestFile(t, backup)
	shared := filepath.Join(cfg.McRunDir, "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(cfg.RootDir, "config")); err != nil {
		t.Fatal(err)
	}
	cfg.MountDirs = []string{"config/nested"}
	if err := GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(shared, "nested")); err != nil || !info.IsDir() {
		t.Fatalf("missing shared mount: %v", err)
	}
	if readTestFile(t, backup) != before || readTestFile(t, cfg.dockerComposeFile) == before {
		t.Fatal("expected only the active Compose file to change")
	}
}
