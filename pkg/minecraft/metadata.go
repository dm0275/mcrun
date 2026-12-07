package minecraft

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dm0275/mcrun/pkg/mods"
)

const metadataFileName = "metadata.json"

// ServerMetadata stores basic information about a provisioned server.
type ServerMetadata struct {
	WorldName         string      `json:"worldName"`
	Type              string      `json:"type"`
	Version           string      `json:"version"`
	Image             string      `json:"image"`
	Port              string      `json:"port"`
	MaxMemory         string      `json:"maxMemory,omitempty"`
	MinMemory         string      `json:"minMemory,omitempty"`
	MountDirs         []string    `json:"mountDirs,omitempty"`
	ShowInLANGames    *bool       `json:"showInLanGames,omitempty"`
	PrismForgeVersion string      `json:"prismForgeVersion,omitempty"`
	ImportedMods      []string    `json:"importedMods,omitempty"`
	DisabledPrismMods []string    `json:"disabledPrismMods,omitempty"`
	Mods              []mods.Spec `json:"mods,omitempty"`
	EnableRcon        bool        `json:"enableRcon"`
	RconPort          string      `json:"rconPort,omitempty"`
	RconPassword      string      `json:"rconPassword,omitempty"`
	CreatedAt         time.Time   `json:"createdAt"`
	UpdatedAt         time.Time   `json:"updatedAt"`
}

// SaveServerMetadata writes metadata for the provided configuration, preserving the
// original creation timestamp if a metadata file already exists.
func SaveServerMetadata(cfg *MinecraftConfig) error {
	if cfg.RootDir == "" {
		return fmt.Errorf("server root directory is required to write metadata")
	}

	metaPath := filepath.Join(cfg.RootDir, metadataFileName)
	meta := &ServerMetadata{
		WorldName:         cfg.WorldName,
		Type:              cfg.ServerType,
		Version:           cfg.Version,
		Image:             cfg.Image,
		Port:              cfg.Port,
		MaxMemory:         cfg.MaxMemory,
		MinMemory:         cfg.MinMemory,
		MountDirs:         cfg.MountDirs,
		ShowInLANGames:    cfg.ShowInLANGames,
		PrismForgeVersion: cfg.PrismForgeVersion,
		ImportedMods:      cfg.ImportedMods,
		Mods:              cfg.Mods,
		EnableRcon:        cfg.EnableRcon,
		CreatedAt:         time.Now().UTC(),
	}

	if cfg.EnableRcon {
		meta.RconPort = cfg.RconPort
		meta.RconPassword = cfg.RconPassword
	}

	if existing, err := LoadServerMetadata(cfg.RootDir); err == nil {
		meta.CreatedAt = existing.CreatedAt
		if meta.ShowInLANGames == nil {
			meta.ShowInLANGames = existing.ShowInLANGames
		}
	}

	if err := saveMetadata(metaPath, meta); err != nil {
		return err
	}
	cfg.ShowInLANGames = meta.ShowInLANGames
	return nil
}

func saveMetadata(filename string, meta *ServerMetadata) error {
	meta.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}

	return writeServerFile(filename, data)
}

func writeServerFile(filename string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(filename); err == nil && info.Mode().IsRegular() {
		mode = info.Mode().Perm()
	}
	file, err := os.CreateTemp(filepath.Dir(filename), ".mcrun-config-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filename)
}

// LoadServerMetadata loads metadata for the given world directory.
func LoadServerMetadata(rootDir string) (*ServerMetadata, error) {
	metaPath := filepath.Join(rootDir, metadataFileName)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}

	var meta ServerMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	meta.DisabledPrismMods, err = loadDisabledPrismMods(rootDir, meta.ImportedMods)
	if err != nil {
		return nil, err
	}

	return &meta, nil
}

// LoadWorldMetadata reads metadata for a server under the configured data directory.
func LoadWorldMetadata(worldName string) (*ServerMetadata, error) {
	dir, err := McRunHomeDir()
	if err != nil {
		return nil, err
	}
	return loadServerMetadataInDataDir(dir, worldName)
}

func loadServerMetadataInDataDir(dataDir, worldName string) (*ServerMetadata, error) {
	if err := ValidateWorldName(worldName); err != nil {
		return nil, err
	}
	root := filepath.Join(dataDir, worldName)
	if err := validateDataPaths(dataDir, root, filepath.Join(root, metadataFileName)); err != nil {
		return nil, err
	}
	return LoadServerMetadata(root)
}
