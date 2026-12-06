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
	// The minecraft-server-docker build for the forge-1.20.1 image.
	PrismImageForgeVersion = "47.3.6"
	maxPrismEntries        = 20000
	maxPrismExpanded       = 2 << 30
	maxPrismManifest       = 1 << 20
)

var prismFolders = []struct {
	path              string
	selectedByDefault bool
}{
	{"config", true},
	{"customnpcs", false},
	{"defaultconfigs", true},
	{"journeymap/server", false},
	{"kubejs", true},
	{"limitless_vehicle", false},
	{"tacz", false},
}

// PrismArchive describes the server files available in a native Prism export.
type PrismArchive struct {
	MinecraftVersion string   `json:"minecraftVersion"`
	ForgeVersion     string   `json:"forgeVersion"`
	Mods             []string `json:"mods"`
	MountDirs        []string `json:"mountDirs"`
	DefaultMountDirs []string `json:"defaultMountDirs"`

	files map[string]*zip.File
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
		name := strings.TrimSuffix(entry.Name, "/")
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") {
			return nil, fmt.Errorf("invalid ZIP path %q", entry.Name)
		}
		if !entry.Mode().IsRegular() && !entry.FileInfo().IsDir() {
			return nil, fmt.Errorf("ZIP entry %q is not a regular file or directory", entry.Name)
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
		if !entry.Mode().IsRegular() {
			continue
		}
		relative, inside := strings.CutPrefix(entry.Name, instanceRoot)
		game, file, hasFile := strings.Cut(relative, "/")
		if !inside || !hasFile || (game != "minecraft" && game != ".minecraft") {
			continue
		}
		dir, name, hasDir := strings.Cut(file, "/")
		if !hasDir {
			continue
		}
		if dir == "mods" {
			if strings.Contains(name, "/") || !strings.EqualFold(path.Ext(name), ".jar") {
				continue
			}
			pack.Mods = append(pack.Mods, name)
		} else if dir := prismMountDir(file); dir != "" {
			mounts[dir] = true
		} else {
			continue
		}
		if gameRoot != "" && gameRoot != game {
			return nil, fmt.Errorf("Prism ZIP contains files under both minecraft and .minecraft")
		}
		gameRoot = game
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
	for _, folder := range prismFolders {
		if !mounts[folder.path] {
			continue
		}
		pack.MountDirs = append(pack.MountDirs, folder.path)
		if folder.selectedByDefault {
			pack.DefaultMountDirs = append(pack.DefaultMountDirs, folder.path)
		}
	}
	sort.Strings(pack.Mods)
	return pack, nil
}

func prismMountDir(file string) string {
	for _, folder := range prismFolders {
		if strings.HasPrefix(file, folder.path+"/") {
			return folder.path
		}
	}
	return ""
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
		if !slices.Contains(pack.MountDirs, dir) || slices.Contains(selected, dir) {
			return nil, fmt.Errorf("invalid or duplicate Prism server folder %q", dir)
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
	for _, name := range mods {
		file := "mods/" + name
		entry := pack.files[file]
		if entry == nil {
			return fmt.Errorf("Prism mod %q is missing from the archive", name)
		}
		if err := extractPrismFile(root, file, entry); err != nil {
			return err
		}
	}
	for file, entry := range pack.files {
		dir := prismMountDir(file)
		if dir == "" || !slices.Contains(mountDirs, dir) {
			continue
		}
		if err := extractPrismFile(root, file, entry); err != nil {
			return err
		}
	}
	return nil
}

func extractPrismFile(root, name string, entry *zip.File) error {
	target := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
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
