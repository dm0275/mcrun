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
	return AddServerMountWithBudget(world, dir, archive, size, nil)
}

func AddServerMountWithBudget(world, dir string, archive io.ReaderAt, size int64, budget *int64) (*ServerMetadata, error) {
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
	resolvedRoot, err := resolveDataPath(root)
	if err != nil {
		return nil, err
	}
	relative, err := resolvedChild(resolvedRoot, target)
	if err != nil {
		return nil, err
	}
	if relative != filepath.FromSlash(dir) {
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
	previous, err := readServerFile(home, composeFileName(world))
	if err != nil {
		return nil, err
	}
	updated, err := composeWithMount(previous, world, dir, target)
	if err != nil {
		return nil, err
	}

	// Prepare the entire missing subtree privately. On failure we only ever
	// remove our staging directory, never a live path supplied by the caller.
	var publish func() error
	if info == nil {
		staging, err := os.MkdirTemp(root, ".mount-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(staging)
		tree, err := openFileTree(resolvedRoot)
		if err != nil {
			return nil, err
		}
		defer tree.Close()
		publish, err = stageMount(tree, filepath.Base(staging), relative, archive, size)
		if err != nil {
			return nil, err
		}
	}
	if budget != nil {
		if _, err := RemainingStorage(root, *budget); err != nil {
			return nil, err
		}
	}
	meta.MountDirs = append(meta.MountDirs, dir)
	if err := commitMount(home, world, previous, updated, meta, publish); err != nil {
		return nil, err
	}
	return meta, nil
}

// Publish the first missing component with one rename. Existing parents
// and their contents never become part of the staged directory.
func stageMount(tree *fileTree, staging, dir string, archive io.ReaderAt, size int64) (func() error, error) {
	root := tree.Name()
	first := dir
	for parent := filepath.Dir(first); parent != "."; parent = filepath.Dir(parent) {
		if _, err := tree.Lstat(parent); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		first = parent
	}
	relative, err := filepath.Rel(first, dir)
	if err != nil {
		return nil, err
	}
	source := filepath.Join(staging, "new")
	leaf := filepath.Join(source, relative)
	if err := tree.MkdirAll(leaf, 0o755); err != nil {
		return nil, err
	}
	if archive != nil {
		if err := extractMountArchive(filepath.Join(root, leaf), archive, size); err != nil {
			return nil, err
		}
	}
	return func() error {
		target := filepath.Join(root, first)
		current, err := resolvedChild(root, target)
		if err != nil {
			return err
		}
		if current != first {
			return ErrInvalidMountPath
		}
		if _, err := tree.Lstat(first); err == nil {
			return fmt.Errorf("%w: %q already exists", ErrMountConflict, first)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return tree.Rename(source, first)
	}, nil
}

// The caller holds the provisioning lock across both writes and publication.
func commitMount(home, world string, previous, updated []byte, meta *ServerMetadata, publish func() error) error {
	root := filepath.Join(home, world)
	compose := composeFileName(world)
	original, err := readServerFile(root, metadataFileName)
	if err != nil {
		return err
	}
	if err := writeServerFile(home, compose, updated); err != nil {
		return err
	}
	if err := saveMetadata(root, meta); err != nil {
		return errors.Join(err, writeServerFile(home, compose, previous))
	}
	if publish != nil {
		if err := publish(); err != nil {
			return errors.Join(err, writeServerFile(root, metadataFileName, original), writeServerFile(home, compose, previous))
		}
	}
	return nil
}

func extractMountArchive(root string, src io.ReaderAt, size int64) error {
	archive, err := zip.NewReader(src, size)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMountArchive, err)
	}
	if len(archive.File) > maxPrismEntries {
		return fmt.Errorf("%w: ZIP contains too many entries", ErrInvalidMountArchive)
	}
	tree, err := openFileTree(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	var expanded uint64
	seen := make(map[string]bool)
	for _, entry := range archive.File {
		name, err := zipMemberName(entry)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidMountArchive, err)
		}
		if entry.UncompressedSize64 > maxPrismExpanded-expanded {
			return fmt.Errorf("%w: ZIP exceeds the 2 GiB expanded size limit", ErrInvalidMountArchive)
		}
		expanded += entry.UncompressedSize64
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("%w: duplicate entry %q", ErrInvalidMountArchive, name)
		}
		seen[strings.ToLower(name)] = true
		if entry.FileInfo().IsDir() {
			err = tree.MkdirAll(filepath.FromSlash(name), 0o755)
		} else {
			err = extractZipFile(tree, name, entry)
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
