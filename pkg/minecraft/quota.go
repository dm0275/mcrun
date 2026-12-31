package minecraft

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/dm0275/mcrun/pkg/auth"
)

var ErrStorageQuota = errors.New("world storage quota exceeded")

// OwnedServers includes hidden worlds and never relies on the filtered dashboard inventory.
func OwnedServers(owner auth.Principal) ([]ServerInfo, error) {
	worlds, err := readInventory(false, true)
	if err != nil {
		return nil, err
	}
	owned := make([]ServerInfo, 0)
	for _, world := range worlds {
		if world.Metadata != nil && world.Metadata.Owner != nil && world.Metadata.Owner.Matches(owner) {
			owned = append(owned, world)
		}
	}
	return owned, nil
}

// RemainingStorage measures regular files including staged uploads. Do not
// follow symlinks or try to read game files, FIFOs or device contents.
func RemainingStorage(root string, bytes int64) (int64, error) {
	err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > bytes {
			return ErrStorageQuota
		}
		bytes -= info.Size()
		return nil
	})
	if err != nil && !errors.Is(err, ErrStorageQuota) {
		return 0, errors.New("could not verify disk usage")
	}
	return bytes, err
}
