package minecraft

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dm0275/mcrun/pkg/mods"
)

type MinecraftConfig struct {
	WorldName         string
	WorldDir          string
	ModsDir           string
	ModCacheDir       string
	RootDir           string
	Version           string
	Port              string
	MaxMemory         string
	MinMemory         string
	Image             string
	Seed              string
	GameMode          string
	EnableCmdBlock    bool
	McRunDir          string
	ServerConfigFile  string
	LocalServerConfig bool
	ShowInLANGames    *bool
	MountDirs         []string
	PrismForgeVersion string
	ImportedMods      []string
	Mods              []mods.Spec
	ExistingMods      []mods.Spec
	CurseForgeAPIKey  string
	ServerType        string
	EnableRcon        bool
	RconPort          string
	RconPassword      string
	dockerComposeFile string
}

func NewMinecraftConfig() *MinecraftConfig {
	return &MinecraftConfig{
		Version:           "1.19.3",
		Port:              "25565",
		MaxMemory:         "3G",
		MinMemory:         "3G",
		Image:             ServerImage,
		GameMode:          "0",
		EnableCmdBlock:    false,
		LocalServerConfig: true,
		CurseForgeAPIKey:  os.Getenv("CURSEFORGE_API_KEY"),
		ServerType:        "vanilla",
		EnableRcon:        false,
		RconPort:          "25575",
		RconPassword:      "minecraft",
	}
}

func NewMinecraftForgeConfig() *MinecraftConfig {
	return &MinecraftConfig{
		Version:           "forge-1.20.1",
		Port:              "25565",
		MaxMemory:         "3G",
		MinMemory:         "3G",
		Image:             ServerImage,
		GameMode:          "0",
		EnableCmdBlock:    true,
		LocalServerConfig: true,
		CurseForgeAPIKey:  os.Getenv("CURSEFORGE_API_KEY"),
		ServerType:        "forge",
		EnableRcon:        false,
		RconPort:          "25575",
		RconPassword:      "minecraft",
	}
}

func NewMinecraftFabricConfig() *MinecraftConfig {
	return &MinecraftConfig{
		Version:           "fabric-1.20.1",
		Port:              "25565",
		MaxMemory:         "3G",
		MinMemory:         "3G",
		Image:             ServerImage,
		GameMode:          "0",
		EnableCmdBlock:    true,
		LocalServerConfig: true,
		CurseForgeAPIKey:  os.Getenv("CURSEFORGE_API_KEY"),
		ServerType:        "fabric",
		EnableRcon:        false,
		RconPort:          "25575",
		RconPassword:      "minecraft",
	}
}

func McRunHomeDir() (string, error) {
	if dir := os.Getenv("MCRUN_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(homeDir, ".mcrun"))
}

func SetupDirectories(mcconfig *MinecraftConfig) error {
	if err := mcconfig.ValidateProvisioning(); err != nil {
		return err
	}
	mcrunDir, err := McRunHomeDir()
	if err != nil {
		return err
	}

	serverRoot := filepath.Join(mcrunDir, mcconfig.WorldName)
	mcconfig.McRunDir = mcrunDir
	mcconfig.WorldDir = filepath.Join(serverRoot, "world")
	mcconfig.ModsDir = filepath.Join(serverRoot, "mods")
	mcconfig.ModCacheDir = filepath.Join(mcrunDir, "cache", "mods")
	mcconfig.RootDir = serverRoot

	if mcconfig.LocalServerConfig {
		mcconfig.ServerConfigFile = filepath.Join(serverRoot, "server.properties")
	}

	if err := mcconfig.validateDataPaths(); err != nil {
		return err
	}
	for _, dir := range []string{mcconfig.WorldDir, mcconfig.ModsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create server directory: %w", err)
		}
	}
	return nil
}

func (cfg *MinecraftConfig) prepareMountSources() error {
	for _, dir := range []string{cfg.WorldDir, cfg.ModsDir} {
		if err := giveMinecraftOwnership(cfg.RootDir, dir, false); err != nil {
			return err
		}
	}
	if cfg.LocalServerConfig {
		if err := giveMinecraftOwnership(cfg.RootDir, cfg.ServerConfigFile, false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, dir := range cfg.MountDirs {
		source := filepath.Join(cfg.RootDir, filepath.FromSlash(dir))
		if err := os.MkdirAll(source, 0o755); err != nil {
			return fmt.Errorf("create mount directory: %w", err)
		}
		if err := giveMinecraftOwnership(cfg.RootDir, source, true); err != nil {
			return err
		}
	}
	return nil
}
