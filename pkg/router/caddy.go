package router

import (
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mitte-sh/mitte/pkg/config"
	"github.com/mitte-sh/mitte/pkg/logger"
)

const caddyAdminAPI = "http://localhost:2019"

// CaddyServerConfig maps to a server object in Caddy's config.
// We use pointers and `omitempty` so we can differentiate between a field
// being empty and not existing in the original JSON.
type CaddyServerConfig struct {
	Listen         []string        `json:"listen,omitempty"`
	AutomaticHTTPS *AutomaticHTTPS `json:"automatic_https,omitempty"`
	// We don't need to parse routes for this operation, so we can leave it generic.
	Routes []any `json:"routes,omitempty"`
}

// AutomaticHTTPS maps to the automatic_https object.
type AutomaticHTTPS struct {
	Automate []string `json:"automate,omitempty"`
}

const caddyServerName = "mitte"

const caddyfileDir = "/etc/caddy/Caddyfile.d"

// CreateRouteFile creates a new Caddyfile in the Caddyfile.d directory
// to route traffic for a given app, and then reloads Caddy.
func CreateRouteFile(appName, hostPort string) error {
	baseDomain, err := config.GetBaseDomain()
	if err != nil {
		return err
	}
	appURL := fmt.Sprintf("%s.%s", appName, baseDomain)
	logger.Info(fmt.Sprintf("Creating Caddy route file for %s -> localhost:%s", appURL, hostPort))

	// Ensure the directory for Caddyfiles exists using sudo.
	if err := exec.Command("sudo", "mkdir", "-p", caddyfileDir).Run(); err != nil {
		return fmt.Errorf("failed to create caddyfile directory with sudo: %w", err)
	}

	filePath := filepath.Join(caddyfileDir, fmt.Sprintf("%s.caddyfile", appName))
	content := fmt.Sprintf("%s {\n\treverse_proxy localhost:%s\n}", appURL, hostPort)

	// Write the file using sudo and tee.
	cmd := exec.Command("sudo", "tee", filePath)
	cmd.Stdin = strings.NewReader(content)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to write route file %s with sudo: %w", filePath, err)
	}
	logger.Info(fmt.Sprintf("Route file %s created successfully.", filePath))

	// Reload Caddy to apply changes
	return reloadCaddy()
}

// reloadCaddy reloads the Caddy configuration using systemctl.
func reloadCaddy() error {
	logger.Info("Reloading Caddy configuration...")
	cmd := exec.Command("sudo", "systemctl", "reload", "caddy")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to reload caddy: %w\nOutput: %s", err, string(output))
	}
	logger.Info("Caddy reloaded successfully.")
	return nil
}

// SetAppRoutes creates, updates, or deletes the Caddyfile for an app
// to ensure its configuration matches the provided list of domains.
func SetAppRoutes(appName string, domains []string, hostPort string, streamPaths []string) error {
	return SetAppRoutesWithAuth(appName, domains, hostPort, false, "", streamPaths, true, true)
}

// SetAppRoutesWithAuth creates, updates, or deletes the Caddyfile for an app.
// When authEnabled is true, a forward_auth block is added to protect the app.
// streamPaths are path matchers (e.g. "/sse/*") that require streaming and
// get a dedicated reverse_proxy with flush_interval -1 so SSE is not buffered.
// compress controls response compression (zstd + gzip); cacheHeaders controls
// static asset caching headers.
func SetAppRoutesWithAuth(appName string, domains []string, hostPort string, authEnabled bool, authPolicy string, streamPaths []string, compress bool, cacheHeaders bool) error {
	// If an app has no domains, its config file should be removed.
	if len(domains) == 0 {
		logger.Info(fmt.Sprintf("No domains for '%s'. Removing Caddy route file.", appName))
		return DeleteRouteFile(appName) // DeleteRouteFile already reloads Caddy
	}

	logger.Info(fmt.Sprintf("Setting Caddy routes for %s: %v -> localhost:%s", appName, domains, hostPort))

	// Ensure the directory for Caddyfiles exists.
	if err := exec.Command("sudo", "mkdir", "-p", caddyfileDir).Run(); err != nil {
		return fmt.Errorf("failed to create caddyfile directory with sudo: %w", err)
	}

	filePath := filepath.Join(caddyfileDir, fmt.Sprintf("%s.caddyfile", appName))

	// Join all domains with a space for the Caddyfile header.
	domainHeader := strings.Join(domains, " ")
	content := buildAppCaddyfile(domainHeader, hostPort, authEnabled, authPolicy, streamPaths, compress, cacheHeaders)

	// Write/overwrite the file using sudo and tee.
	cmd := exec.Command("sudo", "tee", filePath)
	cmd.Stdin = strings.NewReader(content)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to write route file %s with sudo: %w", filePath, err)
	}
	logger.Info(fmt.Sprintf("Route file %s set successfully.", filePath))

	// Reload Caddy to apply changes.
	return reloadCaddy()
}

// buildAppCaddyfile generates the Caddyfile content for an app.
// The authPolicy is not used here because Authelia enforces the policy
// per-domain via its ACL rules in configuration.yml.
// streamPaths are emitted as a named matcher with a streaming reverse_proxy
// (flush_interval -1) so that SSE responses are flushed immediately.
// compress enables zstd+gzip response compression; cacheHeaders enables
// long-lived caching for immutable hashed assets.
func buildAppCaddyfile(domainHeader, hostPort string, authEnabled bool, authPolicy string, streamPaths []string, compress bool, cacheHeaders bool) string {
	var b strings.Builder

	b.WriteString(domainHeader)
	b.WriteString(" {\n")

	if authEnabled {
		b.WriteString("\tforward_auth localhost:9091 {\n")
		b.WriteString("\t\turi /api/authz/forward-auth\n")
		b.WriteString("\t\tcopy_headers Remote-User Remote-Groups Remote-Name Remote-Email\n")
		b.WriteString("\t}\n")
	}

	if compress {
		// Already-compressed formats gain nothing from re-compression, so skip
		// them to avoid wasting CPU on the hot path.
		b.WriteString("\t@compressed {\n")
		b.WriteString("\t\tpath *.jpg *.jpeg *.png *.webp *.gif *.avif *.ico *.woff *.woff2 *.ttf *.otf *.zip *.gz *.br *.zst *.mp3 *.mp4 *.webm *.pdf\n")
		b.WriteString("\t}\n")
		b.WriteString("\tencode zstd gzip {\n")
		b.WriteString("\t\tmatch <not @compressed>\n")
		b.WriteString("\t}\n")
	}

	if cacheHeaders {
		// Hashed/immutable assets can be cached aggressively; revalidating
		// assets use a short cache with must-revalidate to stay correct.
		// Streaming paths are excluded so SSE responses are never cached by
		// clients or intermediaries.
		b.WriteString("\t@immutable {\n")
		b.WriteString("\t\tpath_regexp \\.(\\w{8,}\\.)?(js|css|woff2?|ttf|otf|png|jpe?g|webp|avif|gif|svg|ico|mp4|webm)$\n")
		b.WriteString("\t}\n")
		b.WriteString("\theader @immutable Cache-Control \"public, max-age=31536000, immutable\"\n")
		if len(streamPaths) > 0 {
			b.WriteString("\t@sse_cache {\n")
			for _, p := range streamPaths {
				b.WriteString(fmt.Sprintf("\t\tpath %s\n", p))
			}
			b.WriteString("\t}\n")
			b.WriteString("\theader <not @sse_cache> Cache-Control \"public, max-age=3600, must-revalidate\"\n")
		} else {
			b.WriteString("\theader Cache-Control \"public, max-age=3600, must-revalidate\"\n")
		}
	}

	if len(streamPaths) > 0 {
		b.WriteString("\t@sse {\n")
		for _, p := range streamPaths {
			b.WriteString(fmt.Sprintf("\t\tpath %s\n", p))
		}
		b.WriteString("\t}\n")
		b.WriteString(fmt.Sprintf("\treverse_proxy @sse localhost:%s {\n", hostPort))
		b.WriteString("\t\tflush_interval -1\n")
		b.WriteString("\t}\n")
	}

	b.WriteString(fmt.Sprintf("\treverse_proxy localhost:%s\n", hostPort))
	b.WriteString("}")

	return b.String()
}

// DeleteRouteFile removes a Caddyfile for a given app and reloads Caddy.
func DeleteRouteFile(appName string) error {
	logger.Info(fmt.Sprintf("Deleting Caddy route file for %s", appName))
	filePath := filepath.Join(caddyfileDir, fmt.Sprintf("%s.caddyfile", appName))

	// Use `rm -f` to avoid an error if the file doesn't exist.
	cmd := exec.Command("sudo", "rm", "-f", filePath)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to delete route file %s with sudo: %w\nOutput: %s", filePath, err, string(output))
	}
	logger.Info(fmt.Sprintf("Route file %s deleted successfully.", filePath))

	// Reload Caddy to apply changes
	return reloadCaddy()
}

// RouteExistsFile checks if a Caddyfile for a given app exists.
func RouteExistsFile(appName string) (bool, error) {
	filePath := filepath.Join(caddyfileDir, fmt.Sprintf("%s.caddyfile", appName))
	cmd := exec.Command("sudo", "stat", filePath)

	// We don't care about the output, just the exit code. Discard it.
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	err := cmd.Run()
	if err == nil {
		// Exit code 0: success, file exists.
		return true, nil
	}

	if exitErr, ok := err.(*exec.ExitError); ok {
		// `stat` command returns exit code 1 if the file does not exist.
		if exitErr.ExitCode() == 1 {
			return false, nil // File does not exist, which is not an application error.
		}
	}

	// For any other error (e.g., sudo permission denied, command not found)
	// or an unexpected exit code, we return the error.
	return false, fmt.Errorf("error checking route file %s with sudo: %w", filePath, err)
}

// CreateAuthPortalRoute creates a Caddyfile for the auth login portal.
// This routes auth.example.com to the Authelia container.
func CreateAuthPortalRoute(baseDomain string) error {
	authDomain := fmt.Sprintf("auth.%s", baseDomain)
	logger.Info(fmt.Sprintf("Creating auth portal route for %s", authDomain))

	if err := exec.Command("sudo", "mkdir", "-p", caddyfileDir).Run(); err != nil {
		return fmt.Errorf("failed to create caddyfile directory with sudo: %w", err)
	}

	filePath := filepath.Join(caddyfileDir, "mitte-auth.caddyfile")
	content := fmt.Sprintf("%s {\n\treverse_proxy localhost:9091\n}", authDomain)

	cmd := exec.Command("sudo", "tee", filePath)
	cmd.Stdin = strings.NewReader(content)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to write auth portal route file: %w", err)
	}
	logger.Info(fmt.Sprintf("Auth portal route file %s created successfully.", filePath))

	return reloadCaddy()
}

// DeleteAuthPortalRoute removes the auth login portal Caddyfile.
func DeleteAuthPortalRoute() error {
	logger.Info("Deleting auth portal route file")
	filePath := filepath.Join(caddyfileDir, "mitte-auth.caddyfile")

	cmd := exec.Command("sudo", "rm", "-f", filePath)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to delete auth portal route file: %w\nOutput: %s", err, string(output))
	}
	logger.Info("Auth portal route file deleted successfully.")

	return reloadCaddy()
}
