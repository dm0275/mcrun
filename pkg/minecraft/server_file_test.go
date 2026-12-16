package minecraft

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestServerFilePermissions(t *testing.T) {
	cfg := provisionTestWorld(t)
	paths := []string{cfg.dockerComposeFile, filepath.Join(cfg.RootDir, metadataFileName)}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o644 {
			t.Fatalf("new file %s: %v, %v", path, info, err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Port = "25566"
	if err := GenerateComposeFile(cfg); err != nil {
		t.Fatal(err)
	}
	if err := SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("updated file %s: %v, %v", path, info, err)
		}
		assertNoStaging(t, filepath.Dir(path), ".mcrun-config-")
	}
}

func TestServerFileRejectsInvalidDestinations(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "original")
	if err := os.WriteFile(original, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"linked": "original", "dangling": "missing"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"", ".", "..", "../other", original, "nested/file", `nested\file`, "nested", "pipe", "linked", "dangling"} {
		if err := writeServerFile(dir, name, []byte("changed")); err == nil {
			t.Errorf("accepted write to %q", name)
		}
		if _, err := readServerFile(dir, name); err == nil {
			t.Errorf("accepted read from %q", name)
		}
	}
	for _, name := range []string{"linked", "dangling"} {
		if _, err := os.Readlink(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if readTestFile(t, original) != "keep" {
		t.Fatal("link target changed")
	}
	assertAbsent(t, filepath.Join(dir, "missing"), filepath.Join(dir, "nested", "file"))
	assertNoStaging(t, dir, ".mcrun-config-")
}

// Use the real filesystem for staging and cleanup, even when running as root.
type failingServerDir struct {
	*fileTree
	fail string
}

func (d failingServerDir) Lstat(name string) (os.FileInfo, error) {
	if d.fail == "lookup" {
		return nil, os.ErrPermission
	}
	return d.fileTree.Lstat(name)
}

func (d failingServerDir) OpenFile(name string, flags int, mode os.FileMode) (*os.File, error) {
	if d.fail == "collision" {
		if err := d.fileTree.Link(metadataFileName, name); err != nil {
			return nil, err
		}
	}
	if d.fail == "write" {
		flags &^= os.O_WRONLY // Create a read-only descriptor so Write fails.
	}
	return d.fileTree.OpenFile(name, flags, mode)
}

func TestServerFileTempCollision(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, metadataFileName)
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	tree, err := openFileTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	err = replaceServerFile(failingServerDir{tree, "collision"}, metadataFileName, []byte("changed"))
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected exclusive creation to fail, got %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || readTestFile(t, path) != "keep" {
		t.Fatalf("collision changed or removed an existing file: %v, %v", entries, err)
	}
}

func (d failingServerDir) Rename(from, to string) error {
	if d.fail == "rename" {
		return os.ErrPermission
	}
	return d.fileTree.Rename(from, to)
}

func TestServerFileFailurePreservesOriginal(t *testing.T) {
	for _, step := range []string{"lookup", "write", "rename"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, metadataFileName)
			if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			tree, err := openFileTree(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Close()
			err = replaceServerFile(failingServerDir{tree, step}, metadataFileName, []byte("changed"))
			if err == nil || (step != "write" && !errors.Is(err, os.ErrPermission)) {
				t.Fatalf("unexpected %s result: %v", step, err)
			}
			if readTestFile(t, path) != "keep" {
				t.Fatal("original file changed")
			}
			assertNoStaging(t, dir, ".mcrun-config-")
		})
	}
}
