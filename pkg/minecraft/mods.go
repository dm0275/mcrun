package minecraft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dm0275/mcrun/pkg/mods"
	"github.com/dm0275/mcrun/pkg/mods/curseforge"
)

const disabledModsDir = ".disabled-mods"

type modMove struct {
	from, to string
	file     os.FileInfo
}

func modPath(cfg *MinecraftConfig, s mods.Spec) string {
	if s.Disabled {
		return filepath.Join(cfg.RootDir, disabledModsDir, s.FileName)
	}
	return filepath.Join(cfg.ModsDir, s.FileName)
}

func digestFile(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ApplyMods stages new artifacts and keeps old ones recoverable until save
// succeeds. The caller holds the provisioning lock. Never replace the mounted
// directory itself, including when all managed mods have been removed.
func ApplyMods(ctx context.Context, cfg *MinecraftConfig, providers map[string]mods.Provider, limit int64, save func() error) (err error) {
	if len(cfg.Mods) == 0 && len(cfg.ExistingMods) == 0 {
		return save()
	}
	if err := validateDataPaths(cfg.RootDir, cfg.ModsDir); err != nil {
		return err
	}
	disabled := filepath.Join(cfg.RootDir, disabledModsDir)
	for _, dir := range []string{cfg.RootDir, cfg.ModsDir, disabled} {
		if dir == disabled {
			if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return err
			}
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("invalid mod directory %s", filepath.Base(dir))
		}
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

	previous := map[string]mods.Spec{}
	reserved := map[string]bool{}
	for _, name := range cfg.ImportedMods {
		reserved[strings.ToLower(name)] = true
	}
	for _, old := range cfg.ExistingMods {
		name := strings.ToLower(old.FileName)
		if _, duplicate := previous[old.Key()]; duplicate || old.Key() == "" || !mods.ValidJarName(name) || reserved[name] {
			return fmt.Errorf("invalid managed JAR %q", old.FileName)
		}
		reserved[name] = true
		previous[old.Key()] = old
	}

	target := mods.Target{Loader: cfg.ServerType, GameVersion: strings.TrimPrefix(cfg.Version, cfg.ServerType+"-")}
	keptPaths := map[string]string{}
	projects := map[string]bool{}
	hashes := map[string]string{}
	names := map[string]bool{}
	var installs []modMove
	for i, s := range cfg.Mods {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.Validate(); err != nil {
			return err
		}
		if s.Modrinth != nil && s.Source == mods.SourceModrinth {
			id := s.Modrinth.ProjectID
			if projects[id] {
				return errors.New("choose only one version of each Modrinth project")
			}
			projects[id] = true
		}
		if old, ok := previous[s.Key()]; ok && s.OpenUpload == nil {
			// Never trust incoming filenames, digests or URLs for existing entries.
			old.Disabled = s.Disabled
			s = old
			keptPaths[s.Key()] = modPath(cfg, s)
		} else {
			if s.SourceKey() == mods.SourceCurseForge {
				return curseforge.ErrDeferred
			}
			provider := providers[s.SourceKey()]
			if provider == nil {
				return mods.ErrUnknownModSource
			}
			if len(installs) >= 100 {
				return errors.New("add up to 100 mods at a time")
			}
			if err := target.Validate(); err != nil {
				return err
			}
			artifact, err := provider.Open(ctx, target, s)
			if err != nil {
				return err
			}
			tmp := filepath.Join(work, fmt.Sprintf("new-%d", i))
			s, err = mods.Stage(artifact, tmp, target.Loader, limit)
			if err != nil {
				return err
			}
			info, err := os.Lstat(tmp)
			if err != nil {
				return err
			}
			installs = append(installs, modMove{tmp, modPath(cfg, s), info})
		}
		key := strings.ToLower(s.FileName)
		if names[key] {
			return fmt.Errorf("duplicate mod filename %q", s.FileName)
		}
		names[key] = true
		if s.SHA256 != "" {
			if name := hashes[s.SHA256]; name != "" {
				return fmt.Errorf("%s duplicates %s", s.FileName, name)
			}
			hashes[s.SHA256] = s.FileName
		}
		cfg.Mods[i] = s
	}

	var changes []modMove
	owned := map[string]bool{}
	for i, old := range cfg.ExistingMods {
		path := modPath(cfg, old)
		owned[path] = true
		dest, keep := keptPaths[old.Key()]
		if dest == path {
			continue
		}
		if !keep {
			dest = filepath.Join(work, fmt.Sprintf("old-%d", i))
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) && !keep {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing or invalid managed mod %q", old.FileName)
		}
		if old.SHA256 != "" {
			digest, err := digestFile(path)
			if err != nil || digest != old.SHA256 {
				return fmt.Errorf("%s has changed on disk. Check the file before modifying it", old.FileName)
			}
		}
		changes = append(changes, modMove{path, dest, info})
	}
	for _, name := range cfg.ImportedMods {
		if names[strings.ToLower(name)] {
			return fmt.Errorf("%s conflicts with a bundled Prism mod", name)
		}
	}
	for _, dir := range []string{cfg.ModsDir, disabled} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			if owned[path] {
				continue
			}
			if names[strings.ToLower(entry.Name())] {
				return fmt.Errorf("%s conflicts with an existing file", entry.Name())
			}
			if len(installs) > 0 && entry.Type().IsRegular() && mods.ValidJarName(entry.Name()) {
				digest, err := digestFile(path)
				if err != nil {
					return err
				}
				if name := hashes[digest]; name != "" {
					return fmt.Errorf("%s duplicates %s", name, entry.Name())
				}
			}
		}
	}
	changes = append(changes, installs...)
	tree, err := openFileTree(cfg.RootDir)
	if err != nil {
		return err
	}
	defer tree.Close()
	// Keep all link, identity and rollback operations relative to this world.
	for i := range changes {
		m := &changes[i]
		m.from, err = localChild(cfg.RootDir, m.from)
		if err != nil {
			return err
		}
		m.to, err = localChild(cfg.RootDir, m.to)
		if err != nil {
			return err
		}
	}
	moved := 0
	defer func() {
		if err == nil {
			return
		}
		for i := moved - 1; i >= 0; i-- {
			m := changes[i]
			if e := moveMod(tree, m.to, m.from, m.file); e != nil {
				cleanup = false
				err = errors.Join(err, fmt.Errorf("could not restore mods from %s: %w", work, e))
			}
		}
	}()
	for _, m := range changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := moveMod(tree, m.from, m.to, m.file); err != nil {
			return err
		}
		moved++
	}
	return save()
}

// Both locations are inside the same world. Link first to avoid overwriting
// files added by the running server between validation and installation.
func moveMod(tree *fileTree, from, to string, file os.FileInfo) error {
	if err := checkModFile(tree, from, file); err != nil {
		return err
	}
	if err := tree.Link(from, to); err != nil {
		return err
	}
	if err := checkModFile(tree, to, file); err != nil {
		return err
	}
	if err := removeModFile(tree, from, file); err != nil {
		return errors.Join(err, removeModFile(tree, to, file))
	}
	return nil
}

// A running server may replace a JAR between installation and rollback.
// Leave a replacement alone and retain the work directory for recovery.
func checkModFile(tree *fileTree, name string, file os.FileInfo) error {
	info, err := tree.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(file, info) {
		return fmt.Errorf("managed mod %q changed during update", filepath.Base(name))
	}
	return nil
}

func removeModFile(tree *fileTree, name string, file os.FileInfo) error {
	if err := checkModFile(tree, name, file); err != nil {
		return err
	}
	return tree.Remove(name)
}
