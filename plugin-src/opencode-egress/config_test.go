package main

import (
	"encoding/json"
	"testing"
)

func TestParsePluginSettingsUsesSafeDefaults(t *testing.T) {
	got, err := parsePluginSettings(nil)
	if err != nil {
		t.Fatalf("parse default settings: %v", err)
	}
	if got.ModelPrefix != "opencode/" || got.DataDir != "/CLIProxyAPI/data/opencode-egress" {
		t.Fatalf("default settings = %#v", got)
	}
}

func TestParsePluginSettingsReadsPluginConfigWithoutAPIKey(t *testing.T) {
	configYAML := []byte("model_prefix: oc/\ndata_dir: /tmp/oc-egress\n")
	raw, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle request: %v", err)
	}
	got, err := parsePluginSettings(raw)
	if err != nil {
		t.Fatalf("parse plugin settings: %v", err)
	}
	if got.ModelPrefix != "oc/" || got.DataDir != "/tmp/oc-egress" {
		t.Fatalf("parsed settings = %#v", got)
	}
}

func TestParsePluginSettingsRejectsInvalidYAML(t *testing.T) {
	raw := []byte(`{"config_yaml":"upstream_provider: ["}`)
	if _, err := parsePluginSettings(raw); err == nil {
		t.Fatal("invalid plugin YAML returned no error")
	}
}
