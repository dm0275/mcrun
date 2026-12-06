package common

import (
	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/spf13/cobra"
)

func ConfigureCommonFlags(cmd *cobra.Command, mcconfig *minecraft.MinecraftConfig) {
	cmd.Flags().StringVarP(&mcconfig.WorldName, "world-name", "", "", "Name for the Minecraft server")
	cmd.MarkFlagRequired("world-name")

	cmd.Flags().StringVarP(&mcconfig.Version, "version", "", mcconfig.Version, "Minecraft version")
	cmd.Flags().StringVar(&mcconfig.Port, "port", "auto", "Server port or auto")
	cmd.Flags().BoolVar(&mcconfig.EnableRcon, "enable-rcon", mcconfig.EnableRcon, "Enable RCON connections")
	cmd.Flags().StringVar(&mcconfig.RconPort, "rcon-port", "auto", "RCON port or auto (used when RCON is enabled)")
	cmd.Flags().StringVar(&mcconfig.RconPassword, "rcon-password", mcconfig.RconPassword, "RCON password (used when enable-rcon is true)")
	cmd.Flags().StringVarP(&mcconfig.MinMemory, "min-memory", "", mcconfig.MinMemory, "Minimum memory limit")
	cmd.Flags().StringVarP(&mcconfig.MaxMemory, "max-memory", "", mcconfig.MaxMemory, "Maximum memory limit")
	cmd.Flags().StringVarP(&mcconfig.Seed, "seed", "", mcconfig.Seed, "Minecraft Seed")
	cmd.Flags().BoolVarP(&mcconfig.EnableCmdBlock, "enable-cmd-block", "", mcconfig.EnableCmdBlock, "Enable Command block")
	cmd.Flags().StringVarP(&mcconfig.GameMode, "gamemode", "", mcconfig.GameMode, "Gamemode: Survival mode is gametype=0, Creative is gametype=1, Adventure is gametype=2, and Spectator is gametype=3")
	cmd.Flags().StringSliceVarP(&mcconfig.MountDirs, "mound-dirs", "", []string{}, "Specifies the local directories that should be mounted")
	cmd.Flags().StringVar(&mcconfig.CurseForgeAPIKey, "curseforge-api-key", mcconfig.CurseForgeAPIKey, "API key for CurseForge downloads (defaults to CURSEFORGE_API_KEY env var)")
	cmd.Flags().Var(newCurseForgeModFlag(&mcconfig.Mods), "curseforge-mod", "Fetch a mod from CurseForge using projectID[@gameVersion] (repeatable)")
}

// AssignStartPorts reuses saved settings unless the caller supplies a flag.
func AssignStartPorts(cmd *cobra.Command, cfg *minecraft.MinecraftConfig, meta *minecraft.ServerMetadata) error {
	if meta != nil {
		if !cmd.Flags().Changed("port") && meta.Port != "" {
			cfg.Port = meta.Port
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
	return minecraft.AssignServerPorts(cfg)
}
