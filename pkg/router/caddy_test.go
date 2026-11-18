package router

import (
	"strings"
	"testing"
)

func TestBuildAppCaddyfileCompression(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", nil, []string{"/cart*", "/checkout*", "/account*", "/api/*"}, true, false)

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
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", nil, []string{"/cart*", "/checkout*", "/account*", "/api/*"}, false, true)

	if strings.Contains(content, "encode @compressible zstd gzip") {
		t.Errorf("did not expect encode directive when compress is false, got:\n%s", content)
	}
	if !strings.Contains(content, "Cache-Control") {
		t.Errorf("expected cache headers when cacheHeaders is true, got:\n%s", content)
	}
}

func TestBuildAppCaddyfileCacheHeadersSkipSSE(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", []string{"/sse/*"}, []string{"/cart*", "/checkout*", "/account*", "/api/*"}, true, true)

	if !strings.Contains(content, "header <not @sse_cache> Cache-Control") {
		t.Errorf("expected SSE-aware cache header matcher, got:\n%s", content)
	}
	if !strings.Contains(content, "flush_interval -1") {
		t.Errorf("expected streaming flush_interval -1, got:\n%s", content)
	}
}

func TestBuildAppCaddyfileStaticDynamicHeaders(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", nil, []string{"/cart*", "/checkout*", "/account*", "/api/*"}, true, true)

	if !strings.Contains(content, "@static") {
		t.Errorf("expected @static matcher, got:\n%s", content)
	}
	if !strings.Contains(content, "header @static Cache-Control \"public, max-age=31536000, immutable\"") {
		t.Errorf("expected immutable static cache header, got:\n%s", content)
	}
	if !strings.Contains(content, "@dynamic") {
		t.Errorf("expected @dynamic matcher, got:\n%s", content)
	}
	if !strings.Contains(content, "header @dynamic Cache-Control \"no-store, no-cache, must-revalidate\"") {
		t.Errorf("expected no-store dynamic cache header, got:\n%s", content)
	}
}

func TestBuildAppCaddyfileProxyTransport(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", false, "", nil, []string{"/cart*", "/checkout*", "/account*", "/api/*"}, true, true)

	if !strings.Contains(content, "transport http") {
		t.Errorf("expected transport http block, got:\n%s", content)
	}
	if !strings.Contains(content, "keepalive 120s") {
		t.Errorf("expected keepalive setting, got:\n%s", content)
	}
	if !strings.Contains(content, "keepalive_idle_conns 64") {
		t.Errorf("expected keepalive_idle_conns setting, got:\n%s", content)
	}
	if !strings.Contains(content, "log {\n\t\toutput discard\n\t}") {
		t.Errorf("expected access log discard, got:\n%s", content)
	}
}

func TestBuildAppCaddyfileAuth(t *testing.T) {
	content := buildAppCaddyfile("example.com", "localhost:8080", true, "two_factor", nil, []string{"/cart*", "/checkout*", "/account*", "/api/*"}, true, true)

	if !strings.Contains(content, "forward_auth localhost:9091") {
		t.Errorf("expected forward_auth directive, got:\n%s", content)
	}
}
