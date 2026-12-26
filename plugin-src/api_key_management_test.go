package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestManagementStoresOpenCodeKeyAndOnlyReportsConfigured(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	const syntheticKey = "test-only-opencode-key-placeholder"

	saved := callManagement(t, runtime, http.MethodPut, managementBase+"/settings", map[string]any{
		"api_key": syntheticKey,
	})
	if saved.StatusCode != http.StatusOK {
		t.Fatalf("save API key status = %d, want 200", saved.StatusCode)
	}
	if strings.Contains(string(saved.Body), syntheticKey) {
		t.Fatal("settings response echoed the OpenCode API key")
	}

	status := callManagement(t, runtime, http.MethodGet, managementBase+"/status", nil)
	if status.StatusCode != http.StatusOK || !strings.Contains(string(status.Body), `"provider_ready":true`) {
		t.Fatalf("status does not report configured provider: %d %s", status.StatusCode, status.Body)
	}
	if strings.Contains(string(status.Body), syntheticKey) || strings.Contains(string(status.Body), "opencode_api_key") {
		t.Fatal("status response exposed the OpenCode API key")
	}
}

func TestStatusOmitsInventedProxyWhenPoolIsEmpty(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	status := callManagement(t, runtime, http.MethodGet, managementBase+"/status", nil)
	if status.StatusCode != http.StatusOK {
		t.Fatalf("status code = %d, want 200", status.StatusCode)
	}
	if strings.Contains(string(status.Body), `"active_proxy":":0"`) {
		t.Fatalf("empty pool rendered a fake proxy endpoint: %s", status.Body)
	}
}
