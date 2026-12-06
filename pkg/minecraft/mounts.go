package minecraft

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	ErrInvalidMountPath    = errors.New("invalid mount path")
	ErrInvalidMountArchive = errors.New("invalid folder ZIP")
	ErrMountConflict       = errors.New("folder mount conflict")
)

func ValidateMountPath(dir string) error {
	if dir == "." || !fs.ValidPath(dir) || strings.ContainsAny(dir, "\\:\x00\r\n") {
		return fmt.Errorf("%w: use a relative directory inside the server", ErrInvalidMountPath)
	}
	for _, part := range strings.Split(dir, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Errorf("%w: hidden directories cannot be mounted", ErrInvalidMountPath)
		}
	}
	first, _, _ := strings.Cut(strings.ToLower(dir), "/")
	switch first {
	case "world", "mods", "server.properties", metadataFileName:
		return fmt.Errorf("%w: %s is managed by mcrun", ErrInvalidMountPath, first)
	}
	return nil
}

func checkMountOverlap(dir string, existing []string) error {
	left := strings.ToLower(dir)
	for _, mount := range existing {
		right := strings.ToLower(mount)
		if left == right || strings.HasPrefix(left, right+"/") || strings.HasPrefix(right, left+"/") {
			return fmt.Errorf("%w: %q overlaps %q", ErrMountConflict, dir, mount)
		}
	}
	return nil
}

// AddServerMount adds a directory or the contents of a ZIP to a provisioned
// world. The caller holds the provisioning lock until this operation returns.
func AddServerMount(world, dir string, archive io.ReaderAt, size int64) (*ServerMetadata, error) {
	if err := ValidateMountPath(dir); err != nil {
		return nil, err
	}
	home, err := McRunHomeDir()
	if err != nil {
		return nil, err
	}
	meta, err := loadServerMetadataInDataDir(home, world)
	if err != nil {
		return nil, err
	}
	if err := checkMountOverlap(dir, meta.MountDirs); err != nil {
		return nil, err
	}
	root := filepath.Join(home, world)
	target := filepath.Join(root, filepath.FromSlash(dir))
	if err := validateDataPaths(root, target); err != nil {
		return nil, err
	}
	resolvedRoot, err := resolveDataPath(root)
	if err != nil {
		return nil, err
	}
	resolvedTarget, err := resolveDataPath(target)
	if err != nil {
		return nil, err
	}
	if resolvedTarget != filepath.Join(resolvedRoot, filepath.FromSlash(dir)) {
		return nil, fmt.Errorf("%w: mount sources must be ordinary directories", ErrInvalidMountPath)
	}
	info, err := os.Lstat(target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if info != nil && (archive != nil || !info.IsDir()) {
		return nil, fmt.Errorf("%w: %q already exists", ErrMountConflict, dir)
	}

	compose := composePath(home, world)
	if err := validateDataPaths(home, compose); err != nil {
		return nil, err
	}
	previous, err := os.ReadFile(compose)
	if err != nil {
		return nil, err
	}
	updated, err := composeWithMount(previous, world, dir, target)
	if err != nil {
		return nil, err
	}

	var remove func() error
	if info == nil {
		if archive != nil {
			staging, err := os.MkdirTemp(root, ".mount-")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(staging)
			if err := extractMountArchive(staging, archive, size); err != nil {
				return nil, err
			}
			if err := os.Chmod(staging, 0o755); err != nil {
				return nil, err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return nil, err
			}
			if err := os.Rename(staging, target); err != nil {
				return nil, err
			}
			remove = func() error { return os.RemoveAll(target) }
		} else {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return nil, err
			}
			remove = func() error { return os.Remove(target) }
		}
	}
	if err := writeServerFile(compose, updated); err != nil {
		if remove != nil {
			err = errors.Join(err, remove())
		}
		return nil, err
	}
	meta.MountDirs = append(meta.MountDirs, dir)
	if err := saveMetadata(filepath.Join(root, metadataFileName), meta); err != nil {
		if rollback := writeServerFile(compose, previous); rollback != nil {
			return nil, errors.Join(err, rollback)
		}
		if remove != nil {
			err = errors.Join(err, remove())
		}
		return nil, err
	}
	return meta, nil
}

func extractMountArchive(root string, src io.ReaderAt, size int64) error {
	archive, err := zip.NewReader(src, size)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMountArchive, err)
	}
	if len(archive.File) > maxPrismEntries {
		return fmt.Errorf("%w: ZIP contains too many entries", ErrInvalidMountArchive)
	}
	var expanded uint64
	seen := make(map[string]bool)
	for _, entry := range archive.File {
		name := strings.TrimSuffix(entry.Name, "/")
		isDir := entry.FileInfo().IsDir()
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00\r\n") ||
			(!entry.Mode().IsRegular() && !isDir) {
			return fmt.Errorf("%w: unsupported entry %q", ErrInvalidMountArchive, name)
		}
		if entry.UncompressedSize64 > maxPrismExpanded-expanded {
			return fmt.Errorf("%w: ZIP exceeds the 2 GiB expanded size limit", ErrInvalidMountArchive)
		}
		expanded += entry.UncompressedSize64
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("%w: duplicate entry %q", ErrInvalidMountArchive, name)
		}
		seen[strings.ToLower(name)] = true
		if isDir {
			err = os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0o755)
		} else {
			err = extractZipFile(root, name, entry)
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidMountArchive, err)
		}
	}
	return nil
}

func composeWithMount(data []byte, world, dir, target string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	service := composeService(&doc, world)
	if service == nil || service.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("saved Compose file has no service for %q", world)
	}
	volumes := yamlValue(service, "volumes")
	if volumes == nil {
		volumes = &yaml.Node{Kind: yaml.SequenceNode}
		service.Content = append(service.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "volumes"}, volumes)
	}
	if volumes.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("saved Compose volumes must be a list")
	}
	const gameRoot = "/opt/minecraft/"
	for _, volume := range volumes.Content {
		var mount string
		if volume.Kind == yaml.ScalarNode {
			_, rest, _ := strings.Cut(volume.Value, ":")
			mount, _, _ = strings.Cut(rest, ":")
		} else if dest := yamlValue(volume, "target"); dest != nil {
			mount = dest.Value
		}
		if relative, ok := strings.CutPrefix(mount, gameRoot); ok {
			if err := checkMountOverlap(dir, []string{strings.TrimSuffix(relative, "/")}); err != nil {
				return nil, err
			}
		}
	}
	var mount yaml.Node
	if err := mount.Encode(map[string]string{
		"type": "bind", "source": escapeComposeValue(target), "target": escapeComposeValue(gameRoot + dir),
	}); err != nil {
		return nil, err
	}
	volumes.Content = append(volumes.Content, &mount)
	return yaml.Marshal(&doc)
}

func composeService(doc *yaml.Node, world string) *yaml.Node {
	if len(doc.Content) != 1 {
		return nil
	}
	return yamlValue(yamlValue(doc.Content[0], "services"), world)
}

func yamlValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}
