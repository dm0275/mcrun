package minecraft

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestGeneratedWorldMountOwnership(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to exercise Linux mount ownership")
	}
	home := t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	cfg := NewMinecraftForgeConfig()
	cfg.WorldName = "forge-world"
	cfg.MountDirs = []string{"config", "extra/new"}
	if err := SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := GenerateServerConfig(cfg.ServerConfigFile); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(cfg.RootDir, "config", "nested")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(configDir, "settings.toml")
	cacheFile := filepath.Join(home, "shared")
	for _, path := range []string{configFile, cacheFile} {
		if err := os.WriteFile(path, []byte("version=1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(cacheFile, filepath.Join(configDir, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cacheFile, filepath.Join(configDir, "symlink")); err != nil {
		t.Fatal(err)
	}

	if err := GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{cfg.WorldDir, cfg.ModsDir, cfg.ServerConfigFile,
		filepath.Dir(configDir), configDir, configFile, filepath.Join(cfg.RootDir, "extra", "new")} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		owner := info.Sys().(*syscall.Stat_t)
		if owner.Uid != minecraftUID || owner.Gid != minecraftGID || info.Mode().Perm()&0o200 == 0 {
			t.Errorf("%s is not writable by the Minecraft user: owner %d:%d, mode %o", path, owner.Uid, owner.Gid, info.Mode().Perm())
		}
	}
	for _, path := range []string{cfg.RootDir, cacheFile, filepath.Join(configDir, "symlink")} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Sys().(*syscall.Stat_t).Uid != 0 {
			t.Errorf("changed ownership of %s outside the writable mount contents", path)
		}
	}
}
