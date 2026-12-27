package main

import (
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestDeploymentDocsExposeRuntimeConfigWithoutExampleCredentials(t *testing.T) {
	config, err := os.ReadFile("config.example.yaml")
	if err != nil {
		t.Fatalf("read config example: %v", err)
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatalf("read README: %v", err)
	}

	configText := string(config)
	for _, required := range []string{
		"cliproxy-opencode-unlimited:",
		"enabled: true",
		"model_prefix: opencode/",
		"data_dir: /CLIProxyAPI/data/cliproxy-opencode-unlimited",
		`project_id: ""`,
	} {
		if !strings.Contains(configText, required) {
			t.Errorf("config example is missing %q", required)
		}
	}
	if strings.Contains(configText, "api-key:") || strings.Contains(configText, "openai-compatibility:") || strings.Contains(configText, "auth_id:") {
		t.Fatal("config example still depends on native provider credentials")
	}

	for _, required := range []string{
		"https://opencode.ai/inference/openai/v1",
		"https://opencode.ai/inference/v1/models",
		"Bearer public",
		"management panel",
		"data/cliproxy-opencode-unlimited/state.json",
		"0600",
	} {
		if !strings.Contains(string(readme), required) {
			t.Errorf("README is missing %q", required)
		}
	}

	for _, document := range []string{configText, string(readme)} {
		for _, line := range strings.Split(document, "\n") {
			fields := strings.Split(strings.TrimLeft(strings.TrimSpace(line), "- "), ":")
			if len(fields) != 4 {
				continue
			}
			ip := net.ParseIP(strings.TrimSpace(fields[0]))
			port, err := strconv.Atoi(strings.TrimSpace(fields[1]))
			if ip != nil && ip.To4() != nil && err == nil && port > 0 && port <= 65535 && strings.TrimSpace(fields[2]) != "" && strings.TrimSpace(fields[3]) != "" {
				t.Fatal("deployment docs contain a concrete credentialed proxy entry")
			}
		}
	}
}
