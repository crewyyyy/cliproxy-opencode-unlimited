package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDispatchModelStaticUsesCurrentCatalog(t *testing.T) {
	t.Cleanup(shutdownPlugin)
	configYAML := []byte("data_dir: " + filepath.Join(t.TempDir(), "plugin-data") + "\n")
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
	runtime.replaceCatalog(Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/gpt-5.5", Object: "model", OwnedBy: "opencode"}}, FreeOnly: true})

	raw, err := dispatchPluginMethod(pluginabi.MethodModelStatic, []byte(`{}`))
	if err != nil {
		t.Fatalf("dispatch model.static: %v", err)
	}
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	var response pluginapi.ModelResponse
	if !envelope.OK || json.Unmarshal(envelope.Result, &response) != nil {
		t.Fatalf("invalid model.static result: %s", raw)
	}
	if response.Provider != pluginID || len(response.Models) != 1 || response.Models[0].ID != "opencode/gpt-5.5" {
		t.Fatalf("model.static response = %#v", response)
	}
}
