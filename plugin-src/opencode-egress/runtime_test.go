package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestConfigurePluginLoadsRuntimeSettingsAndProtectedState(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := filepath.Join(t.TempDir(), "plugin-data")
	configYAML := []byte("model_prefix: oc/\ndata_dir: " + dataDir + "\n")
	raw, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	if err := configurePlugin(raw); err != nil {
		t.Fatalf("configure plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get configured runtime: %v", err)
	}
	if runtime.settings.ModelPrefix != "oc/" || runtime.settings.DataDir != dataDir {
		t.Fatalf("runtime settings = %#v", runtime.settings)
	}
	if got := runtime.pools.Snapshot().ActiveFamily; got != FamilyIPv6 {
		t.Fatalf("runtime active family = %q, want ipv6", got)
	}
}

func TestRuntimeCatalogSnapshotIsIsolatedFromCallerMutation(t *testing.T) {
	runtime := &pluginRuntime{}
	runtime.replaceCatalog(Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/gpt-5.5"}}})
	first := runtime.currentCatalog()
	first.Models[0].ID = "changed"
	second := runtime.currentCatalog()
	if second.Models[0].ID != "opencode/gpt-5.5" {
		t.Fatalf("caller mutated runtime catalog: %#v", second.Models)
	}
}

func TestConfigurePluginLoadsPersistedCatalogAtStartup(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := t.TempDir()
	want := Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/cached-model"}}, UpdatedAt: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)}
	if err := saveCatalogCache(filepath.Join(dataDir, "catalog.json"), want); err != nil {
		t.Fatalf("save catalog fixture: %v", err)
	}
	configYAML := []byte("data_dir: " + dataDir + "\n")
	raw, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	if err := configurePlugin(raw); err != nil {
		t.Fatalf("configure plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get configured runtime: %v", err)
	}
	got := runtime.currentCatalog()
	if len(got.Models) != 1 || got.Models[0].ID != "opencode/cached-model" || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("startup catalog = %#v, want cached %#v", got, want)
	}
}
