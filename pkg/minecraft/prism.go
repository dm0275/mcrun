package minecraft

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

const (
	PrismMinecraftVersion = "1.20.1"
	PrismImageTag         = "forge-" + PrismMinecraftVersion
	maxPrismEntries       = 20000
	maxPrismExpanded      = 2 << 30
	maxPrismManifest      = 1 << 20
)

var defaultPrismMountDirs = []string{"config", "defaultconfigs", "kubejs"}

// Client and runtime folders are omitted from the automatic mount picker.
var skippedPrismFolders = []string{
	"assets", "backups", "crash-reports", "downloads", "libraries", "logs",
	"resourcepacks", "saves", "screenshots", "server-resource-packs", "shaderpacks", "versions",
}

// PrismArchive describes the server files available in a native Prism export.
type PrismArchive struct {
	MinecraftVersion string   `json:"minecraftVersion"`
	ForgeVersion     string   `json:"forgeVersion"`
	Mods             []string `json:"mods"`
	Worlds           []string `json:"worlds"`
	MountDirs        []string `json:"mountDirs"`
	DefaultMountDirs []string `json:"defaultMountDirs"`

	files       map[string]*zip.File
	directories []string
}

// Both importers use slash-separated names and accept only regular files
// and directories. Check the mode even for names ending in a slash.
func zipMemberName(entry *zip.File) (string, error) {
	name := strings.TrimSuffix(entry.Name, "/")
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00\r\n") {
		return "", fmt.Errorf("invalid ZIP path %q", entry.Name)
	}
	if kind := entry.Mode().Type(); kind != 0 && kind != os.ModeDir {
		return "", fmt.Errorf("ZIP entry %q is not a regular file or directory", entry.Name)
	}
	return name, nil
}

// ReadPrismArchive indexes an archive. The reader must remain open for extraction.
func ReadPrismArchive(src io.ReaderAt, size int64) (*PrismArchive, error) {
	archive, err := zip.NewReader(src, size)
	if err != nil {
		return nil, fmt.Errorf("invalid Prism ZIP: %w", err)
	}
	if len(archive.File) > maxPrismEntries {
		return nil, fmt.Errorf("Prism ZIP contains too many entries")
	}

	var manifest *zip.File
	var expanded uint64
	for _, entry := range archive.File {
		name, err := zipMemberName(entry)
		if err != nil {
			return nil, err
		}
		if entry.UncompressedSize64 > maxPrismExpanded-expanded {
			return nil, fmt.Errorf("Prism ZIP exceeds the 2 GiB expanded size limit")
		}
		expanded += entry.UncompressedSize64
		if path.Base(name) == "mmc-pack.json" && strings.Count(name, "/") <= 1 && entry.Mode().IsRegular() {
			if manifest != nil {
				return nil, fmt.Errorf("Prism ZIP contains more than one instance")
			}
			manifest = entry
		}
	}
	if manifest == nil {
		return nil, fmt.Errorf("mmc-pack.json missing; choose a native Prism Launcher ZIP export")
	}

	pack := &PrismArchive{
		Mods:             []string{},
		Worlds:           []string{},
		MountDirs:        []string{},
		DefaultMountDirs: []string{},
		files:            make(map[string]*zip.File),
	}
	if err := pack.readVersions(manifest); err != nil {
		return nil, err
	}

	instanceRoot := strings.TrimSuffix(manifest.Name, "mmc-pack.json")
	gameRoot := ""
	seen := make(map[string]bool)
	mounts := make(map[string]bool)
	for _, entry := range archive.File {
		relative, inside := strings.CutPrefix(strings.TrimSuffix(entry.Name, "/"), instanceRoot)
		game, file, hasFile := strings.Cut(relative, "/")
		if !inside || !hasFile || (game != "minecraft" && game != ".minecraft") {
			continue
		}
		first, name, _ := strings.Cut(file, "/")
		isDir := entry.FileInfo().IsDir()
		if first == "mods" {
			if !entry.Mode().IsRegular() || strings.Contains(name, "/") || !strings.EqualFold(path.Ext(name), ".jar") {
				continue
			}
			pack.Mods = append(pack.Mods, name)
		} else if first == "saves" {
			// A save is a source for the managed world, never a folder mount.
			world, member, nested := strings.Cut(name, "/")
			if !nested || member == "session.lock" {
				continue
			}
			if member == "level.dat" && entry.Mode().IsRegular() && entry.UncompressedSize64 > 0 {
				pack.Worlds = append(pack.Worlds, world)
			}
		} else {
			dir := file
			if entry.Mode().IsRegular() {
				dir = path.Dir(file)
			}
			if ValidateMountPath(dir) != nil || slices.Contains(skippedPrismFolders, strings.ToLower(first)) {
				continue
			}
			mounts[first] = true
		}
		if gameRoot != "" && gameRoot != game {
			return nil, fmt.Errorf("Prism ZIP contains files under both minecraft and .minecraft")
		}
		gameRoot = game
		if isDir {
			pack.directories = append(pack.directories, file)
			continue
		}
		folded := strings.ToLower(file)
		if seen[folded] {
			return nil, fmt.Errorf("duplicate Prism file %q", file)
		}
		seen[folded] = true
		pack.files[file] = entry
	}
	if len(pack.Mods) == 0 {
		return nil, fmt.Errorf("no mod JARs found; include the mods folder when exporting from Prism")
	}
	for dir := range mounts {
		pack.MountDirs = append(pack.MountDirs, dir)
	}
	for _, dir := range defaultPrismMountDirs {
		if mounts[dir] {
			pack.DefaultMountDirs = append(pack.DefaultMountDirs, dir)
		}
	}
	sort.Strings(pack.MountDirs)
	sort.Strings(pack.Mods)
	sort.Strings(pack.Worlds)
	return pack, nil
}

func (pack *PrismArchive) readVersions(manifest *zip.File) error {
	if manifest.UncompressedSize64 > maxPrismManifest {
		return fmt.Errorf("mmc-pack.json is too large")
	}
	file, err := manifest.Open()
	if err != nil {
		return err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxPrismManifest+1))
	if err != nil {
		return fmt.Errorf("cannot read mmc-pack.json: %w", err)
	}
	var profile struct {
		Components []struct {
			UID      string `json:"uid"`
			Version  string `json:"version"`
			Disabled bool   `json:"disabled"`
		} `json:"components"`
	}
	if err := json.Unmarshal(content, &profile); err != nil {
		return fmt.Errorf("invalid mmc-pack.json: %w", err)
	}
	for _, component := range profile.Components {
		if component.Disabled {
			continue
		}
		switch component.UID {
		case "net.minecraft":
			pack.MinecraftVersion = component.Version
		case "net.minecraftforge":
			pack.ForgeVersion = component.Version
		}
	}
	return nil
}

// SelectedMods resolves the requested JAR names against those in the archive.
func (pack *PrismArchive) SelectedMods(requested []string) ([]string, error) {
	if requested == nil {
		return pack.Mods, nil
	}
	selected := make([]string, 0, len(requested))
	seen := make(map[string]bool)
	for _, name := range requested {
		if !strings.Contains(name, "/") && pack.files["mods/"+name] != nil && !seen[name] {
			selected = append(selected, name)
			seen[name] = true
			continue
		}
		return nil, fmt.Errorf("invalid or duplicate Prism mod %q", name)
	}
	sort.Strings(selected)
	return selected, nil
}

// SelectedMountDirs validates the requested folders against the archive preview.
func (pack *PrismArchive) SelectedMountDirs(requested []string) ([]string, error) {
	if requested == nil {
		return pack.DefaultMountDirs, nil
	}
	selected := make([]string, 0, len(requested))
	for _, dir := range requested {
		if _, found := slices.BinarySearch(pack.MountDirs, dir); !found {
			return nil, fmt.Errorf("folder %q is unavailable in the Prism ZIP", dir)
		}
		if err := checkMountOverlap(dir, selected); err != nil {
			return nil, err
		}
		selected = append(selected, dir)
	}
	sort.Strings(selected)
	return selected, nil
}

// Extract installs selected files. An omitted folder selection uses the defaults.
func (pack *PrismArchive) Extract(root string, mods []string, mountDirs ...string) error {
	if mountDirs == nil {
		mountDirs = pack.DefaultMountDirs
	}
	selected, err := pack.SelectedMountDirs(mountDirs)
	if err != nil {
		return err
	}
	tree, err := openFileTree(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	mounts := make(map[string]bool, len(selected))
	for _, dir := range selected {
		mounts[dir] = true
	}
	for _, dir := range pack.directories {
		first, _, _ := strings.Cut(dir, "/")
		if mounts[first] {
			if err := tree.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
				return err
			}
		}
	}
	for _, name := range mods {
		file := "mods/" + name
		entry := pack.files[file]
		if entry == nil {
			return fmt.Errorf("Prism mod %q is missing from the archive", name)
		}
		if err := extractZipFile(tree, file, entry); err != nil {
			return err
		}
	}
	for file, entry := range pack.files {
		first, _, _ := strings.Cut(file, "/")
		if mounts[first] {
			if err := extractZipFile(tree, file, entry); err != nil {
				return err
			}
		}
	}
	return nil
}

// ExtractWorld installs one previewed save directly into the managed world directory.
func (pack *PrismArchive) ExtractWorld(root, world string) error {
	if _, found := slices.BinarySearch(pack.Worlds, world); !found {
		return fmt.Errorf("world %q is unavailable in the Prism ZIP", world)
	}
	tree, err := openFileTree(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	prefix := "saves/" + world + "/"
	for _, dir := range pack.directories {
		if relative, ok := strings.CutPrefix(dir, prefix); ok {
			if err := tree.MkdirAll(filepath.FromSlash("world/"+relative), 0o755); err != nil {
				return err
			}
		}
	}
	for file, entry := range pack.files {
		if relative, ok := strings.CutPrefix(file, prefix); ok {
			if err := extractZipFile(tree, "world/"+relative, entry); err != nil {
				return err
			}
		}
	}
	// Imported saves are staged by the dashboard. Forge rewrites existing
	// serverconfig and region files as the Minecraft user on first start.
	return giveMinecraftOwnership(root, filepath.Join(root, "world"), true)
}

func extractZipFile(tree *fileTree, name string, entry *zip.File) error {
	target := filepath.FromSlash(name)
	if err := tree.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := tree.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return fmt.Errorf("cannot extract %q: %w", name, copyErr)
	}
	return closeErr
}
