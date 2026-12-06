package minecraft

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const disabledPrismModsDir = ".prism-disabled-mods"

var ErrInvalidPrismModSelection = errors.New("invalid Prism mod selection")

func loadDisabledPrismMods(root string, imported []string) ([]string, error) {
	if len(imported) == 0 {
		return nil, nil
	}
	dir := filepath.Join(root, disabledPrismModsDir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("disabled Prism mods path must be a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(imported))
	for _, name := range imported {
		names[name] = true
	}
	var disabled []string
	for _, entry := range entries {
		if !names[entry.Name()] || !entry.Type().IsRegular() {
			continue
		}
		_, err := os.Lstat(filepath.Join(root, "mods", entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			disabled = append(disabled, entry.Name())
		} else if err != nil {
			return nil, err
		}
	}
	return disabled, nil
}

// SetDisabledPrismMods moves bundled JARs in or out of the active mod directory.
// The returned function restores the old selection if a later edit step fails.
func SetDisabledPrismMods(cfg *MinecraftConfig, requested, current []string) (func() error, error) {
	disabled := make(map[string]bool, len(requested))
	imported := make(map[string]bool, len(cfg.ImportedMods))
	for _, name := range cfg.ImportedMods {
		imported[name] = true
	}
	for _, name := range requested {
		if !imported[name] || disabled[name] {
			return nil, fmt.Errorf("%w: unknown or duplicate bundled mod %q", ErrInvalidPrismModSelection, name)
		}
		disabled[name] = true
	}
	previous := make(map[string]bool, len(current))
	for _, name := range current {
		previous[name] = true
	}
	dir := filepath.Join(cfg.RootDir, disabledPrismModsDir)
	type modMove struct{ from, to string }
	var changes []modMove
	for _, name := range cfg.ImportedMods {
		if disabled[name] == previous[name] {
			continue
		}
		if filepath.Base(name) != name || strings.ContainsAny(name, "\\:") || !strings.EqualFold(filepath.Ext(name), ".jar") {
			return nil, fmt.Errorf("%w: invalid JAR name %q", ErrInvalidPrismModSelection, name)
		}
		from, to := filepath.Join(cfg.ModsDir, name), filepath.Join(dir, name)
		if !disabled[name] {
			from, to = to, from
		}
		if err := validateDataPaths(cfg.McRunDir, from, to); err != nil {
			return nil, err
		}
		info, err := os.Lstat(from)
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("bundled mod %q is missing", name)
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("bundled mod %q must be a regular file", name)
		}
		if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				return nil, fmt.Errorf("a file named %q already exists in the destination folder", name)
			}
			return nil, err
		}
		changes = append(changes, modMove{from, to})
	}
	if len(changes) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	moved := 0
	restore := func() error {
		var err error
		for i := moved - 1; i >= 0; i-- {
			change := changes[i]
			err = errors.Join(err, os.Rename(change.to, change.from))
		}
		return err
	}
	for _, change := range changes {
		if err := os.Rename(change.from, change.to); err != nil {
			return nil, errors.Join(err, restore())
		}
		moved++
	}
	return restore, nil
}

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
	current, err := os.ReadDir(cfg.ModsDir)
	if err != nil {
		return err
	}
	preserved := make(map[string]bool)
	for _, name := range cfg.ImportedMods {
		delete(owned, name)
		preserved[strings.ToLower(name)] = true
	}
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
