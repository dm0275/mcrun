package minecraft

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// ServerImage is the approved repository for Minecraft server containers.
const ServerImage = "dm0275/minecraft-server"

var (
	ErrOutsideDataDir      = errors.New("server paths must stay under MCRUN_DIR")
	ErrUnsafeCompose       = errors.New("saved Compose file violates the server creation policy")
	serverComponentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	imageTagPattern        = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// LockProvisioning serializes changes to world configuration and port assignments
// for the API and CLI processes using the same data directory.
func LockProvisioning() (func(), error) {
	home, err := McRunHomeDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(home, ".provision.lock"), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, err
	}
	return func() { lock.Close() }, nil
}

func ValidateWorldName(name string) error {
	if !serverComponentPattern.MatchString(name) || strings.EqualFold(name, "cache") {
		return fmt.Errorf("world name must start with a letter or number, use only letters, numbers, dots, underscores or hyphens, and differ from cache")
	}
	return nil
}

// WorldNameInUse checks both entries relative to the open data directory.
// A dangling link also reserves a name. Hold the provisioning lock through
// creation to keep the result valid for other API and CLI operations.
func WorldNameInUse(name string) (bool, error) {
	if err := ValidateWorldName(name); err != nil {
		return false, err
	}
	dir, err := McRunHomeDir()
	if err != nil {
		return false, err
	}
	root, err := openFileTree(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	for _, entry := range []string{name, composeFileName(name)} {
		if _, err := root.Lstat(entry); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// ValidateProvisioning checks the user-configurable image and paths.
func (cfg *MinecraftConfig) ValidateProvisioning() error {
	if err := ValidateWorldName(cfg.WorldName); err != nil {
		return err
	}
	if err := validateImage(cfg.Image, cfg.Version); err != nil {
		return err
	}
	for _, dir := range cfg.MountDirs {
		if dir == "." || !fs.ValidPath(dir) || strings.ContainsAny(dir, "\\:\x00\r\n") {
			return fmt.Errorf("mount directory %q must be a relative directory inside the server's data directory", dir)
		}
	}
	return nil
}

func validateImage(repository, tag string) error {
	if repository != ServerImage && repository != "docker.io/"+ServerImage {
		return fmt.Errorf("server images must use the %s repository", ServerImage)
	}
	if !imageTagPattern.MatchString(tag) {
		return fmt.Errorf("version must be a valid Docker image tag")
	}
	return nil
}

func (cfg *MinecraftConfig) validateDataPaths() error {
	targets := []string{
		cfg.RootDir,
		cfg.WorldDir,
		cfg.ModsDir,
		filepath.Join(cfg.RootDir, metadataFileName),
		composePath(cfg.McRunDir, cfg.WorldName),
	}
	if cfg.LocalServerConfig {
		targets = append(targets, cfg.ServerConfigFile)
	}
	for _, dir := range cfg.MountDirs {
		targets = append(targets, filepath.Join(cfg.RootDir, filepath.FromSlash(dir)))
	}
	return validateDataPaths(cfg.McRunDir, targets...)
}

func composePath(dataDir, worldName string) string {
	return filepath.Join(dataDir, composeFileName(worldName))
}

func composeFileName(worldName string) string {
	return "docker-compose-" + worldName + ".yaml"
}

// Preserve shared bind sources inside MCRUN_DIR, including absolute symlinks.
// Use the resolved relative path for creation under the opened data directory.
func mkdirDataPath(dataDir, target string) error {
	root, err := resolveDataPath(dataDir)
	if err != nil {
		return err
	}
	relative, err := resolvedChild(root, target)
	if err != nil {
		return err
	}
	tree, err := openFileTree(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	return tree.MkdirAll(relative, 0o755)
}

func resolvedChild(root, target string) (string, error) {
	resolved, err := resolveDataPath(target)
	if err != nil {
		return "", err
	}
	return localChild(root, resolved)
}

func localChild(root, target string) (string, error) {
	relative, err := filepath.Rel(root, target)
	if err != nil || relative == "." || !filepath.IsLocal(relative) {
		return "", fmt.Errorf("%w: %q", ErrOutsideDataDir, target)
	}
	return relative, nil
}

// validateDataPaths checks both local paths and the destinations of existing symlinks.
func validateDataPaths(dataDir string, targets ...string) error {
	root, err := resolveDataPath(dataDir)
	if err != nil {
		return err
	}
	for _, target := range targets {
		if _, err := localChild(dataDir, target); err != nil {
			return err
		}
		if _, err := resolvedChild(root, target); err != nil {
			return err
		}
	}
	return nil
}

// resolveDataPath resolves existing components even when provisioning has yet
// to create the requested file or directory.
func resolveDataPath(target string) (string, error) {
	resolved, err := filepath.EvalSymlinks(target)
	if !errors.Is(err, os.ErrNotExist) {
		return resolved, err
	}
	if _, statErr := os.Lstat(target); !errors.Is(statErr, os.ErrNotExist) {
		if statErr == nil {
			return "", fmt.Errorf("%w: cannot resolve symlink %q", ErrOutsideDataDir, target)
		}
		return "", statErr
	}
	parent := filepath.Dir(target)
	if parent == target {
		return "", err
	}
	resolved, err = resolveDataPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(target)), nil
}
