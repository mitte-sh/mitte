package deployer

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/go-connections/nat"

	"github.com/mitte-sh/mitte/pkg/logger"
	"github.com/mitte-sh/mitte/pkg/state"
)

// DeployResult holds information about a deployed container.
type DeployResult struct {
	ContainerID string
	HostPort    string
}

// Docker labels attached to every app container so the watcher and
// reconciliation logic can reliably map a container back to its app without
// guessing from the container name.
const (
	labelApp     = "com.mitte.app"
	labelDomains = "com.mitte.domains"
)

// Deploy creates and starts a new container for the given app and image.
// It also stops and removes any previous container for that app.
// It returns the new container's ID and its published host port.
func Deploy(ctx context.Context, appName, imageTag string, volumes []string, ports []string, containerName string, command []string, user string) (*DeployResult, error) {
	logger.Info("Starting deployment...")
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("failed to create docker client: %w", err)
	}
	defer cli.Close()

	appState, err := state.Load(appName)
	if err != nil {
		return nil, fmt.Errorf("no se pudo cargar el estado para la app %s: %w", appName, err)
	}

	// Internal apps are not exposed to the internet. Bind their ports to the
	// loopback interface so only local processes (and other mitte apps via the
	// host) can reach them.
	hostIP := "0.0.0.0"
	if appState.Internal {
		hostIP = "127.0.0.1"
		logger.Info("App is configured as internal; binding ports to 127.0.0.1")
	}

	// Use custom container name if provided, otherwise use app name
	actualContainerName := containerName
	if actualContainerName == "" {
		actualContainerName = strings.ToLower(appName)
	}

	// --- 1. Stop and remove any existing container for this app ---
	logger.Info(fmt.Sprintf("Checking for existing container '%s' to stop...", actualContainerName))
	// We ignore the error here because the container might not exist on the first deploy.
	_ = cli.ContainerStop(ctx, actualContainerName, container.StopOptions{})
	_ = cli.ContainerRemove(ctx, actualContainerName, container.RemoveOptions{Force: true})

	envVars := []string{}
	for key, value := range appState.EnvVars {
		envVars = append(envVars, fmt.Sprintf("%s=%s", key, value))
	}

	// --- 1.5. Parse volume bindings ---
	var binds []string
	for _, volume := range volumes {
		if volume != "" {
			// Support formats: "host:container" or "host:container:options"
			parts := strings.Split(volume, ":")
			if len(parts) >= 2 {
				// Expand environment variables in host path
				hostPath := os.ExpandEnv(parts[0])
				containerPath := parts[1]

				if len(parts) == 2 {
					// Format: host:container
					binds = append(binds, fmt.Sprintf("%s:%s", hostPath, containerPath))
				} else if len(parts) == 3 {
					// Format: host:container:options
					options := parts[2]
					binds = append(binds, fmt.Sprintf("%s:%s:%s", hostPath, containerPath, options))
				}
			}
		}
	}

	// --- 1.6. Parse port bindings ---
	portBindings := make(nat.PortMap)

	// First, handle explicitly configured ports
	for _, port := range ports {
		if port != "" {
			// Support format: "host:container" (e.g., "9200:9200")
			parts := strings.Split(port, ":")
			if len(parts) == 2 {
				hostPort := parts[0]
				containerPort := parts[1]

				// Create the container port with /tcp suffix
				containerPortWithProto := nat.Port(containerPort + "/tcp")

				// Add to port bindings
				portBindings[containerPortWithProto] = []nat.PortBinding{
					{
						HostIP:   hostIP,
						HostPort: hostPort,
					},
				}
			}
		}
	}

	// If no custom ports are configured, automatically bind exposed ports
	if len(portBindings) == 0 {
		exposedPorts, err := getExposedPorts(ctx, cli, imageTag)
		if err != nil {
			logger.Warn("Could not inspect image ports", "err", err)
		}

		// If no ports are exposed, default to 8080 for CNB/web applications
		if len(exposedPorts) == 0 {
			logger.Info("No exposed ports found, defaulting to port 8080 for web applications")
			defaultPort, _ := nat.NewPort("tcp", "8080")
			exposedPorts = []nat.Port{defaultPort}
		}

		if len(exposedPorts) > 0 {
			logger.Info(fmt.Sprintf("Auto-binding exposed ports: %v", exposedPorts))

			// Try to use previously assigned port if available
			usePreviousPort := false
			previousPort := ""

			// Load app state to check for previous port
			appState, err := state.Load(appName)
			if err == nil && appState.HostPort != "" {
				previousPort = appState.HostPort
				usePreviousPort = true
				logger.Info(fmt.Sprintf("Found previous port: %s", previousPort))
			}

			for i, port := range exposedPorts {
				// For the first exposed port, try to use previous port if available
				if i == 0 && usePreviousPort {
					portBindings[port] = []nat.PortBinding{
						{
							HostIP:   hostIP,
							HostPort: previousPort,
						},
					}
					logger.Info(fmt.Sprintf("Using previous port %s for %s", previousPort, port))
				} else {
					// Bind to a random host port (empty HostPort means random)
					portBindings[port] = []nat.PortBinding{
						{
							HostIP:   hostIP,
							HostPort: "", // Random port
						},
					}
				}
			}
		}
	}

	// --- 2. Create the new container ---
	logger.Info(fmt.Sprintf("Creating new container from image %s", imageTag))
	containerConfig := &container.Config{
		Image: imageTag,
		Env:   envVars,
		Cmd:   command,
		User:  user,
		Labels: map[string]string{
			labelApp:     appName,
			labelDomains: strings.Join(appState.Domains, ","),
		},
	}

	hostConfig := &container.HostConfig{
		PortBindings:  portBindings,
		RestartPolicy: container.RestartPolicy{Name: "always"},
		Binds:         binds,
	}

	networkingConfig := &network.NetworkingConfig{
		EndpointsConfig: map[string]*network.EndpointSettings{
			"mitte": {},
		},
	}

	createResp, err := cli.ContainerCreate(ctx, containerConfig, hostConfig, networkingConfig, nil, actualContainerName)
	if err != nil {
		return nil, fmt.Errorf("failed to create container: %w", err)
	}

	cli, err = client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())

	// --- 3. Start the container ---
	logger.Info(fmt.Sprintf("Starting container %s", createResp.ID[:12]))
	if err = cli.ContainerStart(ctx, createResp.ID, container.StartOptions{}); err != nil {
		// If the error is due to port already allocated, retry with a random port
		if isPortAllocatedError(err) {
			logger.Info("Previous port is already in use, retrying with a random port...")

			// Remove the failed container
			_ = cli.ContainerRemove(ctx, createResp.ID, container.RemoveOptions{Force: true})

			// Reset port bindings to use random ports
			for port := range portBindings {
				portBindings[port] = []nat.PortBinding{
					{
						HostIP:   hostIP,
						HostPort: "",
					},
				}
			}
			hostConfig.PortBindings = portBindings

			// Recreate and start
			createResp, err = cli.ContainerCreate(ctx, containerConfig, hostConfig, networkingConfig, nil, actualContainerName)
			if err != nil {
				return nil, fmt.Errorf("failed to create container on retry: %w", err)
			}

			logger.Info(fmt.Sprintf("Starting container %s", createResp.ID[:12]))
			if err = cli.ContainerStart(ctx, createResp.ID, container.StartOptions{}); err != nil {
				return nil, fmt.Errorf("failed to start container: %w", err)
			}
		} else {
			return nil, fmt.Errorf("failed to start container: %w", err)
		}
	}

	// --- 4. Get the host port using our helper function ---
	hostPort, err := GetContainerHostPort(ctx, cli, createResp.ID)
	if err != nil {
		return nil, err
	}
	logger.Info(fmt.Sprintf("Container is running. First mapped port: %s", hostPort))

	return &DeployResult{
		ContainerID: createResp.ID,
		HostPort:    hostPort,
	}, nil
}

// GetContainerHostPort inspects a running container and returns the host port
// that is mapped to the specified internal container port (e.g., "80/tcp").
// GetContainerHostPort inspects a running container and returns the host port
// that should be used for routing. For containers that publish more than one
// port (e.g. SSH + HTTP), it deterministically prefers well-known web ports so
// the Caddy route never ends up pointing at a non-HTTP service.
func GetContainerHostPort(ctx context.Context, cli *client.Client, containerIDOrName string) (string, error) {
	inspectResp, err := cli.ContainerInspect(ctx, containerIDOrName)
	if err != nil {
		return "", fmt.Errorf("failed to inspect container '%s': %w", containerIDOrName, err)
	}

	// Gather every published host port together with its container port. Map
	// iteration order is random, so collect first and sort deterministically.
	ports := make(map[int]string)
	for containerPort, bindings := range inspectResp.NetworkSettings.Ports {
		if len(bindings) > 0 && bindings[0].HostPort != "" {
			ports[containerPort.Int()] = bindings[0].HostPort
		}
	}

	hostPort, ok := pickHostPort(ports)
	if !ok {
		return "", fmt.Errorf("container '%s' is running, but no exposed ports were found to be mapped to the host", containerIDOrName)
	}
	return hostPort, nil
}

// pickHostPort chooses a host port for routing from a map of container ports to
// host ports. Web ports are preferred, then the lowest container port, so the
// selection is deterministic regardless of map iteration order.
func pickHostPort(ports map[int]string) (string, bool) {
	if len(ports) == 0 {
		return "", false
	}

	keys := make([]int, 0, len(ports))
	for p := range ports {
		keys = append(keys, p)
	}

	sort.Slice(keys, func(i, j int) bool {
		iWeb := isWebPort(keys[i])
		jWeb := isWebPort(keys[j])
		if iWeb != jWeb {
			return iWeb
		}
		return keys[i] < keys[j]
	})

	return ports[keys[0]], true
}

// isWebPort reports whether a container port is a well-known HTTP/HTTPS port.
func isWebPort(port int) bool {
	switch port {
	case 80, 443, 8000, 8080, 8081, 3000, 4000, 5000, 9000:
		return true
	default:
		return false
	}
}

// isPortAllocatedError checks if an error is due to a port already being allocated
func isPortAllocatedError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "port is already allocated")
}

// getExposedPorts inspects a Docker image and returns its exposed ports
func getExposedPorts(ctx context.Context, cli *client.Client, imageName string) ([]nat.Port, error) {
	inspect, _, err := cli.ImageInspectWithRaw(ctx, imageName)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect image %s: %w", imageName, err)
	}

	var exposedPorts []nat.Port
	for portStr := range inspect.Config.ExposedPorts {
		port, err := nat.NewPort("tcp", strings.TrimSuffix(portStr, "/tcp"))
		if err != nil {
			continue // Skip invalid ports
		}
		exposedPorts = append(exposedPorts, port)
	}

	return exposedPorts, nil
}

// GetLatestImageForApp finds the most recently built Docker image for a given app.
func GetLatestImageForApp(ctx context.Context, appName string) (string, error) {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return "", fmt.Errorf("failed to create docker client: %w", err)
	}
	defer cli.Close()

	// The filter argument tells the Docker daemon to only return images
	// with a tag that matches the app's name (e.g., "my-app:*").
	filterArgs := filters.NewArgs()
	filterArgs.Add("reference", fmt.Sprintf("%s:*", appName))

	images, err := cli.ImageList(ctx, image.ListOptions{Filters: filterArgs})
	if err != nil {
		return "", fmt.Errorf("failed to list images for app '%s': %w", appName, err)
	}

	if len(images) == 0 {
		return "", fmt.Errorf("no images found matching app name '%s'", appName)
	}

	// We assume the first image in the list is the most recent one.
	// The RepoTags field can contain multiple tags; we use the first one.
	if len(images[0].RepoTags) == 0 {
		return "", fmt.Errorf("image %s has no tags", images[0].ID)
	}
	latestImageTag := images[0].RepoTags[0]

	return latestImageTag, nil
}

// StopAndRemoveContainer forcefully stops and removes a container by name.
// It does not return an error if the container does not exist.
func StopAndRemoveContainer(ctx context.Context, appName string, containerName string) error {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return fmt.Errorf("failed to create docker client: %w", err)
	}
	defer cli.Close()

	// Use custom container name if provided, otherwise use app name
	actualContainerName := containerName
	if actualContainerName == "" {
		actualContainerName = strings.ToLower(appName)
	}
	logger.Info(fmt.Sprintf("Stopping and removing container '%s'...", actualContainerName))

	// We don't care about errors here, as the container might already be gone.
	_ = cli.ContainerStop(ctx, actualContainerName, container.StopOptions{})
	_ = cli.ContainerRemove(ctx, actualContainerName, container.RemoveOptions{Force: true})

	logger.Info("Container stopped and removed.")
	return nil
}

// PruneAppImages removes all Docker images associated with a given application.
func PruneAppImages(ctx context.Context, appName string) error {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return fmt.Errorf("failed to create docker client: %w", err)
	}
	defer cli.Close()

	logger.Info(fmt.Sprintf("Pruning images for app '%s'...", appName))

	// Create a filter to find all images with a tag like "appname:*"
	filterArgs := filters.NewArgs()
	filterArgs.Add("reference", fmt.Sprintf("%s:*", appName))

	images, err := cli.ImageList(ctx, image.ListOptions{Filters: filterArgs})
	if err != nil {
		return fmt.Errorf("failed to list images for pruning: %w", err)
	}

	if len(images) == 0 {
		logger.Info("No images to prune.")
		return nil
	}

	for _, img := range images {
		logger.Info(fmt.Sprintf("       - Removing image %s", img.ID[:12]))
		// We don't stop on the first error, try to delete as many as possible.
		_, err := cli.ImageRemove(ctx, img.ID, image.RemoveOptions{Force: true})
		if err != nil {
			logger.Warn("could not remove image", "image", img.ID[:12], "err", err)
		}
	}

	logger.Info("Image pruning complete.")
	return nil
}
