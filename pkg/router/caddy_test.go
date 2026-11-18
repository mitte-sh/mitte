package router

import (
	"strings"
	"testing"
)

func TestBuildAppCaddyfileCompression(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", nil, true, false)

	if !strings.Contains(content, "encode @compressible zstd gzip") {
		t.Errorf("expected encode @compressible zstd gzip directive, got:\n%s", content)
	}
	if !strings.Contains(content, "@compressible") {
		t.Errorf("expected @compressible matcher, got:\n%s", content)
	}
	if strings.Contains(content, "Cache-Control") {
		t.Errorf("did not expect cache headers when cacheHeaders is false, got:\n%s", content)
	}
}

func TestBuildAppCaddyfileNoCompression(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", nil, false, true)

	if strings.Contains(content, "encode @compressible zstd gzip") {
		t.Errorf("did not expect encode directive when compress is false, got:\n%s", content)
	}
	if !strings.Contains(content, "Cache-Control") {
		t.Errorf("expected cache headers when cacheHeaders is true, got:\n%s", content)
	}
}

func TestBuildAppCaddyfileCacheHeadersSkipSSE(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", []string{"/sse/*"}, true, true)

	if !strings.Contains(content, "header <not @sse_cache> Cache-Control") {
		t.Errorf("expected SSE-aware cache header matcher, got:\n%s", content)
	}
	if !strings.Contains(content, "flush_interval -1") {
		t.Errorf("expected streaming flush_interval -1, got:\n%s", content)
	}
}

func TestBuildAppCaddyfileAuth(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", true, "two_factor", nil, true, true)

	if !strings.Contains(content, "forward_auth localhost:9091") {
		t.Errorf("expected forward_auth directive, got:\n%s", content)
	}
}
