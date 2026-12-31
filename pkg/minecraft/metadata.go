package minecraft

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/mods"
)

const metadataFileName = "metadata.json"

// ServerMetadata stores basic information about a provisioned server.
type ServerMetadata struct {
	Owner              *auth.Principal  `json:"owner,omitempty"`
	Assigned           []auth.Principal `json:"assigned,omitempty"`
	WorldName          string           `json:"worldName"`
	Type               string           `json:"type"`
	Version            string           `json:"version"`
	Image              string           `json:"image"`
	Port               string           `json:"port"`
	MaxMemory          string           `json:"maxMemory,omitempty"`
	MinMemory          string           `json:"minMemory,omitempty"`
	MountDirs          []string         `json:"mountDirs,omitempty"`
	ShowInLANGames     *bool            `json:"showInLanGames,omitempty"`
	PrismForgeVersion  string           `json:"prismForgeVersion,omitempty"`
	LoaderVersion      string           `json:"loaderVersion,omitempty"`
	PrismPackOverrides map[string]bool  `json:"prismPackOverrides,omitempty"`
	ImportedMods       []string         `json:"importedMods,omitempty"`
	DisabledPrismMods  []string         `json:"disabledPrismMods,omitempty"`
	Mods               []mods.Spec      `json:"mods,omitempty"`
	EnableRcon         bool             `json:"enableRcon"`
	RconPort           string           `json:"rconPort,omitempty"`
	RconPassword       string           `json:"rconPassword,omitempty"`
	CreatedAt          time.Time        `json:"createdAt"`
	UpdatedAt          time.Time        `json:"updatedAt"`
}

// SaveServerMetadata writes metadata for the provided configuration, preserving the
// original creation timestamp if a metadata file already exists.
func SaveServerMetadata(cfg *MinecraftConfig) error {
	if cfg.RootDir == "" {
		return fmt.Errorf("server root directory is required to write metadata")
	}

	meta := &ServerMetadata{
		Owner:             cfg.Owner,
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
		if existing.WorldName != cfg.WorldName {
			return errors.New("cannot preserve ownership for mismatched world")
		}
		meta.CreatedAt = existing.CreatedAt
		meta.Owner, meta.Assigned = existing.Owner, existing.Assigned
		meta.PrismPackOverrides = existing.PrismPackOverrides
		if existing.Type == meta.Type && existing.Image == meta.Image && existing.Version == meta.Version {
			meta.LoaderVersion = existing.LoaderVersion
		}
		if meta.ShowInLANGames == nil {
			meta.ShowInLANGames = existing.ShowInLANGames
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cannot preserve world ownership: %w", err)
	}

	if err := saveMetadata(cfg.RootDir, meta); err != nil {
		return err
	}
	cfg.ShowInLANGames = meta.ShowInLANGames
	return nil
}

func saveMetadata(root string, meta *ServerMetadata) error {
	dir, err := openFileTree(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	meta.UpdatedAt = time.Now().UTC()
	return writeMetadata(dir, meta)
}

func writeMetadata(dir serverFileDir, meta *ServerMetadata) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}

	return replaceServerFile(dir, metadataFileName, data)
}

// LoadServerMetadata loads metadata for the given world directory.
func LoadServerMetadata(rootDir string) (*ServerMetadata, error) {
	data, err := readServerFile(rootDir, metadataFileName)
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

// SaveAssignments is called under the provisioning lock after authorization.
func SaveAssignments(world string, assigned []auth.Principal) error {
	home, err := McRunHomeDir()
	if err != nil {
		return err
	}
	meta, err := loadServerMetadataInDataDir(home, world)
	if err != nil {
		return err
	}
	if meta.WorldName != world {
		return ErrOutsideDataDir
	}
	meta.Assigned = assigned
	return saveMetadata(filepath.Join(home, world), meta)
}
