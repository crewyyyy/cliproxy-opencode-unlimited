package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParsePluginSettingsUsesSafeDefaults(t *testing.T) {
	got, err := parsePluginSettings(nil)
	if err != nil {
		t.Fatalf("parse default settings: %v", err)
	}
	if got.ModelPrefix != "opencode/" || got.DataDir != "/CLIProxyAPI/data/cliproxy-opencode-unlimited" {
		t.Fatalf("default settings = %#v", got)
	}
}

func TestParsePluginSettingsDefaultsRouteModeToDirect(t *testing.T) {
	got, err := parsePluginSettings(nil)
	if err != nil {
		t.Fatalf("parse default settings: %v", err)
	}
	if mode := routeModeForTest(got); mode != "direct" {
		t.Fatalf("default route mode = %q, want direct", mode)
	}
}

func TestParsePluginSettingsReadsProxyPoolRouteMode(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"config_yaml": []byte("route_mode: proxy_pool\n")})
	if err != nil {
		t.Fatalf("marshal lifecycle request: %v", err)
	}
	got, err := parsePluginSettings(raw)
	if err != nil {
		t.Fatalf("parse plugin settings: %v", err)
	}
	if mode := routeModeForTest(got); mode != "proxy_pool" {
		t.Fatalf("route mode = %q, want proxy_pool", mode)
	}
}

func TestParsePluginSettingsRejectsUnknownRouteMode(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"config_yaml": []byte("route_mode: automatic\n")})
	if err != nil {
		t.Fatalf("marshal lifecycle request: %v", err)
	}
	if _, err := parsePluginSettings(raw); err == nil {
		t.Fatal("unknown route mode returned no error")
	}
}

func routeModeForTest(settings pluginSettings) string {
	field := reflect.ValueOf(settings).FieldByName("RouteMode")
	if !field.IsValid() || field.Kind() != reflect.String {
		return ""
	}
	return field.String()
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

func TestParsePluginSettingsReadsOpenCodeProjectID(t *testing.T) {
	const projectID = "0123456789abcdef0123456789abcdef01234567"
	configYAML := []byte(`data_dir: /tmp/oc-egress
project_id: 0123456789abcdef0123456789abcdef01234567`)
	raw, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle request: %v", err)
	}
	got, err := parsePluginSettings(raw)
	if err != nil {
		t.Fatalf("parse plugin settings: %v", err)
	}
	if got.ProjectID != projectID {
		t.Fatalf("project_id = %q", got.ProjectID)
	}
}

func TestParsePluginSettingsRejectsInvalidOpenCodeProjectID(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"config_yaml": []byte(`project_id: not-an-opencode-id`)})
	if err != nil {
		t.Fatalf("marshal lifecycle request: %v", err)
	}
	if _, err := parsePluginSettings(raw); err == nil {
		t.Fatal("invalid project ID returned no error")
	}
}

func TestParsePluginSettingsRejectsInvalidYAML(t *testing.T) {
	raw := []byte(`{"config_yaml":"upstream_provider: ["}`)
	if _, err := parsePluginSettings(raw); err == nil {
		t.Fatal("invalid plugin YAML returned no error")
	}
}
