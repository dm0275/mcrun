package minecraft

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPrismLoaderCacheRejectsRedirectedWorld(t *testing.T) {
	cfg := provisionTestWorld(t)
	pack, err := LoadPrismPack(cfg.WorldName, false)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	docker := "#!/bin/sh\necho MC_SERVER_TYPE=forge\necho MC_VERSION=1.20.1\necho FORGE_VERSION=47.4.29\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(docker), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	// The world path can change between loading the pack and saving the
	// detection result. A cache miss must leave the new destination alone.
	outside := t.TempDir()
	target := filepath.Join(outside, metadataFileName)
	if err := os.WriteFile(target, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(cfg.RootDir, cfg.RootDir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, cfg.RootDir); err != nil {
		t.Fatal(err)
	}
	if got := pack.forgeVersion(context.Background()); got != "47.4.29" {
		t.Fatalf("expected detected version, got %q", got)
	}
	if readTestFile(t, target) != "unchanged" {
		t.Fatal("loader cache changed metadata outside the data directory")
	}
}
