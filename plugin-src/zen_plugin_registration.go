package main

import (
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	pluginID      = "cliproxy-opencode-unlimited"
	pluginVersion = "0.1.0"
)

type registrationCapabilities struct {
	ModelProvider         bool     `json:"model_provider"`
	ModelRouter           bool     `json:"model_router"`
	Executor              bool     `json:"executor"`
	ExecutorModelScope    string   `json:"executor_model_scope"`
	ExecutorInputFormats  []string `json:"executor_input_formats"`
	ExecutorOutputFormats []string `json:"executor_output_formats"`
	ResponseInterceptor   bool     `json:"response_interceptor"`
	ManagementAPI         bool     `json:"management_api"`
}

type pluginRegistrationResponse struct {
	SchemaVersion uint32                   `json:"schema_version"`
	Metadata      pluginapi.Metadata       `json:"metadata"`
	Capabilities  registrationCapabilities `json:"capabilities"`
}

func pluginRegistration() pluginRegistrationResponse {
	return pluginRegistrationResponse{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             pluginID,
			Version:          pluginVersion,
			Author:           "local",
			GitHubRepository: "https://github.com/crewyyyy/cliproxy-opencode-unlimited",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "model_prefix", Type: pluginapi.ConfigFieldTypeString, Description: "Prefix exposed for OpenCode models."},
				{Name: "data_dir", Type: pluginapi.ConfigFieldTypeString, Description: "Plugin-owned runtime state directory."},
				{Name: "route_mode", Type: pluginapi.ConfigFieldTypeString, Description: "OpenCode egress: direct (default) or proxy_pool."},
				{Name: "rotating_proxy", Type: pluginapi.ConfigFieldTypeBoolean, Description: "The selected proxy rotates its exit IP per connection."},
				{Name: "project_id", Type: pluginapi.ConfigFieldTypeString, Description: "Optional OpenCode project ID when the incoming client does not provide one."},
			},
		},
		Capabilities: registrationCapabilities{
			ModelProvider:         true,
			ModelRouter:           true,
			Executor:              true,
			ExecutorModelScope:    string(pluginapi.ExecutorModelScopeStatic),
			ExecutorInputFormats:  []string{"chat-completions"},
			ExecutorOutputFormats: []string{"chat-completions"},
			ResponseInterceptor:   true,
			ManagementAPI:         true,
		},
	}
}
