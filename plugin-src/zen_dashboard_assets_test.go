package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestManagementResourcesServeEmbeddedAssets(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	for _, tc := range []struct {
		path        string
		contentType string
	}{
		{path: "/admin", contentType: "text/html; charset=utf-8"},
		{path: "/assets/zen_proxy_pool_dashboard.js", contentType: "application/javascript; charset=utf-8"},
		{path: "/assets/zen_proxy_pool_dashboard.css", contentType: "text/css; charset=utf-8"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			raw, err := json.Marshal(managementRequest{Method: http.MethodGet, Path: resourceBase + tc.path})
			if err != nil {
				t.Fatalf("marshal resource request: %v", err)
			}
			response, err := handleManagementRequest(raw, runtime)
			if err != nil {
				t.Fatalf("serve resource: %v", err)
			}
			if response.StatusCode != http.StatusOK || response.Headers.Get("Content-Type") != tc.contentType || len(response.Body) == 0 {
				t.Fatalf("resource response = status %d content-type %q bytes %d", response.StatusCode, response.Headers.Get("Content-Type"), len(response.Body))
			}
		})
	}
}

func TestDashboardHealthAndShortName(t *testing.T) {
	if buildManagementRegistration().Resources[0].Menu != "OpenCode Proxy" {
		t.Fatal("wrong management menu label")
	}
	html := string(servePluginResource("/admin").Body)
	for _, element := range []string{"<title>OpenCode Proxy</title>", `id="route-status"`, `id="route-latency"`, `id="route-failures"`, `id="last-switch"`, `aria-controls="pool-form"`} {
		if !strings.Contains(html, element) {
			t.Fatalf("missing dashboard element %s", element)
		}
	}
	if strings.Contains(html, "CLIProxy OpenCode Unlimited") {
		t.Fatal("old brand visible")
	}
}

func TestDashboardRouteModeControl(t *testing.T) {
	html := string(servePluginResource("/admin").Body)
	for _, mode := range []RouteMode{RouteDirect, RouteProxyPool} {
		if !strings.Contains(html, `data-mode="`+string(mode)+`"`) {
			t.Fatalf("no dashboard control for %s", mode)
		}
	}
}

func TestDashboardHasNoOpenCodeAPIKeyControl(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	readResource := func(path string) string {
		t.Helper()
		response := callManagement(t, runtime, http.MethodGet, resourceBase+path, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("read %s status = %d", path, response.StatusCode)
		}
		return string(response.Body)
	}
	html := readResource("/admin")
	javascript := readResource("/assets/zen_proxy_pool_dashboard.js")
	for _, forbidden := range []string{`id="opencode-api-key"`, `id="btn-save-key"`, `id="btn-clear-key"`, "OpenCode API key", "api_key_configured"} {
		if strings.Contains(html, forbidden) || strings.Contains(javascript, forbidden) {
			t.Fatalf("dashboard still contains plugin-owned key control/state %q", forbidden)
		}
	}
	if strings.Contains(html, "credential-select") || strings.Contains(javascript, "/credentials") || strings.Contains(javascript, "auth_id") {
		t.Fatal("dashboard still depends on native credential discovery")
	}
	if !strings.Contains(html, `id="unlock-key"`) {
		t.Fatal("dashboard lost CLIProxy management authentication")
	}
}
