//go:build !go1.25

package minecraft

import (
	"os"
	"path/filepath"
)

// Older Go versions require a stable directory tree between validation and
// use. Callers hold the provisioning lock or own a private staging directory.
type fileTree struct{ dir string }

func openFileTree(dir string) (*fileTree, error) {
	return &fileTree{dir}, nil
}

func (t *fileTree) Close() error { return nil }
func (t *fileTree) Name() string { return t.dir }

func (t *fileTree) OpenRoot(name string) (*fileTree, error) {
	path := filepath.Join(t.dir, name)
	if err := validateDataPaths(t.dir, path); err != nil {
		return nil, err
	}
	return openFileTree(path)
}

func (t *fileTree) Lstat(name string) (os.FileInfo, error) {
	path := filepath.Join(t.dir, name)
	if err := validateDataPaths(t.dir, path); err != nil {
		return nil, err
	}
	return os.Lstat(path)
}

func (t *fileTree) Link(from, to string) error {
	source, target := filepath.Join(t.dir, from), filepath.Join(t.dir, to)
	if err := validateDataPaths(t.dir, source, target); err != nil {
		return err
	}
	return os.Link(source, target)
}

func (t *fileTree) Remove(name string) error {
	path := filepath.Join(t.dir, name)
	if err := validateDataPaths(t.dir, path); err != nil {
		return err
	}
	return os.Remove(path)
}

func (t *fileTree) Rename(from, to string) error {
	source, target := filepath.Join(t.dir, from), filepath.Join(t.dir, to)
	if err := validateDataPaths(t.dir, source, target); err != nil {
		return err
	}
	return os.Rename(source, target)
}

func (t *fileTree) MkdirAll(name string, mode os.FileMode) error {
	if name == "." {
		return nil
	}
	target := filepath.Join(t.dir, name)
	if err := validateDataPaths(t.dir, target); err != nil {
		return err
	}
	return os.MkdirAll(target, mode)
}

func (t *fileTree) OpenFile(name string, flags int, mode os.FileMode) (*os.File, error) {
	target := filepath.Join(t.dir, name)
	if err := validateDataPaths(t.dir, target); err != nil {
		return nil, err
	}
	return os.OpenFile(target, flags, mode)
}
