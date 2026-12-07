package cmd

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/spf13/cobra"
)

func newAdvertiseLANCmd() *cobra.Command {
	var bindIP string
	var port int
	cmd := &cobra.Command{
		Use:   "advertise-lan WORLD",
		Short: "Advertise a running Minecraft world on the local network",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return minecraft.AdvertiseLAN(ctx, args[0], bindIP, port)
		},
	}
	cmd.Flags().StringVar(&bindIP, "bind-ip", "", "Source IPv4 address for LAN broadcasts")
	cmd.Flags().IntVar(&port, "port", 25565, "Published TCP game port")
	return cmd
}
