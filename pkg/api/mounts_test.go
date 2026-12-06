package api

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/minecraft"
)

func TestAddServerMount(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("MCRUN_PRISM_MAX_UPLOAD_MIB", "")
	cfg := minecraft.NewMinecraftForgeConfig()
	cfg.WorldName = "mount-test"
	cfg.Seed = "custom-seed"
	if err := minecraft.SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := minecraft.GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}

	server := NewServer("127.0.0.1", 0)
	add := func(path string, zip []byte, want int) {
		t.Helper()
		contentType := ""
		if zip != nil {
			contentType = "application/zip"
		}
		target := "/servers/mount-test/mounts?path=" + url.QueryEscape(path)
		res := prismTestRequest(server, http.MethodPost, target, contentType, zip)
		if res.Code != want {
			t.Fatalf("mount %q: got %d, want %d, body %s", path, res.Code, want, res.Body)
		}
	}

	add("extra/empty", nil, http.StatusCreated)
	if info, err := os.Stat(filepath.Join(cfg.RootDir, "extra", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty mount was not created: %v", err)
	}
	archive := makePrismTestZIP(t, map[string]string{"nested/settings.json": "configuration"})
	add("packs/server", archive, http.StatusCreated)
	add("packs", nil, http.StatusConflict)
	add("packs/server", archive, http.StatusConflict)
	add("mods/hidden", nil, http.StatusBadRequest)
	add("../outside", nil, http.StatusBadRequest)
	add("invalid", makePrismTestZIP(t, map[string]string{"../outside": "invalid"}), http.StatusBadRequest)
	if _, err := os.Stat(filepath.Join(cfg.RootDir, "invalid")); !os.IsNotExist(err) {
		t.Fatalf("invalid mount was published: %v", err)
	}
	if payload, err := os.ReadFile(filepath.Join(cfg.RootDir, "packs", "server", "nested", "settings.json")); err != nil || string(payload) != "configuration" {
		t.Fatalf("unexpected uploaded file: %q, %v", payload, err)
	}
	meta, err := minecraft.LoadWorldMetadata(cfg.WorldName)
	if err != nil || !slices.Equal(meta.MountDirs, []string{"extra/empty", "packs/server"}) {
		t.Fatalf("unexpected saved mounts: %+v, %v", meta, err)
	}
	compose, err := os.ReadFile(filepath.Join(cfg.McRunDir, "docker-compose-mount-test.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"LEVEL_SEED=custom-seed", "/opt/minecraft/extra/empty", "/opt/minecraft/packs/server", "/opt/minecraft/world"} {
		if !strings.Contains(string(compose), value) {
			t.Errorf("missing %q in saved Compose", value)
		}
	}
}
