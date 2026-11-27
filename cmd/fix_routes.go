package cmd

import (
	"context"

	"github.com/docker/docker/client"
	"github.com/spf13/cobra"

	"github.com/mitte-sh/mitte/pkg/logger"
)

var fixRoutesCmd = &cobra.Command{
	Use:   "fix-routes",
	Short: "Fix broken Caddy routes after Docker restart",
	Long: `Fix broken Caddy routes after Docker restart.

This command scans all deployed applications, detects their current running ports,
and updates Caddy configuration to point to the correct ports.

Use this after Docker daemon restart or when Caddy shows "connection refused" errors.`,
	Run: func(cmd *cobra.Command, args []string) {
		logger.Error("-----> Scanning for broken routes...")

		ctx := context.Background()
		cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
		if err != nil {
			logger.Error("Could not create Docker client", "err", err)
			return
		}
		defer cli.Close()

		fixedCount, err := ReconcileAllRoutes(ctx, cli)
		if err != nil {
			logger.Error("Could not reconcile routes", "err", err)
			return
		}

		if fixedCount > 0 {
			logger.Info("Regenerated route(s).", "count", fixedCount)
		} else {
			logger.Info("No routes regenerated.")
		}
	},
}

func init() {
	rootCmd.AddCommand(fixRoutesCmd)
}
