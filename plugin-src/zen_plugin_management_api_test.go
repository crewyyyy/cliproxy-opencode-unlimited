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
		settings: pluginSettings{ModelPrefix: "opencode/", DataDir: t.TempDir(), RouteMode: RouteProxyPool},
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
		"GET /v0/management/plugins/cliproxy-opencode-unlimited/status":          false,
		"PUT /v0/management/plugins/cliproxy-opencode-unlimited/settings":        false,
		"GET /v0/management/plugins/cliproxy-opencode-unlimited/pool":            false,
		"POST /v0/management/plugins/cliproxy-opencode-unlimited/pool":           false,
		"DELETE /v0/management/plugins/cliproxy-opencode-unlimited/pool":         false,
		"POST /v0/management/plugins/cliproxy-opencode-unlimited/pool/rotate":    false,
		"POST /v0/management/plugins/cliproxy-opencode-unlimited/pool/test":      false,
		"GET /v0/management/plugins/cliproxy-opencode-unlimited/models":          false,
		"POST /v0/management/plugins/cliproxy-opencode-unlimited/models/refresh": false,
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

func TestManagementStatusOmitsOpenCodeAPIKeyState(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	response := callManagement(t, runtime, http.MethodGet, managementBase+"/status", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status route returned %d, want 200", response.StatusCode)
	}
	if strings.Contains(string(response.Body), "api_key_configured") || strings.Contains(string(response.Body), "opencode_api_key") {
		t.Fatalf("status still exposes plugin-owned OpenCode key state: %s", response.Body)
	}
}

func TestManagementStatusReportsDirectRouteReadyWithoutProxyPool(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	runtime.settings.RouteMode = RouteDirect
	runtime.replaceCatalog(Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/free"}}})
	response := callManagement(t, runtime, http.MethodGet, managementBase+"/status", nil)
	var status statusView
	if response.StatusCode != http.StatusOK || json.Unmarshal(response.Body, &status) != nil {
		t.Fatalf("decode direct status response: %s", response.Body)
	}
	if status.ProviderReady != true || string(status.RouteMode) != "direct" || status.ActiveProxy != "" {
		t.Fatalf("direct route status = %#v", status)
	}
}

func TestManagementReportsManualProxySelection(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	response := callManagement(t, runtime, http.MethodGet, managementBase+"/status", nil)
	var status struct {
		AutoSwap *bool `json:"auto_swap"`
	}
	if err := json.Unmarshal(response.Body, &status); err != nil {
		t.Fatal(err)
	}
	if status.AutoSwap == nil || *status.AutoSwap {
		t.Fatal("dashboard must report manual proxy selection")
	}
}

func TestStatusShowsAutoSwapOnlyWithAlternateProxy(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	runtime.settings.RouteMode = RouteProxyPool
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.10:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	if buildStatusView(runtime).AutoSwap {
		t.Fatal("single proxy cannot auto-swap")
	}
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.11:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	if !buildStatusView(runtime).AutoSwap {
		t.Fatal("alternate exit available but auto-swap reported disabled")
	}
	runtime.settings.RouteMode = RouteDirect
	if buildStatusView(runtime).AutoSwap {
		t.Fatal("direct egress has no proxy auto-swap")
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
