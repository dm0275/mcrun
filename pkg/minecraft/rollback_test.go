package minecraft

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/mods"
)

func provisionTestWorld(t *testing.T) *MinecraftConfig {
	t.Helper()
	t.Setenv("MCRUN_DIR", t.TempDir())
	cfg := NewMinecraftForgeConfig()
	cfg.WorldName = "test-world"
	if err := SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	if err := SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertAbsent(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s to be absent, got %v", name, err)
		}
	}
}

func TestMountPublicationConflictRestoresConfiguration(t *testing.T) {
	cfg := provisionTestWorld(t)
	meta, err := LoadWorldMetadata(cfg.WorldName)
	if err != nil {
		t.Fatal(err)
	}
	metadata := filepath.Join(cfg.RootDir, metadataFileName)
	original := readTestFile(t, metadata)
	previous := readTestFile(t, cfg.dockerComposeFile)
	root, err := filepath.EvalSymlinks(cfg.RootDir)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := openFileTree(root)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	staging, err := os.MkdirTemp(cfg.RootDir, ".mount-")
	if err != nil {
		t.Fatal(err)
	}
	data := testArchive(t, "", 0)
	publish, err := stageMount(tree, filepath.Base(staging), "packs/nested", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(cfg.RootDir, "packs")
	assertAbsent(t, parent)
	// A different directory appears after extraction, before publication.
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(parent, "existing")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta.MountDirs = []string{"packs/nested"}
	err = commitMount(cfg.dockerComposeFile, []byte(previous), []byte("updated"), metadata, meta, publish)
	if !errors.Is(err, ErrMountConflict) {
		t.Fatalf("publication error = %v", err)
	}
	if readTestFile(t, cfg.dockerComposeFile) != previous || readTestFile(t, metadata) != original {
		t.Fatal("configuration was not restored")
	}
	if readTestFile(t, keep) != "keep" {
		t.Fatal("conflicting directory changed")
	}
	assertAbsent(t, filepath.Join(parent, "nested"))
}

func TestMountRejectsLinkedParentAndPreservesSiblings(t *testing.T) {
	cfg := provisionTestWorld(t)
	existing := filepath.Join(cfg.RootDir, "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, dest := range map[string]string{"alias": existing, "external": t.TempDir()} {
		if err := os.Symlink(dest, filepath.Join(cfg.RootDir, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := AddServerMount(cfg.WorldName, name+"/child", nil, 0); err == nil {
			t.Fatalf("accepted %s", name)
		}
		assertAbsent(t, filepath.Join(dest, "child"))
	}
	if _, err := AddServerMount(cfg.WorldName, "existing/child", nil, 0); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(existing, "child")); err != nil || !info.IsDir() {
		t.Fatalf("missing child: %v", err)
	}
	assertNoStaging(t, cfg.RootDir, ".mount-")
}

func TestModMovesStayInWorld(t *testing.T) {
	cfg := provisionTestWorld(t)
	cfg.ModsDir = t.TempDir()
	jar := filepath.Join(cfg.ModsDir, "keep.jar")
	if err := os.WriteFile(jar, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.ExistingMods = []mods.Spec{{Source: mods.SourceLocal, FileName: "keep.jar"}}
	err := ApplyMods(context.Background(), cfg, nil, 0, func() error {
		t.Fatal("unexpected save")
		return nil
	})
	if !errors.Is(err, ErrOutsideDataDir) || readTestFile(t, jar) != "keep" {
		t.Fatalf("expected rejection without changing external JAR, got %v", err)
	}
	assertNoStaging(t, cfg.RootDir, ".managed-mods-")
}

func TestModRollbackPreservesReplacements(t *testing.T) {
	for _, replace := range []bool{false, true} {
		name := "restore original"
		if replace {
			name = "preserve replacement"
		}
		t.Run(name, func(t *testing.T) {
			cfg := provisionTestWorld(t)
			spec := mods.Spec{Source: mods.SourceLocal, FileName: "example.jar", Disabled: true}
			cfg.ExistingMods = []mods.Spec{spec}
			spec.Disabled = false
			cfg.Mods = []mods.Spec{spec}
			disabled := filepath.Join(cfg.RootDir, disabledModsDir)
			if err := os.Mkdir(disabled, 0o700); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(disabled, spec.FileName)
			active := filepath.Join(cfg.ModsDir, spec.FileName)
			if err := os.WriteFile(old, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			failed := errors.New("metadata save failed")
			err := ApplyMods(context.Background(), cfg, nil, 0, func() error {
				if readTestFile(t, active) != "original" {
					t.Fatal("mod was not enabled")
				}
				if replace {
					if err := os.Rename(active, active+".bak"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(active, []byte("replacement"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return failed
			})
			if !errors.Is(err, failed) {
				t.Fatalf("save error = %v", err)
			}
			if replace {
				if !strings.Contains(err.Error(), "could not restore mods") || readTestFile(t, active) != "replacement" || readTestFile(t, active+".bak") != "original" {
					t.Fatalf("unexpected rollback after replacement: %v", err)
				}
				assertAbsent(t, old)
			} else {
				if readTestFile(t, old) != "original" {
					t.Fatal("lost disabled mod")
				}
				assertAbsent(t, active)
				assertNoStaging(t, cfg.RootDir, ".managed-mods-")
			}
		})
	}
}
