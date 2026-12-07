package minecraft

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The approved Minecraft server images use these IDs for their runtime user.
const minecraftUID, minecraftGID = 1000, 1000

func giveMinecraftOwnership(worldRoot, source string, recursive bool) error {
	if os.Geteuid() != 0 {
		return nil
	}
	rootPath, err := resolveDataPath(worldRoot)
	if err != nil {
		return err
	}
	sourcePath, err := resolveDataPath(source)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(rootPath, sourcePath)
	if err != nil || relative == "." || !filepath.IsLocal(relative) {
		// A shared bind source can be valid under MCRUN_DIR. Leave its owner alone.
		return nil
	}
	root, err := os.OpenFile(rootPath, syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := setMountOwner(root, relative, recursive); err != nil {
		return fmt.Errorf("prepare writable Minecraft mount %q: %w", source, err)
	}
	return nil
}

// Open each component relative to its parent descriptor so a symlink change
// cannot redirect ownership changes outside the world.
func setMountOwner(parent *os.File, relative string, recursive bool) error {
	name, rest, nested := strings.Cut(relative, "/")
	flags := syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	if nested {
		flags |= syscall.O_DIRECTORY
	}
	fd, err := syscall.Openat(int(parent.Fd()), name, flags, 0)
	if err != nil {
		return &os.PathError{Op: "open mount", Path: filepath.Join(parent.Name(), name), Err: err}
	}
	file := os.NewFile(uintptr(fd), filepath.Join(parent.Name(), name))
	defer file.Close()
	if nested {
		return setMountOwner(file, rest, recursive)
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat := info.Sys().(*syscall.Stat_t)
	// Mod JARs can be hard-linked to a shared cache. Leave shared inodes alone.
	if stat.Uid == 0 && (info.IsDir() || (info.Mode().IsRegular() && stat.Nlink == 1)) {
		if err := file.Chown(minecraftUID, minecraftGID); err != nil {
			return err
		}
	}
	if !recursive || !info.IsDir() {
		return nil
	}
	entries, err := file.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Type().IsRegular() {
			if err := setMountOwner(file, entry.Name(), true); err != nil {
				return err
			}
		}
	}
	return nil
}
