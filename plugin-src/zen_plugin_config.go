package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type RouteMode string

const (
	RouteDirect    RouteMode = "direct"
	RouteProxyPool RouteMode = "proxy_pool"
)

type pluginSettings struct {
	ModelPrefix   string    `yaml:"model_prefix"`
	DataDir       string    `yaml:"data_dir"`
	ProjectID     string    `yaml:"project_id"`
	RouteMode     RouteMode `yaml:"route_mode"`
	RotatingProxy bool      `yaml:"rotating_proxy"`
}

func defaultPluginSettings() pluginSettings {
	return pluginSettings{
		ModelPrefix: "opencode/",
		DataDir:     "/CLIProxyAPI/data/cliproxy-opencode-unlimited",
		RouteMode:   RouteDirect,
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
	settings.RouteMode = RouteMode(strings.TrimSpace(string(settings.RouteMode)))
	if settings.RouteMode == "" {
		settings.RouteMode = RouteDirect
	}
	if settings.RouteMode != RouteDirect && settings.RouteMode != RouteProxyPool {
		return pluginSettings{}, fmt.Errorf("invalid route mode")
	}
	settings.DataDir = strings.TrimSpace(settings.DataDir)
	if settings.DataDir == "" {
		settings.DataDir = "/CLIProxyAPI/data/cliproxy-opencode-unlimited"
	}
	if !filepath.IsAbs(settings.DataDir) {
		return pluginSettings{}, fmt.Errorf("plugin data directory must be absolute")
	}
	settings.ProjectID = strings.TrimSpace(settings.ProjectID)
	if settings.ProjectID != "" && settings.ProjectID != "global" {
		if len(settings.ProjectID) != 40 {
			return pluginSettings{}, fmt.Errorf("invalid OpenCode project ID")
		}
		if _, err := hex.DecodeString(settings.ProjectID); err != nil {
			return pluginSettings{}, fmt.Errorf("invalid OpenCode project ID")
		}
	}
	return settings, nil
}
