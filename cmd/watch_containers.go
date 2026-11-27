package cmd

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/docker/docker/api/types/events"
	"github.com/docker/docker/client"
	"github.com/spf13/cobra"

	"github.com/mitte-sh/mitte/pkg/deployer"
	"github.com/mitte-sh/mitte/pkg/logger"
	"github.com/mitte-sh/mitte/pkg/router"
	"github.com/mitte-sh/mitte/pkg/state"
)

var watchContainersCmd = &cobra.Command{
	Use:   "watch-containers",
	Short: "Monitor Docker container events and fix routes automatically",
	Long: `Monitor Docker container events and fix routes automatically.

This command runs as a daemon that watches for Docker container start/restart events.
When a container starts, it detects the new port and updates Caddy configuration.

Run this as a systemd service to automatically fix routes after Docker restarts.`,
	Run: func(cmd *cobra.Command, args []string) {
		logger.Error("-----> Starting Docker container watcher...")
		logger.Error("-----> Monitoring for container start/restart events")

		ctx := context.Background()

		// Create Docker client
		cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
		if err != nil {
			logger.Error("Could not create Docker client", "err", err)
			os.Exit(1)
		}
		defer cli.Close()

		// Initial scan to fix any existing broken routes
		logger.Error("-----> Performing initial route check...")
		reconcile(cli)

		// Start watching Docker events
		eventsChan, errChan := cli.Events(ctx, events.ListOptions{})

		// Periodically reconcile all routes so the system is eventually
		// self-consistent even if a Docker event is missed.
		reconcileTicker := time.NewTicker(1 * time.Minute)
		defer reconcileTicker.Stop()

		for {
			select {
			case event := <-eventsChan:
				handleDockerEvent(ctx, cli, event)
			case <-reconcileTicker.C:
				reconcile(cli)
			case err := <-errChan:
				logger.Error(fmt.Sprintf("Error receiving Docker events: %v", err))
				// Wait a bit before trying to reconnect
				time.Sleep(5 * time.Second)
				// Try to reconnect
				cli, err = client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
				if err != nil {
					logger.Error(fmt.Sprintf("Error reconnecting to Docker: %v", err))
					os.Exit(1)
				}
				eventsChan, errChan = cli.Events(ctx, events.ListOptions{})
			}
		}
	},
}

func reconcile(cli *client.Client) {
	if _, err := ReconcileAllRoutes(context.Background(), cli); err != nil {
		logger.Error("Could not reconcile routes", "err", err)
	}
}

func handleDockerEvent(ctx context.Context, cli *client.Client, event events.Message) {
	// We're interested in container start events
	if event.Type != "container" || (event.Action != "start" && event.Action != "restart") {
		return
	}

	containerID := event.Actor.ID
	containerName := event.Actor.Attributes["name"]

	// Resolve the app from the container's mitte labels. This is authoritative:
	// it works regardless of the container's Docker name, so custom
	// ContainerName values and renamed containers are handled correctly.
	appName := event.Actor.Attributes["com.mitte.app"]
	if appName == "" {
		logger.Info(fmt.Sprintf("-----> Ignoring non-mitte container event: %s", containerName))
		return
	}

	logger.Error(fmt.Sprintf("-----> Container event: %s %s (%s)", event.Action, containerName, containerID[:12]))

	// Check if this app exists in our state
	app, err := state.Load(appName)
	if err != nil {
		// App doesn't exist in our state
		return
	}

	// Get current port
	currentPort, err := deployer.GetContainerHostPort(ctx, cli, state.ResolveContainerName(app))
	if err != nil {
		logger.Warn(fmt.Sprintf("Could not get port for %s", appName), "err", err)
		return
	}

	// Check if port has changed
	if app.HostPort == currentPort {
		logger.Error(fmt.Sprintf("  ✓ Port unchanged for %s: %s", appName, currentPort))
		return
	}

	logger.Error(fmt.Sprintf("  ! Port changed for %s: %s -> %s", appName, app.HostPort, currentPort))

	// Update app state
	app.HostPort = currentPort
	if err := app.Save(); err != nil {
		logger.Warn("Could not save app state", "err", err)
	}

	// Update Caddy route
	if len(app.Domains) > 0 {
		authEnabled := app.Auth != nil && app.Auth.Enabled
		authPolicy := ""
		if authEnabled {
			authPolicy = app.Auth.Policy
		}
		if err := router.SetAppRoutesWithAuth(appName, app.Domains, currentPort, authEnabled, authPolicy, app.StreamPaths, app.DynamicPathsOrDefault(), app.CompressionEnabled(), app.CacheHeadersEnabled()); err != nil {
			logger.Error("Could not update Caddy route", "err", err)
		} else {
			logger.Error(fmt.Sprintf("  ✓ Updated Caddy route for %s to port %s", appName, currentPort))
		}
	}
}

func init() {
	rootCmd.AddCommand(watchContainersCmd)
}
