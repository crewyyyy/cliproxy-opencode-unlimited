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
		{path: "/assets/admin.js", contentType: "application/javascript; charset=utf-8"},
		{path: "/assets/admin.css", contentType: "text/css; charset=utf-8"},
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

func TestDashboardUsesProtectedOpenCodeKeyInput(t *testing.T) {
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
	javascript := readResource("/assets/admin.js")
	if !strings.Contains(html, `id="opencode-api-key"`) || !strings.Contains(html, `id="btn-save-key"`) || !strings.Contains(html, `id="btn-clear-key"`) {
		t.Fatal("dashboard is missing the protected OpenCode-key controls")
	}
	if strings.Contains(html, "credential-select") || strings.Contains(javascript, "/credentials") || strings.Contains(javascript, "auth_id") {
		t.Fatal("dashboard still depends on native credential discovery")
	}
	if !strings.Contains(javascript, "api_key") {
		t.Fatal("dashboard does not send the key to its authenticated settings route")
	}
}
