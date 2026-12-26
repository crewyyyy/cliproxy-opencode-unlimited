package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func newManagementTestRuntime(t *testing.T) *pluginRuntime {
	t.Helper()
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	return &pluginRuntime{
		settings: pluginSettings{ModelPrefix: "opencode/", DataDir: t.TempDir()},
		pools:    store,
		rotation: newRotationManager(store, nil),
	}
}

func callManagement(t *testing.T, runtime *pluginRuntime, method, path string, body any) pluginapi.ManagementResponse {
	t.Helper()
	var rawBody []byte
	if body != nil {
		var err error
		rawBody, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal management body: %v", err)
		}
	}
	raw, err := json.Marshal(managementRequest{Method: method, Path: path, Body: rawBody})
	if err != nil {
		t.Fatalf("marshal management request: %v", err)
	}
	response, err := handleManagementRequest(raw, runtime)
	if err != nil {
		t.Fatalf("handle management request: %v", err)
	}
	return response
}

func TestManagementRegistrationIncludesPanelAndRuntimeRoutes(t *testing.T) {
	got := buildManagementRegistration()
	if len(got.Resources) == 0 || got.Resources[0].Path != "/admin" {
		t.Fatalf("management resources = %#v", got.Resources)
	}
	want := map[string]bool{
		"GET /v0/management/plugins/opencode-egress/status":          false,
		"PUT /v0/management/plugins/opencode-egress/settings":        false,
		"GET /v0/management/plugins/opencode-egress/pool":            false,
		"POST /v0/management/plugins/opencode-egress/pool":           false,
		"DELETE /v0/management/plugins/opencode-egress/pool":         false,
		"POST /v0/management/plugins/opencode-egress/pool/rotate":    false,
		"POST /v0/management/plugins/opencode-egress/pool/test":      false,
		"GET /v0/management/plugins/opencode-egress/models":          false,
		"POST /v0/management/plugins/opencode-egress/models/refresh": false,
	}
	for _, route := range got.Routes {
		key := route.Method + " " + route.Path
		if _, ok := want[key]; ok {
			want[key] = true
		}
	}
	for route, found := range want {
		if !found {
			t.Errorf("management route %q was not registered", route)
		}
	}
}

func TestManagementPoolAddAndReadNeverExposeProxyCredentials(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	response := callManagement(t, runtime, http.MethodPost, managementBase+"/pool", map[string]any{
		"family": "ipv6", "scheme": "http", "entries": "192.0.2.120:1080:private-user:private-pass",
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("pool add status = %d, want 200", response.StatusCode)
	}
	read := callManagement(t, runtime, http.MethodGet, managementBase+"/pool", nil)
	if read.StatusCode != http.StatusOK {
		t.Fatalf("pool read status = %d, want 200", read.StatusCode)
	}
	if strings.Contains(string(read.Body), "private-user") || strings.Contains(string(read.Body), "private-pass") {
		t.Fatalf("pool API exposed credentials: %s", read.Body)
	}
	if strings.Contains(string(read.Body), `"auth_id"`) {
		t.Fatal("pool API still exposes an unused native auth ID")
	}
	if !strings.Contains(string(read.Body), "192.0.2.120:1080") {
		t.Fatalf("pool API omitted safe endpoint label: %s", read.Body)
	}
}

func TestManagementPoolAddActivatesFamilyInSameMutation(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	added := callManagement(t, runtime, http.MethodPost, managementBase+"/pool", map[string]any{
		"family": "ipv4", "scheme": "http", "entries": "192.0.2.130:1080:u:p",
	})
	if added.StatusCode != http.StatusOK {
		t.Fatalf("pool add status = %d, want 200", added.StatusCode)
	}
	if got := runtime.pools.Snapshot().ActiveFamily; got != FamilyIPv4 {
		t.Fatalf("active family after add = %q, want ipv4", got)
	}
}

func TestManagementDoesNotExposeNativeCredentialRoute(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	response := callManagement(t, runtime, http.MethodGet, managementBase+"/credentials", nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("legacy credentials route status = %d, want 404", response.StatusCode)
	}
}

func TestManagementFamilyChangeAppliesWithoutRestart(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	if _, err := runtime.pools.Add(FamilyIPv4, "192.0.2.140:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add IPv4 pool: %v", err)
	}
	selected := callManagement(t, runtime, http.MethodPut, managementBase+"/settings", map[string]any{"active_family": "ipv4"})
	if selected.StatusCode != http.StatusOK || runtime.pools.Snapshot().ActiveFamily != FamilyIPv4 {
		t.Fatalf("family change not applied in memory: status=%d state=%#v", selected.StatusCode, runtime.pools.Snapshot())
	}
}
