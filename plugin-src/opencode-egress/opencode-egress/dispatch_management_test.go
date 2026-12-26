package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDispatchManagementRegisterReturnsPluginRoutes(t *testing.T) {
	raw, err := dispatchPluginMethod(pluginabi.MethodManagementRegister, nil)
	if err != nil {
		t.Fatalf("dispatch management.register: %v", err)
	}
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.OK {
		t.Fatalf("invalid management registration envelope: %s (%v)", raw, err)
	}
	var registration managementRegistrationResponse
	if err := json.Unmarshal(envelope.Result, &registration); err != nil {
		t.Fatalf("decode management registration: %v", err)
	}
	if len(registration.Routes) < 5 || len(registration.Resources) == 0 {
		t.Fatalf("management registration = %#v", registration)
	}
}

func TestDispatchManagementHandleUsesAuthenticatedPluginRoute(t *testing.T) {
	t.Cleanup(shutdownPlugin)
	dataDir := filepath.Join(t.TempDir(), "plugin-data")
	configYAML := []byte("data_dir: " + dataDir + "\n")
	lifecycle, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	if err := configurePlugin(lifecycle); err != nil {
		t.Fatalf("configure plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get runtime: %v", err)
	}
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.140:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	request, err := json.Marshal(managementRequest{Method: http.MethodGet, Path: managementBase + "/pool"})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	raw, err := dispatchPluginMethod(pluginabi.MethodManagementHandle, request)
	if err != nil {
		t.Fatalf("dispatch management.handle: %v", err)
	}
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.OK {
		t.Fatalf("management.handle failed: %s (%v)", raw, err)
	}
	var response pluginapi.ManagementResponse
	if err := json.Unmarshal(envelope.Result, &response); err != nil {
		t.Fatalf("decode management response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("management response status = %d, want 200", response.StatusCode)
	}
}
