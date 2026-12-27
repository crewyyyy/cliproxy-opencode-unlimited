package main

import (
	"slices"
	"strings"
	"testing"
)

func TestPluginRegistrationDeclaresRequiredCapabilities(t *testing.T) {
	got := pluginRegistration()
	if got.Metadata.Name != "cliproxy-opencode-unlimited" {
		t.Fatalf("plugin name = %q, want %q", got.Metadata.Name, "cliproxy-opencode-unlimited")
	}
	management := buildManagementRegistration()
	for _, route := range management.Routes {
		if !strings.HasPrefix(route.Path, "/v0/management/plugins/cliproxy-opencode-unlimited/") {
			t.Fatalf("management route = %q, want renamed plugin prefix", route.Path)
		}
	}
	if got.SchemaVersion == 0 {
		t.Fatal("schema version must be non-zero")
	}
	caps := got.Capabilities
	if !caps.ModelProvider || !caps.ModelRouter || !caps.Executor || !caps.ResponseInterceptor || !caps.ManagementAPI {
		t.Fatalf("missing required capability: %+v", caps)
	}
	if caps.ExecutorModelScope != "static" {
		t.Fatalf("executor model scope = %q, want static", caps.ExecutorModelScope)
	}
	if len(caps.ExecutorInputFormats) == 0 || len(caps.ExecutorOutputFormats) == 0 {
		t.Fatal("executor must declare input and output formats")
	}
	if !slices.Contains(caps.ExecutorInputFormats, "chat-completions") || !slices.Contains(caps.ExecutorOutputFormats, "chat-completions") || slices.Contains(caps.ExecutorInputFormats, "responses") || slices.Contains(caps.ExecutorOutputFormats, "responses") {
		t.Fatalf("executor must expose only the supported chat-completions protocol: %+v", caps)
	}
	fields := map[string]bool{}
	for _, field := range got.Metadata.ConfigFields {
		fields[field.Name] = true
	}
	if !fields["model_prefix"] || !fields["data_dir"] || !fields["project_id"] || !fields["route_mode"] || !fields["rotating_proxy"] {
		t.Fatalf("plugin metadata is missing runtime settings: %#v", got.Metadata.ConfigFields)
	}
	if fields["auth_id"] || fields["upstream_provider"] || fields["api_key"] {
		t.Fatalf("native credential fields must not be part of plugin config: %#v", got.Metadata.ConfigFields)
	}
}
