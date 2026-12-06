package api

import (
	"os"
	"os/signal"
	"syscall"

	apiserver "github.com/dm0275/mcrun/pkg/api"
	"github.com/spf13/cobra"
)

func NewAPICmd() *cobra.Command {
	var (
		host  string
		port  int
		uiDir string
	)

	cmd := &cobra.Command{
		Use:   "api",
		Short: "Start the mcrun HTTP API server",
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := apiserver.NewServerWithUI(host, port, uiDir)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.Printf("Starting API server on %s\n", server.Addr())
			return server.Start(ctx)
		},
	}

	cmd.Flags().StringVar(&host, "host", "0.0.0.0", "Host interface to bind the API server")
	cmd.Flags().IntVar(&port, "port", 8080, "Port that the API server listens on")
	cmd.Flags().StringVar(&uiDir, "ui-dir", "", "Directory containing the built web dashboard")

	return cmd
}
