package minecraft

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// SyncPrismManagedMods replaces the CurseForge files while preserving the
// bundled JARs and any files placed manually in the server's mods directory.
func SyncPrismManagedMods(cfg *MinecraftConfig) (err error) {
	if len(cfg.Mods) == 0 && len(cfg.ExistingMods) == 0 {
		return nil
	}

	work, err := os.MkdirTemp(cfg.RootDir, ".managed-mods-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(work)
		}
	}()
	backup := filepath.Join(work, "previous")
	if err := os.Mkdir(backup, 0o700); err != nil {
		return err
	}
	next := filepath.Join(work, "next")
	if err := os.Mkdir(next, 0o700); err != nil {
		return err
	}

	staged := *cfg
	staged.ModsDir = next
	staged.Mods = slices.Clone(cfg.Mods)
	staged.ExistingMods = nil
	if err := SyncMods(&staged); err != nil {
		return err
	}

	owned := make(map[string]bool)
	for _, spec := range cfg.ExistingMods {
		name := spec.FileName
		if name != "" && name == filepath.Base(name) {
			owned[name] = true
		}
	}
	for _, name := range cfg.ImportedMods {
		delete(owned, name)
	}
	current, err := os.ReadDir(cfg.ModsDir)
	if err != nil {
		return err
	}
	preserved := make(map[string]bool)
	for _, entry := range current {
		if !owned[entry.Name()] || entry.IsDir() {
			preserved[strings.ToLower(entry.Name())] = true
		}
	}
	replacement, err := os.ReadDir(next)
	if err != nil {
		return err
	}
	for _, entry := range replacement {
		if preserved[strings.ToLower(entry.Name())] {
			return fmt.Errorf("CurseForge file %q conflicts with an existing mod", entry.Name())
		}
	}

	var removed, added []string
	defer func() {
		if err == nil {
			return
		}
		var rollback error
		for _, name := range added {
			rollback = errors.Join(rollback, os.Remove(filepath.Join(cfg.ModsDir, name)))
		}
		for _, name := range removed {
			rollback = errors.Join(rollback, os.Rename(filepath.Join(backup, name), filepath.Join(cfg.ModsDir, name)))
		}
		if rollback != nil {
			cleanup = false
			err = errors.Join(err, fmt.Errorf("could not restore managed mods from %s: %w", backup, rollback))
		}
	}()
	for _, entry := range current {
		name := entry.Name()
		if !owned[name] || entry.IsDir() {
			continue
		}
		if err := os.Rename(filepath.Join(cfg.ModsDir, name), filepath.Join(backup, name)); err != nil {
			return err
		}
		removed = append(removed, name)
	}
	for _, entry := range replacement {
		name := entry.Name()
		if err := os.Link(filepath.Join(next, name), filepath.Join(cfg.ModsDir, name)); err != nil {
			return err
		}
		added = append(added, name)
	}
	cfg.Mods = staged.Mods
	return nil
}
