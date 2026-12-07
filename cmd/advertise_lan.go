package cmd

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/spf13/cobra"
)

func newAdvertiseLANCmd() *cobra.Command {
	var bindIP string
	var inventory string
	var port int
	var checkSupport bool
	cmd := &cobra.Command{
		Use:   "advertise-lan [WORLD]",
		Short: "Advertise Minecraft worlds on the local network",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if checkSupport {
				if !minecraft.LANDiscoveryAvailable() {
					return fmt.Errorf("Compose LAN discovery is unavailable")
				}
				return nil
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if len(args) == 1 {
				if inventory != "" {
					return fmt.Errorf("choose either a world or an inventory URL")
				}
				return minecraft.AdvertiseLAN(ctx, args[0], bindIP, port)
			}
			if inventory == "" {
				host := os.Getenv("MCRUN_LAN_INVENTORY_HOST")
				switch host {
				case "", "0.0.0.0":
					host = "127.0.0.1"
				case "::":
					host = "::1"
				}
				webPort := os.Getenv("MCRUN_LAN_INVENTORY_PORT")
				if webPort == "" {
					webPort = "8080"
				}
				inventory = (&url.URL{Scheme: "http", Host: net.JoinHostPort(host, webPort), Path: "/lan-worlds"}).String()
			}
			return minecraft.AdvertiseLANInventory(ctx, inventory, bindIP)
		},
	}
	cmd.Flags().StringVar(&bindIP, "bind-ip", os.Getenv("MCRUN_LAN_IP"), "Source IPv4 address for LAN broadcasts")
	cmd.Flags().StringVar(&inventory, "inventory", "", "Dashboard LAN world inventory URL")
	cmd.Flags().IntVar(&port, "port", 25565, "Published TCP game port in single-world mode")
	cmd.Flags().BoolVar(&checkSupport, "check-support", false, "Check support for Compose LAN discovery")
	return cmd
}
