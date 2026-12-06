package forge

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/dm0275/mcrun/cmd/common"
	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/dm0275/mcrun/utils"
	"github.com/spf13/cobra"
)

func NewForgeStartCmd() *cobra.Command {
	mcConfig := minecraft.NewMinecraftForgeConfig()
	forgeCmd := &cobra.Command{
		Use:   "start",
		Short: "Launch a Minecraft Forge server instance.",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println(fmt.Sprintf("Starting forge server: %s", mcConfig.WorldName))

			// Setup directories
			err := minecraft.SetupDirectories(mcConfig)
			utils.CheckErr(err)

			meta, err := minecraft.LoadServerMetadata(mcConfig.RootDir)
			if err == nil && meta.PrismForgeVersion != "" {
				if cmd.Flags().Changed("version") && mcConfig.Version != meta.Version {
					utils.CheckErr(fmt.Errorf("this Prism server uses the %s image tag", meta.Version))
				}
				flags := cmd.Flags().NFlag()
				if flags == 1 || (flags == 2 && cmd.Flags().Changed("version")) {
					utils.CheckErr(minecraft.StartServerFromCompose(mcConfig.WorldName))
					fmt.Println("Minecraft server has started ✅")
					return
				}
				applyPrismSettings(cmd, mcConfig, meta)
			} else if err != nil && !errors.Is(err, os.ErrNotExist) {
				// Legacy servers can regenerate metadata if it is unreadable.
				fmt.Printf("Skipping existing server metadata: %v\n", err)
			}

			err = minecraft.EnsurePortAvailable(mcConfig.Port, mcConfig.WorldName)
			utils.CheckErr(err)

			if mcConfig.EnableRcon && strings.TrimSpace(mcConfig.RconPort) != "" {
				err = minecraft.EnsurePortAvailable(mcConfig.RconPort, mcConfig.WorldName)
				utils.CheckErr(err)
			}

			// Generate server properties
			if mcConfig.LocalServerConfig {
				err = minecraft.GenerateServerConfig(mcConfig.ServerConfigFile)
				utils.CheckErr(err)
			}

			switch {
			case mcConfig.PrismForgeVersion == "":
				err = minecraft.SyncMods(mcConfig)
			case cmd.Flags().Changed("curseforge-mod"):
				err = minecraft.SyncPrismManagedMods(mcConfig)
			}
			utils.CheckErr(err)

			err = minecraft.SaveServerMetadata(mcConfig)
			utils.CheckErr(err)

			// Generate Compose file
			err = minecraft.GenerateComposeFile(mcConfig)
			utils.CheckErr(err)

			// Start the server
			err = minecraft.StartServer(mcConfig)
			utils.CheckErr(err)

			fmt.Println("Minecraft server has started ✅")
		},
	}

	// Configure flags
	configureForgeStartFlags(forgeCmd, mcConfig)

	return forgeCmd
}

func applyPrismSettings(cmd *cobra.Command, cfg *minecraft.MinecraftConfig, meta *minecraft.ServerMetadata) {
	cfg.Version = meta.Version
	cfg.Image = meta.Image
	cfg.PrismForgeVersion = meta.PrismForgeVersion
	cfg.ImportedMods = meta.ImportedMods
	cfg.ExistingMods = meta.Mods
	for _, mount := range meta.MountDirs {
		if !slices.Contains(cfg.MountDirs, mount) {
			cfg.MountDirs = append(cfg.MountDirs, mount)
		}
	}
	if !cmd.Flags().Changed("curseforge-mod") {
		cfg.Mods = meta.Mods
	}
	if !cmd.Flags().Changed("port") {
		cfg.Port = meta.Port
	}
	if !cmd.Flags().Changed("min-memory") && meta.MinMemory != "" {
		cfg.MinMemory = meta.MinMemory
	}
	if !cmd.Flags().Changed("max-memory") && meta.MaxMemory != "" {
		cfg.MaxMemory = meta.MaxMemory
	}
	if !cmd.Flags().Changed("enable-rcon") {
		cfg.EnableRcon = meta.EnableRcon
	}
	if !cmd.Flags().Changed("rcon-port") && meta.RconPort != "" {
		cfg.RconPort = meta.RconPort
	}
	if !cmd.Flags().Changed("rcon-password") && meta.RconPassword != "" {
		cfg.RconPassword = meta.RconPassword
	}
}

func configureForgeStartFlags(cmd *cobra.Command, mcconfig *minecraft.MinecraftConfig) {
	common.ConfigureCommonFlags(cmd, mcconfig)
}
