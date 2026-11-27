package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/mitte-sh/mitte/pkg/actions"
	"github.com/mitte-sh/mitte/pkg/builder"
	"github.com/mitte-sh/mitte/pkg/config"
	"github.com/mitte-sh/mitte/pkg/deployer"
	"github.com/mitte-sh/mitte/pkg/logger"
	"github.com/mitte-sh/mitte/pkg/registry"
	"github.com/mitte-sh/mitte/pkg/router"
	"github.com/mitte-sh/mitte/pkg/state"
)

var appsCmd = &cobra.Command{
	Use:     "apps",
	Short:   "Manage your applications",
	Aliases: []string{"app"},
}

var appsListCmd = &cobra.Command{
	Use:     "list",
	Short:   "List all deployed applications",
	Aliases: []string{"ls"},
	Run:     runAppsList,
}

const placeholderImage = "nginxdemos/hello:plain-text"

var appsCreateCmd = &cobra.Command{
	Use:   "create <app-name>",
	Short: "Create a new application placeholder",
	Args:  cobra.ExactArgs(1),
	Run:   runAppsCreate,
}

// appsDestroyCmd handles `mitte apps destroy <app-name>`
var appsDestroyCmd = &cobra.Command{
	Use:   "destroy <app-name>",
	Short: "Permanently destroy an application",
	Long: `Permanently destroy an application.
This will stop and remove the container, delete all built images,
remove networking routes, and delete the git repository.
THIS ACTION IS IRREVERSIBLE.`,
	Aliases: []string{"remove"},
	Args:    cobra.ExactArgs(1),
	Run:     runAppsDestroy,
}

var appsBuildCmd = &cobra.Command{
	Use:   "build <app-name>",
	Short: "Build and deploy an application",
	Long: `Build an application from its latest git code and deploy it.
This will check out the latest code from the git repository, build a new Docker image
using the current environment variables, and deploy the application.`,
	Args: cobra.ExactArgs(1),
	Run:  runAppsBuild,
}

var appsSetImageCmd = &cobra.Command{
	Use:   "set-image <app-name> <image>",
	Short: "Set the Docker image for an application",
	Long: `Set a pre-built Docker image for an application.
This allows deploying applications using existing Docker images instead of building from source code.
Example: mitte apps set-image myapp nginx:latest`,
	Args: cobra.ExactArgs(2),
	Run:  runAppsSetImage,
}

var appsSetVolumesCmd = &cobra.Command{
	Use:   "set-volumes <app-name> <volume>...",
	Short: "Set volume mounts for an application",
	Long: `Set volume mounts for an application.
Volumes are specified as host:container pairs.
Examples:
  mitte apps set-volumes myapp /host/path:/container/path
  mitte apps set-volumes myapp /host/path:/container/path:ro $HOME/data:/app/data
  mitte apps set-volumes myapp /tmp/cache:/app/cache:rw`,
	Args: cobra.MinimumNArgs(2),
	Run:  runAppsSetVolumes,
}

var appsUnsetVolumesCmd = &cobra.Command{
	Use:   "unset-volumes <app-name> [volume...]",
	Short: "Unset volume mounts for an application",
	Long: `Unset volume mounts for an application.
Volumes are specified as host:container pairs.
Use the --all flag to remove all volume mounts.
By default, the application is redeployed to apply changes. Use the --no-restart flag to prevent this.
Examples:
  mitte apps unset-volumes myapp /host/path:/container/path
  mitte apps unset-volumes myapp --all`,
	Run: runAppsUnsetVolumes,
}

var appsSetPortsCmd = &cobra.Command{
	Use:   "set-ports <app-name> <port>...",
	Short: "Set port mappings for an application",
	Long: `Set port mappings for an application.
Ports are specified as host:container pairs.
Examples:
  mitte apps set-ports myapp 8080:80
  mitte apps set-ports myapp 9200:9200 3000:80
  mitte apps set-ports myapp 8443:443 8080:8080`,
	Args: cobra.MinimumNArgs(2),
	Run:  runAppsSetPorts,
}

var appsUnsetPortsCmd = &cobra.Command{
	Use:   "unset-ports <app-name> [port...]",
	Short: "Unset port mappings for an application",
	Long: `Unset port mappings for an application.
Ports are specified as host:container pairs.
Use the --all flag to remove all port mappings.
By default, the application is redeployed to apply changes. Use the --no-restart flag to prevent this.
Examples:
  mitte apps unset-ports myapp 8080:80
  mitte apps unset-ports myapp --all`,
	Run: runAppsUnsetPorts,
}

var appsListVolumesCmd = &cobra.Command{
	Use:     "list-volumes <app-name>",
	Short:   "List volume mounts for an application",
	Aliases: []string{"volumes"},
	Args:    cobra.ExactArgs(1),
	Run:     runAppsListVolumes,
}

var appsListPortsCmd = &cobra.Command{
	Use:     "list-ports <app-name>",
	Short:   "List port mappings for an application",
	Aliases: []string{"ports"},
	Args:    cobra.ExactArgs(1),
	Run:     runAppsListPorts,
}

var appsDeployImageCmd = &cobra.Command{
	Use:   "deploy-image <app-name>",
	Short: "Deploy an application using a pre-built Docker image",
	Long: `Deploy an application using a pre-built Docker image that has been configured with set-image.
This will pull the image if it's not available locally, create and start a container with
the configured volumes, ports, and container name, then update the routing configuration.

⚠️  IMPORTANT: Environment variables are applied at runtime, not during image build.
For pre-built images, env vars will be available to the running container but not during
the image build process. If your app needs environment variables during build, use the
git push method with a Dockerfile instead.

Before running this command, you must:
1. Create the app: mitte apps create <app-name>
2. Set the image: mitte apps set-image <app-name> <image>
3. Optionally configure volumes: mitte apps set-volumes <app-name> <volumes...>
4. Optionally configure ports: mitte apps set-ports <app-name> <ports...>

Examples:
  mitte apps deploy-image myapp`,
	Args: cobra.ExactArgs(1),
	Run:  runAppsDeployImage,
}

var appsSetBuildpackCmd = &cobra.Command{
	Use:   "set-buildpack <app-name> <buildpack-id>",
	Short: "Set the buildpack to use for an application",
	Args:  cobra.ExactArgs(2),
	Run:   runAppsSetBuildpack,
}

var appsDetectBuildpackCmd = &cobra.Command{
	Use:   "detect-buildpack <app-name>",
	Short: "Detect and suggest a buildpack for an application",
	Args:  cobra.ExactArgs(1),
	Run:   runAppsDetectBuildpack,
}

var appsSetCommandCmd = &cobra.Command{
	Use:   "set-command <app-name> <command>...",
	Short: "Set the custom command/entrypoint for an application",
	Long: `Set the custom command or entrypoint arguments for an application.
This is equivalent to the command passed at the end of 'docker run'.
Example: mitte apps set-command myapp serve --port 8080`,
	Args: cobra.MinimumNArgs(2),
	Run:  runAppsSetCommand,
}

var appsSetUserCmd = &cobra.Command{
	Use:   "set-user <app-name> <user>",
	Short: "Set the custom user to run the application",
	Long: `Set the custom user (UID:GID or username) to run the application.
This is equivalent to the -u flag in 'docker run'.
Example: mitte apps set-user myapp 1000:1000`,
	Args: cobra.ExactArgs(2),
	Run:  runAppsSetUser,
}

var appsSetStreamPathsCmd = &cobra.Command{
	Use:   "set-stream-paths <app-name> <path>...",
	Short: "Set streaming (SSE) paths for an application",
	Long: `Set the paths that require real-time streaming (e.g. Server-Sent Events) for an application.
Each path is emitted as a Caddy matcher with flush_interval -1 so responses are flushed
immediately instead of being buffered, which unblocks SSE event streams.
Paths support Caddy wildcards, for example:
  mitte apps set-stream-paths myapp /sse/*
  mitte apps set-stream-paths myapp /events /sse/* /live`,
	Args: cobra.MinimumNArgs(2),
	Run:  runAppsSetStreamPaths,
}

var appsUnsetStreamPathsCmd = &cobra.Command{
	Use:   "unset-stream-paths <app-name> [path...]",
	Short: "Unset streaming (SSE) paths for an application",
	Long: `Unset streaming paths for an application.
Use the --all flag to remove all stream paths.
By default, the application is redeployed to apply changes. Use the --no-restart flag to prevent this.
Examples:
  mitte apps unset-stream-paths myapp /sse/*
  mitte apps unset-stream-paths myapp --all`,
	Run: runAppsUnsetStreamPaths,
}

var appsListStreamPathsCmd = &cobra.Command{
	Use:     "list-stream-paths <app-name>",
	Short:   "List streaming (SSE) paths for an application",
	Aliases: []string{"stream-paths"},
	Args:    cobra.ExactArgs(1),
	Run:     runAppsListStreamPaths,
}

var appsSetDynamicPathsCmd = &cobra.Command{
	Use:   "set-dynamic-paths <app-name> <path>...",
	Short: "Set dynamic (no-store) paths for an application",
	Long: `Set the paths that must never be cached by clients or intermediaries.
Each path is emitted as a Caddy matcher with a no-store Cache-Control header,
preventing caching of dynamic content (e.g. carts, checkouts, accounts, APIs).
Paths support Caddy wildcards, for example:
  mitte apps set-dynamic-paths myapp /cart* /checkout*
  mitte apps set-dynamic-paths myapp /account* /api/*
When no paths are set, the built-in defaults (/cart*, /checkout*, /account*,
/api/*) apply.`,
	Args: cobra.MinimumNArgs(2),
	Run:  runAppsSetDynamicPaths,
}

var appsUnsetDynamicPathsCmd = &cobra.Command{
	Use:   "unset-dynamic-paths <app-name> [path...]",
	Short: "Unset dynamic (no-store) paths for an application",
	Long: `Unset dynamic paths for an application.
Use the --all flag to remove all dynamic paths, falling back to the built-in defaults.
By default, the application is redeployed to apply changes. Use the --no-restart flag to prevent this.
Examples:
  mitte apps unset-dynamic-paths myapp /cart*
  mitte apps unset-dynamic-paths myapp --all`,
	Args: cobra.MinimumNArgs(1),
	Run:  runAppsUnsetDynamicPaths,
}

var appsListDynamicPathsCmd = &cobra.Command{
	Use:     "list-dynamic-paths <app-name>",
	Short:   "List dynamic (no-store) paths for an application",
	Aliases: []string{"dynamic-paths"},
	Args:    cobra.ExactArgs(1),
	Run:     runAppsListDynamicPaths,
}

var appsSetCompressionCmd = &cobra.Command{
	Use:   "set-compression <app-name> <on|off>",
	Short: "Enable or disable response compression for an application",
	Long: `Enable or disable zstd+gzip response compression for an application.
Compression reduces payload size for text-based assets (CSS, JS, HTML, SVG, JSON),
speeding up parallel asset downloads. Already-compressed formats (images, fonts,
video) are automatically skipped.
Compression is enabled by default for all apps.
Examples:
  mitte apps set-compression myapp on
  mitte apps set-compression myapp off`,
	Args: cobra.ExactArgs(2),
	Run:  runAppsSetCompression,
}

var appsSetCacheHeadersCmd = &cobra.Command{
	Use:   "set-cache-headers <app-name> <on|off>",
	Short: "Enable or disable static asset caching headers for an application",
	Long: `Enable or disable Cache-Control headers for an application's static assets.
When enabled, hashed/immutable assets are cached for one year and revalidating
assets for one hour, drastically reducing repeat downloads for returning visitors.
Cache headers are enabled by default for all apps.
Examples:
  mitte apps set-cache-headers myapp on
  mitte apps set-cache-headers myapp off`,
	Args: cobra.ExactArgs(2),
	Run:  runAppsSetCacheHeaders,
}

var appsEnableCmd = &cobra.Command{
	Use:   "enable <app-name>",
	Short: "Enable an application",
	Args:  cobra.ExactArgs(1),
	Run:   runAppsEnable,
}

var appsDisableCmd = &cobra.Command{
	Use:   "disable <app-name>",
	Short: "Disable an application",
	Args:  cobra.ExactArgs(1),
	Run:   runAppsDisable,
}

var appsExposeCmd = &cobra.Command{
	Use:   "expose <app-name>",
	Short: "Expose an internal application to the internet",
	Long: `Expose an internal application to the internet by assigning it a default domain
and creating Caddy routes. The app will remain reachable on localhost as well.`,
	Args: cobra.ExactArgs(1),
	Run:  runAppsExpose,
}

var appsUnexposeCmd = &cobra.Command{
	Use:   "unexpose <app-name>",
	Short: "Make an application internal (not exposed to the internet)",
	Long: `Make an application internal by removing its Caddy routes and binding its ports
to 127.0.0.1. The app remains reachable from other apps on the same host.`,
	Args: cobra.ExactArgs(1),
	Run:  runAppsUnexpose,
}

func init() {
	appsCmd.AddCommand(appsListCmd)

	appsCreateCmd.Flags().Bool("internal", false, "Create the app as internal (not exposed to the internet)")
	appsCmd.AddCommand(appsCreateCmd)

	appsCmd.AddCommand(appsDestroyCmd)
	appsCmd.AddCommand(appsBuildCmd)
	appsCmd.AddCommand(appsSetImageCmd)

	appsSetVolumesCmd.Flags().Bool("no-restart", false, "Set the volumes without restarting the application")
	appsCmd.AddCommand(appsSetVolumesCmd)

	appsUnsetVolumesCmd.Flags().Bool("all", false, "Remove all volume mounts")
	appsUnsetVolumesCmd.Flags().Bool("no-restart", false, "Unset the volumes without restarting the application")
	appsCmd.AddCommand(appsUnsetVolumesCmd)

	appsCmd.AddCommand(appsListVolumesCmd)

	appsSetPortsCmd.Flags().Bool("no-restart", false, "Set the ports without restarting the application")
	appsCmd.AddCommand(appsSetPortsCmd)

	appsUnsetPortsCmd.Flags().Bool("all", false, "Remove all port mappings")
	appsUnsetPortsCmd.Flags().Bool("no-restart", false, "Unset the ports without restarting the application")
	appsCmd.AddCommand(appsUnsetPortsCmd)

	appsCmd.AddCommand(appsListPortsCmd)
	appsCmd.AddCommand(appsDeployImageCmd)
	appsCmd.AddCommand(appsSetBuildpackCmd)
	appsCmd.AddCommand(appsDetectBuildpackCmd)
	appsCmd.AddCommand(appsSetCommandCmd)
	appsCmd.AddCommand(appsSetUserCmd)

	appsSetStreamPathsCmd.Flags().Bool("no-restart", false, "Set the stream paths without restarting the application")
	appsCmd.AddCommand(appsSetStreamPathsCmd)

	appsUnsetStreamPathsCmd.Flags().Bool("all", false, "Remove all stream paths")
	appsUnsetStreamPathsCmd.Flags().Bool("no-restart", false, "Unset the stream paths without restarting the application")
	appsCmd.AddCommand(appsUnsetStreamPathsCmd)

	appsCmd.AddCommand(appsListStreamPathsCmd)

	appsSetDynamicPathsCmd.Flags().Bool("no-restart", false, "Set the dynamic paths without restarting the application")
	appsCmd.AddCommand(appsSetDynamicPathsCmd)

	appsUnsetDynamicPathsCmd.Flags().Bool("all", false, "Remove all dynamic paths")
	appsUnsetDynamicPathsCmd.Flags().Bool("no-restart", false, "Unset the dynamic paths without restarting the application")
	appsCmd.AddCommand(appsUnsetDynamicPathsCmd)

	appsCmd.AddCommand(appsListDynamicPathsCmd)

	appsSetCompressionCmd.Flags().Bool("no-restart", false, "Set compression without restarting the application")
	appsCmd.AddCommand(appsSetCompressionCmd)

	appsSetCacheHeadersCmd.Flags().Bool("no-restart", false, "Set cache headers without restarting the application")
	appsCmd.AddCommand(appsSetCacheHeadersCmd)

	appsCmd.AddCommand(appsEnableCmd)
	appsCmd.AddCommand(appsDisableCmd)
	appsCmd.AddCommand(appsExposeCmd)
	appsCmd.AddCommand(appsUnexposeCmd)
	rootCmd.AddCommand(appsCmd)
}

func runAppsList(cmd *cobra.Command, args []string) {
	const appsDir = "/var/lib/mitte/apps"
	files, err := os.ReadDir(appsDir)
	if err != nil {
		if os.IsNotExist(err) {
			logger.Info("No applications have been deployed yet.")
			return
		}
		logger.Error("Could not read the application directory", "err", err)
		os.Exit(1)
	}

	if len(files) == 0 {
		logger.Info("No applications found.")
		return
	}

	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		logger.Error("Could not connect to Docker daemon", "err", err)
		os.Exit(1)
	}
	defer cli.Close()

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	defer w.Flush()
	fmt.Fprintln(w, "APP\tSTATUS\tINTERNAL\tCONTAINER\tPORT\tSTORED\tDOMAINS")

	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		appName := strings.TrimSuffix(file.Name(), ".json")

		appState, err := state.Load(appName)
		if err != nil {
			fmt.Fprintf(w, "%s\terror\t\t\t\t\t\n", appName)
			continue
		}

		internalStr := ""
		if appState.Internal {
			internalStr = "yes"
		}

		containerName := appState.ContainerName
		if containerName == "" {
			containerName = strings.ToLower(appName)
		}

		domains := strings.Join(appState.Domains, ", ")
		if domains == "" {
			domains = "-"
		}

		// The live host port is the authoritative value; the stored value is
		// the cached routing port that may have gone stale after a restart.
		var status, livePort string
		if appState.Disabled {
			status = "disabled"
		} else {
			inspect, err := cli.ContainerInspect(context.Background(), containerName)
			if err != nil {
				if errdefs.IsNotFound(err) {
					status = "stopped"
				} else {
					status = "error"
				}
			} else {
				status = inspect.State.Status
				if port, err := deployer.GetContainerHostPort(context.Background(), cli, containerName); err == nil {
					livePort = port
				}
			}
		}

		if livePort == "" {
			livePort = "-"
		}
		stored := appState.HostPort
		if stored == "" {
			stored = "-"
		}
		if livePort != "-" && appState.HostPort != "" && livePort != appState.HostPort {
			stored = appState.HostPort + " (!)"
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", appName, status, internalStr, containerName, livePort, stored, domains)
	}
}

func runAppsCreate(cmd *cobra.Command, args []string) {
	appName := args[0]
	internal, _ := cmd.Flags().GetBool("internal")

	logger.Info(fmt.Sprintf("Creating app '%s'... ", appName))

	// --- 1. Check if app already exists ---
	if state.Exists(appName) {
		logger.Error(fmt.Sprintf("Application '%s' already exists.", appName))
		os.Exit(1)
	}

	app, err := state.Load(appName)
	if err != nil {
		logger.Error("Could not check app state", "err", err)
		os.Exit(1)
	}
	app.Internal = internal
	logger.Info("done.")

	// --- 2. Create app state with a default domain (public apps only) ---
	baseDomain, err := config.GetBaseDomain()
	if err != nil {
		logger.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	var defaultDomain string
	if internal {
		logger.Info("Creating app as internal (no public domain or routes).")
	} else {
		defaultDomain = fmt.Sprintf("%s.%s", appName, baseDomain)
		logger.Info(fmt.Sprintf("Assigning default domain: %s", defaultDomain))
		app.Domains = append(app.Domains, defaultDomain)
	}
	if err = app.Save(); err != nil {
		logger.Error("Could not save app state", "err", err)
		os.Exit(1)
	}

	// --- 3. Pull the placeholder image ---
	logger.Info(fmt.Sprintf("Pulling placeholder image '%s'... ", placeholderImage))
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		logger.Error("Could not connect to Docker", "err", err)
		os.Exit(1)
	}
	defer cli.Close()

	reader, err := cli.ImagePull(context.Background(), placeholderImage, image.PullOptions{})
	if err != nil {
		logger.Error("Could not pull placeholder image", "err", err)
		os.Exit(1)
	}
	io.Copy(io.Discard, reader) // Wait for the pull to complete but discard the noisy output
	reader.Close()
	logger.Info("done.")

	// --- 4. Deploy the placeholder image ---
	logger.Info("Deploying placeholder application...")
	deployResult, err := deployer.Deploy(context.Background(), appName, placeholderImage, []string{}, []string{}, "", []string{}, "")
	if err != nil {
		logger.Error("Could not deploy placeholder", "err", err)
		os.Exit(1)
	}

	// --- 4.5. Save host port to app state ---
	app.HostPort = deployResult.HostPort
	if err = app.Save(); err != nil {
		logger.Warn("Could not save host port", "err", err)
	}

	// --- 5. Route traffic (public apps only) ---
	if internal {
		logger.Info("Skipping public routing for internal app.")
	} else {
		logger.Info("Routing traffic...")
		authEnabled := app.Auth != nil && app.Auth.Enabled
		authPolicy := ""
		if authEnabled {
			authPolicy = app.Auth.Policy
		}
		if err := router.SetAppRoutesWithAuth(appName, app.Domains, deployResult.HostPort, authEnabled, authPolicy, app.StreamPaths, app.DynamicPathsOrDefault(), app.CompressionEnabled(), app.CacheHeadersEnabled()); err != nil {
			logger.Error("Could not update routes", "err", err)
			// Don't exit here, the app is running, just not routable.
		}
	}

	// --- Final Success Message ---
	logger.Info(fmt.Sprintf("Success! Your new application '%s' is ready.", appName))
	if internal {
		logger.Info(fmt.Sprintf("App is internal and reachable on localhost:%s from the host.", deployResult.HostPort))
		logger.Info(fmt.Sprintf("Other mitte containers can reach it via its container name (e.g. %s:<port>).", strings.ToLower(appName)))
	} else {
		logger.Info(fmt.Sprintf("You can view it at: http://%s", defaultDomain))
		logger.Info("To deploy your own code, add the git remote and push:")
		logger.Info(fmt.Sprintf("  git remote add mitte mitte@%s:%s", baseDomain, appName))
		logger.Info("  git push mitte main")
	}
}

func runAppsDestroy(cmd *cobra.Command, args []string) {
	userInput := args[0]
	ctx := context.Background()

	appName, err := state.ResolveAppName(userInput)
	if err != nil {
		logger.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	// Define color functions
	redBold := color.New(color.FgRed, color.Bold)
	greenBold := color.New(color.FgGreen, color.Bold)
	yellowBold := color.New(color.FgYellow, color.Bold)
	whiteBold := color.New(color.FgWhite, color.Bold)
	cyan := color.New(color.FgCyan)
	blue := color.New(color.FgBlue)
	purple := color.New(color.FgMagenta)
	yellow := color.New(color.FgYellow)

	// --- 1. SAFETY: User Confirmation ---
	redBold.Print("⚠️  WARNING: This action is irreversible and will destroy the application '")
	yellowBold.Print(appName)
	redBold.Println("'.")
	redBold.Println("⚠️  This will remove the container, all built images, networking, and the git repository.")
	yellowBold.Print("💀 Please type '")
	whiteBold.Print(appName)
	yellowBold.Print("' to confirm: ")

	reader := bufio.NewReader(os.Stdin)
	confirmation, _ := reader.ReadString('\n')
	confirmation = strings.TrimSpace(confirmation)

	if confirmation != appName {
		redBold.Println("❌ Confirmation failed. Aborting destruction.")
		os.Exit(1)
	}

	fmt.Println()
	redBold.Println("💥 Starting destruction process...")

	// --- 2. Remove Routes ---
	cyan.Println("🔗 Removing network routes...")
	if err := router.SetAppRoutes(appName, []string{}, "", nil); err != nil {
		yellow.Fprintf(os.Stderr, "⚠️  Warning: could not remove Caddy routes: %v\n", err)
	}

	// --- 3. Stop and Remove Container ---
	blue.Println("🐳 Stopping and removing container...")
	app, err := state.Load(appName)
	containerName := ""
	if err == nil && app != nil {
		containerName = app.ContainerName
	}
	if err := deployer.StopAndRemoveContainer(ctx, appName, containerName); err != nil {
		yellow.Fprintf(os.Stderr, "⚠️  Warning: could not stop/remove container: %v\n", err)
	}

	// --- 4. Prune Images ---
	purple.Println("🖼️ Pruning Docker images...")
	if err := deployer.PruneAppImages(ctx, appName); err != nil {
		yellow.Fprintf(os.Stderr, "⚠️  Warning: could not prune images: %v\n", err)
	}

	// --- 5. Delete Git Repository ---
	repoPath := filepath.Join("/var/lib/mitte/repos", appName+".git")
	cyan.Printf("📂 Deleting git repository at %s...\n", repoPath)
	if err := exec.Command("sudo", "rm", "-rf", repoPath).Run(); err != nil {
		yellow.Fprintf(os.Stderr, "⚠️  Warning: could not delete git repository: %v\n", err)
	}

	// --- 6. Delete State File ---
	statePath := filepath.Join("/var/lib/mitte/apps", appName+".json")
	cyan.Printf("🗑️ Deleting state file at %s...\n", statePath)
	if err := exec.Command("sudo", "rm", "-f", statePath).Run(); err != nil {
		yellow.Fprintf(os.Stderr, "⚠️  Warning: could not delete state file: %v\n", err)
	}

	fmt.Println()
	greenBold.Print("✅ Success! Application '")
	whiteBold.Print(appName)
	greenBold.Println("' has been destroyed.")
}

func runAppsBuild(cmd *cobra.Command, args []string) {
	appName := args[0]
	ctx := context.Background()

	logger.Info(fmt.Sprintf("-----> Building app '%s'...", appName))

	// 1. Load app state
	app, err := state.Load(appName)
	if err != nil {
		logger.Error("Could not load app state", "err", err)
		os.Exit(1)
	}
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Enable the app if it was disabled
	if app.Disabled {
		logger.Info("-----> App was disabled, enabling it for deployment...")
		app.Disabled = false
		if err := app.Save(); err != nil {
			logger.Warn("Could not save app state", "err", err)
		}
	}

	// Enable the app if it was disabled
	if app.Disabled {
		logger.Info("-----> App was disabled, enabling it for build...")
		app.Disabled = false
		if err := app.Save(); err != nil {
			logger.Warn("Could not save app state", "err", err)
		}
	}

	// 2. Check if git repo exists
	repoPath := filepath.Join("/var/lib/mitte/repos", appName+".git")
	if _, err := os.Stat(repoPath); os.IsNotExist(err) {
		logger.Error(fmt.Sprintf("Git repository for '%s' does not exist. Please push code first.", appName))
		os.Exit(1)
	}

	// 3. Add the repository to git safe directories to avoid ownership issues
	logger.Info("-----> Configuring git safe directory...")
	safeDirCmd := exec.Command("git", "config", "--global", "--add", "safe.directory", repoPath)
	safeDirOutput, err := safeDirCmd.CombinedOutput()
	if err != nil {
		logger.Warn(fmt.Sprintf("Failed to add safe directory: %v\n%s", err, string(safeDirOutput)))
		// Continue anyway, as this might work on some systems
	}

	// 4. Determine the branch to deploy
	getBranchCmd := exec.Command("sh", "-c", "git for-each-ref --sort=-committerdate refs/heads/ --format='%(refname:short)' | head -n 1")
	getBranchCmd.Dir = repoPath
	branchOutput, err := getBranchCmd.CombinedOutput()
	if err != nil {
		logger.Error(fmt.Sprintf("Failed to determine deployment branch: %v\n%s", err, string(branchOutput)))
		os.Exit(1)
	}
	branchToDeploy := strings.TrimSpace(string(branchOutput))
	if branchToDeploy == "" {
		logger.Error("No branch found to deploy.")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("-----> Using branch '%s'", branchToDeploy))

	// 5. Create temporary build directory
	buildDir, err := os.MkdirTemp("", "mitte-build-"+appName+"-")
	if err != nil {
		logger.Error("Failed to create temporary build directory", "err", err)
		os.Exit(1)
	}
	defer os.RemoveAll(buildDir)

	// 6. Check out the code
	logger.Info("-----> Checking out latest code...")
	archiveCmdString := fmt.Sprintf("git archive %s | tar -x -C %s", branchToDeploy, buildDir)
	archiveCmd := exec.Command("sh", "-c", archiveCmdString)
	archiveCmd.Dir = repoPath
	archiveOutput, err := archiveCmd.CombinedOutput()
	if err != nil {
		logger.Error(fmt.Sprintf("Failed to archive code: %v\n%s", err, string(archiveOutput)))
		os.Exit(1)
	}

	// 7. Build the image
	logger.Info("-----> Building Docker image...")
	imageTag, err := builder.BuildImage(ctx, appName, buildDir, repoPath, branchToDeploy, app.EnvVars)
	if err != nil {
		logger.Error("Build failed", "err", err)
		os.Exit(1)
	}

	// 8. Deploy the new image
	logger.Info("-----> Deploying new image...")
	deployResult, err := deployer.Deploy(ctx, appName, imageTag, app.Volumes, app.Ports, app.ContainerName, app.Command, app.User)
	if err != nil {
		logger.Error("Deployment failed", "err", err)
		os.Exit(1)
	}

	// 9. Save host port to app state
	app.HostPort = deployResult.HostPort
	if err := app.Save(); err != nil {
		logger.Warn("Failed to save host port", "err", err)
	}

	// 10. Update routes
	logger.Info("-----> Updating routes...")
	authEnabled := app.Auth != nil && app.Auth.Enabled
	authPolicy := ""
	if authEnabled {
		authPolicy = app.Auth.Policy
	}
	if err := router.SetAppRoutesWithAuth(appName, app.Domains, deployResult.HostPort, authEnabled, authPolicy, app.StreamPaths, app.DynamicPathsOrDefault(), app.CompressionEnabled(), app.CacheHeadersEnabled()); err != nil {
		logger.Error("Failed to update routes", "err", err)
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Success! App '%s' rebuilt and redeployed.", appName))
	logger.Info(fmt.Sprintf("Container ID: %s", deployResult.ContainerID[:12]))
}

func formatTimeAgo(t time.Time) string {
	d := time.Since(t)
	if d < time.Minute {
		return fmt.Sprintf("%d seconds ago", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

func runAppsSetImage(cmd *cobra.Command, args []string) {
	appName := args[0]
	imageName := args[1]

	// Validate image name format (basic validation)
	if imageName == "" {
		logger.Error("Image name cannot be empty")
		os.Exit(1)
	}

	// Basic validation - should contain at least one slash or be a simple name
	if !strings.Contains(imageName, "/") && !strings.Contains(imageName, ":") {
		// Allow simple names like "nginx" but warn about best practices
		logger.Warn(fmt.Sprintf("Using simple image name '%s'. Consider using a fully qualified name like '%s:latest'", imageName, imageName))
	}

	logger.Info(fmt.Sprintf("Setting image for app '%s' to '%s'... ", appName, imageName))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Set the image
	app.Image = imageName

	// Save the app
	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured to use image '%s'", appName, imageName))
	logger.Info(fmt.Sprintf("To deploy the app, run: mitte apps deploy-image %s", appName))
}

func runAppsSetVolumes(cmd *cobra.Command, args []string) {
	appName := args[0]
	volumeArgs := args[1:]

	noRestart, _ := cmd.Flags().GetBool("no-restart")

	// Validate that we have at least one volume
	if len(volumeArgs) == 0 {
		logger.Error("At least one volume mapping is required")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Setting volumes for app '%s'... ", appName))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Validate and parse volume mappings
	var volumes []string
	for _, volume := range volumeArgs {
		if volume == "" {
			continue // Skip empty volumes
		}

		// Validate volume format (should contain at least one colon)
		if !strings.Contains(volume, ":") {
			logger.Error(fmt.Sprintf("Invalid volume format '%s'. Use format: host:container[:options]", volume))
			logger.Info("Examples: /host/path:/container/path, /host/path:/container/path:ro")
			os.Exit(1)
		}

		// Basic validation - should have 2 or 3 parts when split by colon
		parts := strings.Split(volume, ":")
		if len(parts) < 2 || len(parts) > 3 {
			logger.Error(fmt.Sprintf("Invalid volume format '%s'. Expected 2 or 3 parts separated by ':'", volume))
			os.Exit(1)
		}

		// Check for empty host or container paths
		if parts[0] == "" || parts[1] == "" {
			logger.Error(fmt.Sprintf("Empty host or container path in volume '%s'", volume))
			os.Exit(1)
		}

		volumes = append(volumes, volume)
	}

	// Set the volumes
	app.Volumes = volumes

	// Save the app
	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured with %d volume mount(s)", appName, len(volumes)))
	for i, volume := range volumes {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, volume))
	}

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Volumes updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsUnsetVolumes(cmd *cobra.Command, args []string) {
	if len(args) < 1 {
		cmd.Help()
		os.Exit(1)
	}
	appName := args[0]
	volumeArgs := args[1:]

	removeAll, _ := cmd.Flags().GetBool("all")
	noRestart, _ := cmd.Flags().GetBool("no-restart")

	if len(volumeArgs) == 0 && !removeAll {
		logger.Error("At least one volume mapping is required, or use --all")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Unsetting volumes for app '%s'... ", appName))

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist.", appName))
		os.Exit(1)
	}

	if removeAll {
		app.Volumes = []string{}
	} else {
		var newVolumes []string
		for _, existingVolume := range app.Volumes {
			if slices.Contains(volumeArgs, existingVolume) {
				continue
			}
			newVolumes = append(newVolumes, existingVolume)
		}
		app.Volumes = newVolumes
	}

	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Volumes updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated volumes, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsSetPorts(cmd *cobra.Command, args []string) {
	appName := args[0]
	portArgs := args[1:]

	noRestart, _ := cmd.Flags().GetBool("no-restart")

	// Validate that we have at least one port
	if len(portArgs) == 0 {
		logger.Error("At least one port mapping is required")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Setting ports for app '%s'... ", appName))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Validate and parse port mappings
	var ports []string
	for _, port := range portArgs {
		if port == "" {
			continue // Skip empty ports
		}

		// Validate port format (should contain exactly one colon)
		if !strings.Contains(port, ":") {
			logger.Error(fmt.Sprintf("Invalid port format '%s'. Use format: host:container", port))
			logger.Info("Examples: 8080:80, 9200:9200, 3000:8080")
			os.Exit(1)
		}

		// Basic validation - should have exactly 2 parts when split by colon
		parts := strings.Split(port, ":")
		if len(parts) != 2 {
			logger.Error(fmt.Sprintf("Invalid port format '%s'. Expected exactly 2 parts separated by ':'", port))
			os.Exit(1)
		}

		// Check for empty host or container ports
		if parts[0] == "" || parts[1] == "" {
			logger.Error(fmt.Sprintf("Empty host or container port in mapping '%s'", port))
			os.Exit(1)
		}

		// Basic validation for numeric ports (optional, but helpful)
		// We don't enforce this strictly since Docker allows named ports
		if len(parts[0]) > 0 && len(parts[1]) > 0 {
			// Could add more sophisticated port validation here if needed
		}

		ports = append(ports, port)
	}

	// Set the ports
	app.Ports = ports

	// Save the app
	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured with %d port mapping(s)", appName, len(ports)))
	for i, port := range ports {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, port))
	}

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Ports updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsUnsetPorts(cmd *cobra.Command, args []string) {
	if len(args) < 1 {
		cmd.Help()
		os.Exit(1)
	}
	appName := args[0]
	portArgs := args[1:]

	removeAll, _ := cmd.Flags().GetBool("all")
	noRestart, _ := cmd.Flags().GetBool("no-restart")

	if len(portArgs) == 0 && !removeAll {
		logger.Error("At least one port mapping is required, or use --all")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Unsetting ports for app '%s'... ", appName))

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist.", appName))
		os.Exit(1)
	}

	if removeAll {
		app.Ports = []string{}
	} else {
		var newPorts []string
		for _, existingPort := range app.Ports {
			if slices.Contains(portArgs, existingPort) {
				continue
			}
			newPorts = append(newPorts, existingPort)
		}
		app.Ports = newPorts
	}

	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Ports updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated ports, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsDeployImage(cmd *cobra.Command, args []string) {
	appName := args[0]
	ctx := context.Background()

	logger.Info(fmt.Sprintf("-----> Deploying app '%s' with pre-built image...", appName))

	// 1. Load app state
	app, err := state.Load(appName)
	if err != nil {
		logger.Error("Could not load app state", "err", err)
		os.Exit(1)
	}
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// 2. Check if image is configured
	if app.Image == "" {
		logger.Error(fmt.Sprintf("No image configured for app '%s'. Set an image first with 'mitte apps set-image %s <image>'", appName, appName))
		os.Exit(1)
	}

	// 3. Warn about environment variables for pre-built images
	if len(app.EnvVars) > 0 {
		logger.Warn("Environment variables will be applied at runtime, not during image build.")
		logger.Info("       If your app needs env vars during build, use git push with a Dockerfile instead.")
	}

	// 4. Pull the image if it's not available locally
	logger.Info(fmt.Sprintf("-----> Ensuring image '%s' is available...", app.Image))

	// 3. Pull the image if it's not available locally
	logger.Info(fmt.Sprintf("-----> Ensuring image '%s' is available...", app.Image))
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		logger.Error("Could not connect to Docker daemon", "err", err)
		os.Exit(1)
	}

	// Check if image exists locally
	_, _, err = cli.ImageInspectWithRaw(ctx, app.Image)
	if err != nil {
		// Image doesn't exist locally, pull it
		logger.Info(fmt.Sprintf("-----> Pulling image '%s'...", app.Image))

		// Create auth resolver for private registries
		authResolver := registry.DefaultResolver()

		// Get auth config for this image
		authConfig, err := authResolver.GetAuthConfigForImage(app.Image)
		if err != nil {
			logger.Warn("Could not get registry auth", "err", err)
		}

		pullOpts := image.PullOptions{}

		// If we have auth config, encode it for the pull
		if authConfig != nil && (authConfig.Username != "" || authConfig.Password != "") {
			authHeader, err := registry.EncodeRegistryAuth(authConfig)
			if err == nil {
				pullOpts.RegistryAuth = authHeader
			}
		}

		reader, err := cli.ImagePull(ctx, app.Image, pullOpts)
		if err != nil {
			logger.Error(fmt.Sprintf("Could not pull image '%s'", app.Image), "err", err)
			os.Exit(1)
		}
		io.Copy(io.Discard, reader) // Wait for the pull to complete but discard the noisy output
		reader.Close()
		logger.Info("-----> Image pulled successfully")
	} else {
		logger.Info("-----> Image already available locally")
	}
	cli.Close()

	// 4. Deploy the image
	logger.Info("-----> Deploying container...")
	deployResult, err := deployer.Deploy(ctx, appName, app.Image, app.Volumes, app.Ports, app.ContainerName, app.Command, app.User)
	if err != nil {
		logger.Error("Deployment failed", "err", err)
		os.Exit(1)
	}

	// 4.5. Save host port to app state
	app.HostPort = deployResult.HostPort
	if err := app.Save(); err != nil {
		logger.Warn("Failed to save host port", "err", err)
	}

	// 5. Update routes
	logger.Info("-----> Updating routes...")
	authEnabled := app.Auth != nil && app.Auth.Enabled
	authPolicy := ""
	if authEnabled {
		authPolicy = app.Auth.Policy
	}
	if err := router.SetAppRoutesWithAuth(appName, app.Domains, deployResult.HostPort, authEnabled, authPolicy, app.StreamPaths, app.DynamicPathsOrDefault(), app.CompressionEnabled(), app.CacheHeadersEnabled()); err != nil {
		logger.Error("Failed to update routes", "err", err)
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Success! App '%s' deployed successfully.", appName))
	logger.Info(fmt.Sprintf("Container ID: %s", deployResult.ContainerID[:12]))
	logger.Info(fmt.Sprintf("Host Port: %s", deployResult.HostPort))
	if len(app.Domains) > 0 {
		logger.Info(fmt.Sprintf("URL: http://%s", app.Domains[0]))
	}
}

func runAppsSetBuildpack(cmd *cobra.Command, args []string) {
	appName := args[0]
	buildpackID := args[1]

	// Validate buildpack ID
	if buildpackID == "" {
		logger.Error("Buildpack ID cannot be empty")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Setting buildpack for app '%s' to '%s'... ", appName, buildpackID))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Set the buildpack
	app.Buildpack = buildpackID

	// Save the app
	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured to use buildpack '%s'", appName, buildpackID))
	logger.Info("The next git push will use this buildpack for building.")
}

func runAppsDetectBuildpack(cmd *cobra.Command, args []string) {
	appName := args[0]

	logger.Info(fmt.Sprintf("Detecting buildpack for app '%s'...", appName))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// For detection, we need to check out the latest code
	// This is similar to what we do in git_receive.go

	// Get the repo path
	repoPath := filepath.Join("/var/lib/mitte/repos", appName+".git")

	// Check if repo exists
	if _, err := os.Stat(repoPath); os.IsNotExist(err) {
		logger.Error(fmt.Sprintf("Repository for app '%s' does not exist. Push code first with 'git push mitte main'", appName))
		os.Exit(1)
	}

	// Determine the branch to check
	getBranchCmd := exec.Command("sh", "-c", "git for-each-ref --sort=-committerdate refs/heads/ --format='%(refname:short)' | head -n 1")
	getBranchCmd.Dir = repoPath
	branchOutput, err := getBranchCmd.CombinedOutput()
	if err != nil {
		logger.Error(fmt.Sprintf("Could not determine branch: %v\n%s", err, string(branchOutput)))
		os.Exit(1)
	}
	branchName := strings.TrimSpace(string(branchOutput))

	if branchName == "" {
		logger.Error("No branches found in repository")
		os.Exit(1)
	}

	// Create temporary directory to check out code
	buildDir, err := os.MkdirTemp("", "mitte-detect-"+appName+"-")
	if err != nil {
		logger.Error("Failed to create temporary directory", "err", err)
		os.Exit(1)
	}
	defer os.RemoveAll(buildDir)

	// Archive and extract the code
	archiveCmdString := fmt.Sprintf("git archive %s | tar -x -C %s", branchName, buildDir)
	archiveCmd := exec.Command("sh", "-c", archiveCmdString)
	archiveCmd.Dir = repoPath
	archiveOutput, err := archiveCmd.CombinedOutput()
	if err != nil {
		logger.Error(fmt.Sprintf("Failed to extract code: %v\n%s", err, string(archiveOutput)))
		os.Exit(1)
	}

	// Detect buildpack
	buildpackConfig, err := builder.DetectBuildpack(buildDir)
	if err != nil {
		logger.Error(fmt.Sprintf("No buildpack detected for app '%s'", appName), "err", err)
		logger.Info("To configure a buildpack manually, run:")
		logger.Info(fmt.Sprintf("  mitte apps set-buildpack %s <buildpack-id>", appName))
		logger.Info("Common buildpack IDs:")
		logger.Info("  - paketobuildpacks/nodejs")
		logger.Info("  - paketobuildpacks/python")
		logger.Info("  - paketobuildpacks/go")
		logger.Info("  - paketobuildpacks/java")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Detected buildpack for app '%s': %s", appName, buildpackConfig.BuildpackID))
	logger.Info(fmt.Sprintf("Buildpack URI: %s", buildpackConfig.BuildpackURI))
	logger.Info("To use this buildpack, run:")
	logger.Info(fmt.Sprintf("  mitte apps set-buildpack %s %s", appName, buildpackConfig.BuildpackID))
}

func runAppsSetCommand(cmd *cobra.Command, args []string) {
	appName := args[0]
	commandArgs := args[1:]

	logger.Info(fmt.Sprintf("Setting command for app '%s' to '%s'... ", appName, strings.Join(commandArgs, " ")))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Set the command
	app.Command = commandArgs

	// Save the app
	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured to use command: %s", appName, strings.Join(commandArgs, " ")))
	logger.Info(fmt.Sprintf("To deploy the app, run: mitte apps deploy-image %s", appName))
}

func runAppsSetUser(cmd *cobra.Command, args []string) {
	appName := args[0]
	user := args[1]

	logger.Info(fmt.Sprintf("Setting user for app '%s' to '%s'... ", appName, user))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Set the user
	app.User = user

	// Save the app
	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured to run as user: %s", appName, user))
	logger.Info(fmt.Sprintf("To deploy the app, run: mitte apps deploy-image %s", appName))
}

func runAppsEnable(cmd *cobra.Command, args []string) {
	appName := args[0]
	ctx := context.Background()

	app, err := state.Load(appName)
	if err != nil {
		logger.Error("Could not load app state", "err", err)
		os.Exit(1)
	}

	if !app.Disabled {
		logger.Info(fmt.Sprintf("App '%s' is already enabled.", appName))
		return
	}

	app.Disabled = false
	if err := app.Save(); err != nil {
		logger.Error("Could not save app state", "err", err)
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("App '%s' enabled. Starting deployment...", appName))

	// Determine what to deploy
	imageToDeploy := app.Image
	if imageToDeploy == "" {
		// Try to find the latest built image
		latestImage, err := deployer.GetLatestImageForApp(ctx, appName)
		if err == nil {
			imageToDeploy = latestImage
		} else {
			// Fallback to placeholder if nothing else
			imageToDeploy = placeholderImage
		}
	}

	// Deploy
	deployResult, err := deployer.Deploy(ctx, appName, imageToDeploy, app.Volumes, app.Ports, app.ContainerName, app.Command, app.User)
	if err != nil {
		logger.Error("Deployment failed", "err", err)
		os.Exit(1)
	}

	app.HostPort = deployResult.HostPort
	app.Save()

	// Update routes
	authEnabled := app.Auth != nil && app.Auth.Enabled
	authPolicy := ""
	if authEnabled {
		authPolicy = app.Auth.Policy
	}
	if err := router.SetAppRoutesWithAuth(appName, app.Domains, deployResult.HostPort, authEnabled, authPolicy, app.StreamPaths, app.DynamicPathsOrDefault(), app.CompressionEnabled(), app.CacheHeadersEnabled()); err != nil {
		logger.Error("Failed to update routes", "err", err)
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Success! App '%s' is now enabled and running.", appName))
}

func runAppsDisable(cmd *cobra.Command, args []string) {
	appName := args[0]
	ctx := context.Background()

	app, err := state.Load(appName)
	if err != nil {
		logger.Error("Could not load app state", "err", err)
		os.Exit(1)
	}

	if app.Disabled {
		logger.Info(fmt.Sprintf("App '%s' is already disabled.", appName))
		return
	}

	app.Disabled = true
	if err := app.Save(); err != nil {
		logger.Error("Could not save app state", "err", err)
		os.Exit(1)
	}

	// Stop and remove container
	if err := deployer.StopAndRemoveContainer(ctx, appName, app.ContainerName); err != nil {
		logger.Warn("Could not stop container", "err", err)
	}

	// Remove routes
	if err := router.DeleteRouteFile(appName); err != nil {
		logger.Warn("Could not remove routes", "err", err)
	}

	logger.Info(fmt.Sprintf("Success! App '%s' is now disabled.", appName))
}

func runAppsExpose(cmd *cobra.Command, args []string) {
	appName := args[0]
	ctx := context.Background()

	app, err := state.Load(appName)
	if err != nil {
		logger.Error("Could not load app state", "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 {
		baseDomain, err := config.GetBaseDomain()
		if err != nil {
			logger.Error(fmt.Sprintf("Error: %v", err))
			os.Exit(1)
		}
		defaultDomain := fmt.Sprintf("%s.%s", appName, baseDomain)
		logger.Info(fmt.Sprintf("Assigning default domain: %s", defaultDomain))
		app.Domains = append(app.Domains, defaultDomain)
	}

	if !app.Internal {
		logger.Info(fmt.Sprintf("App '%s' is already exposed.", appName))
		return
	}

	app.Internal = false
	if err := app.Save(); err != nil {
		logger.Error("Could not save app state", "err", err)
		os.Exit(1)
	}

	// Redeploy so ports are bound to 0.0.0.0 instead of 127.0.0.1
	logger.Info("Redeploying app to expose ports on all interfaces...")
	var imageToDeploy string
	if app.Image != "" {
		imageToDeploy = app.Image
	} else {
		latestImage, err := deployer.GetLatestImageForApp(ctx, appName)
		if err == nil {
			imageToDeploy = latestImage
		} else {
			imageToDeploy = placeholderImage
		}
	}

	deployResult, err := deployer.Deploy(ctx, appName, imageToDeploy, app.Volumes, app.Ports, app.ContainerName, app.Command, app.User)
	if err != nil {
		logger.Error("Deployment failed", "err", err)
		os.Exit(1)
	}

	app.HostPort = deployResult.HostPort
	if err := app.Save(); err != nil {
		logger.Warn("Could not save host port", "err", err)
	}

	authEnabled := app.Auth != nil && app.Auth.Enabled
	authPolicy := ""
	if authEnabled {
		authPolicy = app.Auth.Policy
	}
	if err := router.SetAppRoutesWithAuth(appName, app.Domains, deployResult.HostPort, authEnabled, authPolicy, app.StreamPaths, app.DynamicPathsOrDefault(), app.CompressionEnabled(), app.CacheHeadersEnabled()); err != nil {
		logger.Error("Could not update routes", "err", err)
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Success! App '%s' is now exposed at http://%s", appName, app.Domains[0]))
}

func runAppsUnexpose(cmd *cobra.Command, args []string) {
	appName := args[0]
	ctx := context.Background()

	app, err := state.Load(appName)
	if err != nil {
		logger.Error("Could not load app state", "err", err)
		os.Exit(1)
	}

	if app.Internal {
		logger.Info(fmt.Sprintf("App '%s' is already internal.", appName))
		return
	}

	app.Internal = true
	if err := app.Save(); err != nil {
		logger.Error("Could not save app state", "err", err)
		os.Exit(1)
	}

	// Redeploy so ports are bound to 127.0.0.1 instead of 0.0.0.0
	logger.Info("Redeploying app to bind ports to localhost only...")
	var imageToDeploy string
	if app.Image != "" {
		imageToDeploy = app.Image
	} else {
		latestImage, err := deployer.GetLatestImageForApp(ctx, appName)
		if err == nil {
			imageToDeploy = latestImage
		} else {
			imageToDeploy = placeholderImage
		}
	}

	deployResult, err := deployer.Deploy(ctx, appName, imageToDeploy, app.Volumes, app.Ports, app.ContainerName, app.Command, app.User)
	if err != nil {
		logger.Error("Deployment failed", "err", err)
		os.Exit(1)
	}

	app.HostPort = deployResult.HostPort
	if err := app.Save(); err != nil {
		logger.Warn("Could not save host port", "err", err)
	}

	if err := router.DeleteRouteFile(appName); err != nil {
		logger.Warn("Could not remove routes", "err", err)
	}

	logger.Info(fmt.Sprintf("Success! App '%s' is now internal and reachable on localhost:%s from the host.", appName, deployResult.HostPort))
	logger.Info(fmt.Sprintf("Other mitte containers can reach it via its container name (e.g. %s:<port>).", strings.ToLower(appName)))
}

func runAppsListVolumes(cmd *cobra.Command, args []string) {
	appName, err := state.ResolveAppName(args[0])
	if err != nil {
		logger.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Volumes) == 0 {
		logger.Info(fmt.Sprintf("No volumes mounted for app '%s'.", appName))
		return
	}

	logger.Info(fmt.Sprintf("Volume mounts for app '%s':", appName))
	for i, volume := range app.Volumes {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, volume))
	}
}

func runAppsListPorts(cmd *cobra.Command, args []string) {
	appName, err := state.ResolveAppName(args[0])
	if err != nil {
		logger.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Ports) == 0 {
		logger.Info(fmt.Sprintf("No port mappings for app '%s'.", appName))
		return
	}

	logger.Info(fmt.Sprintf("Port mappings for app '%s':", appName))
	for i, port := range app.Ports {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, port))
	}
}

func runAppsSetStreamPaths(cmd *cobra.Command, args []string) {
	appName := args[0]
	pathArgs := args[1:]

	noRestart, _ := cmd.Flags().GetBool("no-restart")

	// Validate that we have at least one path
	if len(pathArgs) == 0 {
		logger.Error("At least one stream path is required")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Setting stream paths for app '%s'... ", appName))

	// Load the app
	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	// Check if app exists (has domains)
	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	// Validate each path
	var paths []string
	for _, p := range pathArgs {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "*") {
			logger.Error(fmt.Sprintf("Invalid stream path '%s'. Paths must start with '/' or '*'.", p))
			logger.Info("Examples: /sse/*, /events, *.sse")
			os.Exit(1)
		}
		paths = append(paths, p)
	}

	// Set the stream paths
	app.StreamPaths = paths

	// Save the app
	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured with %d stream path(s)", appName, len(paths)))
	for i, p := range paths {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, p))
	}

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Stream paths updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated stream paths, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsUnsetStreamPaths(cmd *cobra.Command, args []string) {
	if len(args) < 1 {
		cmd.Help()
		os.Exit(1)
	}
	appName := args[0]
	pathArgs := args[1:]

	removeAll, _ := cmd.Flags().GetBool("all")
	noRestart, _ := cmd.Flags().GetBool("no-restart")

	if len(pathArgs) == 0 && !removeAll {
		logger.Error("At least one stream path is required, or use --all")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Unsetting stream paths for app '%s'... ", appName))

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist.", appName))
		os.Exit(1)
	}

	if removeAll {
		app.StreamPaths = []string{}
	} else {
		var newPaths []string
		for _, existingPath := range app.StreamPaths {
			if slices.Contains(pathArgs, existingPath) {
				continue
			}
			newPaths = append(newPaths, existingPath)
		}
		app.StreamPaths = newPaths
	}

	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Stream paths updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated stream paths, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsListStreamPaths(cmd *cobra.Command, args []string) {
	appName, err := state.ResolveAppName(args[0])
	if err != nil {
		logger.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.StreamPaths) == 0 {
		logger.Info(fmt.Sprintf("No stream paths for app '%s'.", appName))
		return
	}

	logger.Info(fmt.Sprintf("Stream paths for app '%s':", appName))
	for i, p := range app.StreamPaths {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, p))
	}
}

func runAppsSetDynamicPaths(cmd *cobra.Command, args []string) {
	appName := args[0]
	pathArgs := args[1:]

	noRestart, _ := cmd.Flags().GetBool("no-restart")

	if len(pathArgs) == 0 {
		logger.Error("At least one dynamic path is required")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Setting dynamic paths for app '%s'... ", appName))

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist. Create it first with 'mitte apps create %s'", appName, appName))
		os.Exit(1)
	}

	var paths []string
	for _, p := range pathArgs {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "*") {
			logger.Error(fmt.Sprintf("Invalid dynamic path '%s'. Paths must start with '/' or '*'.", p))
			logger.Info("Examples: /cart*, /checkout*, /api/*")
			os.Exit(1)
		}
		paths = append(paths, p)
	}

	app.DynamicPaths = paths

	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	logger.Info(fmt.Sprintf("Success! App '%s' is now configured with %d dynamic path(s)", appName, len(paths)))
	for i, p := range paths {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, p))
	}

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Dynamic paths updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated dynamic paths, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsUnsetDynamicPaths(cmd *cobra.Command, args []string) {
	if len(args) < 1 {
		cmd.Help()
		os.Exit(1)
	}
	appName := args[0]
	pathArgs := args[1:]

	removeAll, _ := cmd.Flags().GetBool("all")
	noRestart, _ := cmd.Flags().GetBool("no-restart")

	if len(pathArgs) == 0 && !removeAll {
		logger.Error("At least one dynamic path is required, or use --all")
		os.Exit(1)
	}

	logger.Info(fmt.Sprintf("Unsetting dynamic paths for app '%s'... ", appName))

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist.", appName))
		os.Exit(1)
	}

	if removeAll {
		app.DynamicPaths = []string{}
	} else {
		var newPaths []string
		for _, existingPath := range app.DynamicPaths {
			if slices.Contains(pathArgs, existingPath) {
				continue
			}
			newPaths = append(newPaths, existingPath)
		}
		app.DynamicPaths = newPaths
	}

	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Dynamic paths updated for '%s'. The application is now restarting.", appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated dynamic paths, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsListDynamicPaths(cmd *cobra.Command, args []string) {
	appName, err := state.ResolveAppName(args[0])
	if err != nil {
		logger.Error(fmt.Sprintf("Error: %v", err))
		os.Exit(1)
	}

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	paths := app.DynamicPathsOrDefault()
	isDefault := len(app.DynamicPaths) == 0

	if len(paths) == 0 {
		logger.Info(fmt.Sprintf("No dynamic paths for app '%s'.", appName))
		return
	}

	if isDefault {
		logger.Info(fmt.Sprintf("Dynamic paths for app '%s' (using defaults):", appName))
	} else {
		logger.Info(fmt.Sprintf("Dynamic paths for app '%s':", appName))
	}
	for i, p := range paths {
		logger.Info(fmt.Sprintf("  %d. %s", i+1, p))
	}
}

func runAppsSetCompression(cmd *cobra.Command, args []string) {
	appName := args[0]
	value := strings.ToLower(strings.TrimSpace(args[1]))

	enable := false
	switch value {
	case "on", "true", "enable", "enabled", "yes", "1":
		enable = true
	case "off", "false", "disable", "disabled", "no", "0":
		enable = false
	default:
		logger.Error(fmt.Sprintf("Invalid value '%s'. Use 'on' or 'off'.", value))
		os.Exit(1)
	}

	noRestart, _ := cmd.Flags().GetBool("no-restart")

	logger.Info(fmt.Sprintf("Setting compression for app '%s' to %s...", appName, map[bool]string{true: "on", false: "off"}[enable]))

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist.", appName))
		os.Exit(1)
	}

	app.Compression = &enable

	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Compression %s for '%s'. The application is now restarting.", map[bool]string{true: "enabled", false: "disabled"}[enable], appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated compression setting, run: mitte apps deploy-image %s", appName))
	}
}

func runAppsSetCacheHeaders(cmd *cobra.Command, args []string) {
	appName := args[0]
	value := strings.ToLower(strings.TrimSpace(args[1]))

	enable := false
	switch value {
	case "on", "true", "enable", "enabled", "yes", "1":
		enable = true
	case "off", "false", "disable", "disabled", "no", "0":
		enable = false
	default:
		logger.Error(fmt.Sprintf("Invalid value '%s'. Use 'on' or 'off'.", value))
		os.Exit(1)
	}

	noRestart, _ := cmd.Flags().GetBool("no-restart")

	logger.Info(fmt.Sprintf("Setting cache headers for app '%s' to %s...", appName, map[bool]string{true: "on", false: "off"}[enable]))

	app, err := state.Load(appName)
	if err != nil {
		logger.Error(fmt.Sprintf("Could not load app '%s'", appName), "err", err)
		os.Exit(1)
	}

	if len(app.Domains) == 0 && !app.Internal {
		logger.Error(fmt.Sprintf("App '%s' does not exist.", appName))
		os.Exit(1)
	}

	app.CacheHeaders = &enable

	if err := app.Save(); err != nil {
		logger.Error("Could not save app configuration", "err", err)
		os.Exit(1)
	}

	logger.Info("done.")

	if !noRestart {
		logger.Info("Redeploying application to apply changes...")
		if err := actions.RestartApp(appName); err != nil {
			logger.Error("Error redeploying application", "err", err)
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Cache headers %s for '%s'. The application is now restarting.", map[bool]string{true: "enabled", false: "disabled"}[enable], appName))
	} else {
		logger.Info(fmt.Sprintf("To deploy the app with the updated cache headers setting, run: mitte apps deploy-image %s", appName))
	}
}
