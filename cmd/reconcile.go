package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/docker/docker/client"

	"github.com/mitte-sh/mitte/pkg/deployer"
	"github.com/mitte-sh/mitte/pkg/logger"
	"github.com/mitte-sh/mitte/pkg/router"
	"github.com/mitte-sh/mitte/pkg/state"
)

// ReconcileAllRoutes walks every app state file, re-reads the live container
// port, and rebuilds each app's Caddy route from that authoritative value. It
// is the single source of reconciliation used by `fix-routes`, the watcher's
// boot scan, and the periodic timer. It returns the number of routes that were
// regenerated.
func ReconcileAllRoutes(ctx context.Context, cli *client.Client) (int, error) {
	const appsDir = "/var/lib/mitte/apps"

	files, err := os.ReadDir(appsDir)
	if err != nil {
		return 0, fmt.Errorf("could not read apps directory: %w", err)
	}

	fixedCount := 0
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}

		appName := strings.TrimSuffix(file.Name(), ".json")
		app, err := state.Load(appName)
		if err != nil {
			logger.Warn(fmt.Sprintf("Could not load state for %s", appName), "err", err)
			continue
		}

		currentPort, err := deployer.GetContainerHostPort(ctx, cli, state.ResolveContainerName(app))
		if err != nil {
			// Container not running; leave the cached route untouched.
			continue
		}

		if app.HostPort != currentPort {
			logger.Error(fmt.Sprintf("  ! Port changed for %s: %s -> %s", appName, app.HostPort, currentPort))
			app.HostPort = currentPort
			if err := app.Save(); err != nil {
				logger.Warn("Could not save app state", "err", err)
			}
		}

		// Regenerate the route unconditionally so any template changes or
		// invalid directives are repaired, resetting the app to its current
		// configuration defaults.
		if len(app.Domains) == 0 {
			continue
		}

		authEnabled := app.Auth != nil && app.Auth.Enabled
		authPolicy := ""
		if authEnabled {
			authPolicy = app.Auth.Policy
		}
		if err := router.SetAppRoutesWithAuth(appName, app.Domains, currentPort, authEnabled, authPolicy, app.StreamPaths, app.DynamicPathsOrDefault(), app.CompressionEnabled(), app.CacheHeadersEnabled()); err != nil {
			logger.Error("Could not update Caddy route", "err", err)
			continue
		}
		logger.Error(fmt.Sprintf("  ✓ Regenerated Caddy route for %s (port %s)", appName, currentPort))
		fixedCount++
	}

	return fixedCount, nil
}
