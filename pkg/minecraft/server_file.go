package minecraft

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

type serverFileDir interface {
	Lstat(string) (os.FileInfo, error)
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Rename(string, string) error
	Remove(string) error
}

// The caller supplies the trusted data or world directory. Inspect only a
// single entry and reject links before reading or replacing the configuration.
func serverFileInfo(dir serverFileDir, name string) (os.FileInfo, error) {
	if !serverComponentPattern.MatchString(name) {
		return nil, fmt.Errorf("invalid server filename %q", name)
	}
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular server file at %q", name)
	}
	return info, nil
}

func readServerFile(parent, name string) ([]byte, error) {
	dir, err := openFileTree(parent)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return readServerFileAt(dir, name)
}

func readServerFileAt(dir serverFileDir, name string) ([]byte, error) {
	info, err := serverFileInfo(dir, name)
	if err != nil {
		return nil, err
	}
	// Avoid blocking if a FIFO appears between the lookup and open.
	file, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("server file %q changed during open", name)
	}
	return io.ReadAll(file)
}

func writeServerFile(parent, name string, data []byte) error {
	dir, err := openFileTree(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	return replaceServerFile(dir, name, data)
}

func replaceServerFile(dir serverFileDir, name string, data []byte) (err error) {
	// Both metadata and Compose can contain RCON credentials.
	mode := os.FileMode(0o600)
	info, err := serverFileInfo(dir, name)
	if err == nil {
		mode &= info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	// Stage privately beside the destination. Only clean up an entry we created.
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	temp := fmt.Sprintf(".mcrun-config-%x", nonce)
	file, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, dir.Remove(temp))
		}
	}()

	if _, err = file.Write(data); err == nil {
		err = file.Chmod(mode)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return dir.Rename(temp, name)
}
