package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type pluginSettings struct {
	ModelPrefix string `yaml:"model_prefix"`
	DataDir     string `yaml:"data_dir"`
}

func defaultPluginSettings() pluginSettings {
	return pluginSettings{
		ModelPrefix: "opencode/",
		DataDir:     "/CLIProxyAPI/data/opencode-egress",
	}
}

func parsePluginSettings(raw []byte) (pluginSettings, error) {
	settings := defaultPluginSettings()
	if len(raw) == 0 {
		return settings, nil
	}
	var request struct {
		ConfigYAML []byte `json:"config_yaml"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		return pluginSettings{}, fmt.Errorf("decode plugin lifecycle settings")
	}
	if len(request.ConfigYAML) > 0 {
		if err := yaml.Unmarshal(request.ConfigYAML, &settings); err != nil {
			return pluginSettings{}, fmt.Errorf("decode plugin config YAML")
		}
	}
	settings.ModelPrefix = strings.TrimSpace(settings.ModelPrefix)
	if settings.ModelPrefix == "" {
		settings.ModelPrefix = "opencode/"
	}
	if strings.ContainsAny(settings.ModelPrefix, " \t\r\n") {
		return pluginSettings{}, fmt.Errorf("invalid model prefix")
	}
	if !strings.HasSuffix(settings.ModelPrefix, "/") {
		settings.ModelPrefix += "/"
	}
	settings.DataDir = strings.TrimSpace(settings.DataDir)
	if settings.DataDir == "" {
		settings.DataDir = "/CLIProxyAPI/data/opencode-egress"
	}
	if !filepath.IsAbs(settings.DataDir) {
		return pluginSettings{}, fmt.Errorf("plugin data directory must be absolute")
	}
	return settings, nil
}
