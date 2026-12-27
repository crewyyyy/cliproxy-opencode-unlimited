package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestLiveFreeChatWithClientTool(t *testing.T) {
	if os.Getenv("OPENCODE_LIVE_TEST") != "1" {
		t.Skip("requires an explicit live upstream request")
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"Reply with exactly: pong"}],"tools":[{"type":"function","function":{"name":"Bash","description":"Execute a shell command","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}}],"max_tokens":256}`)}
	result, err := executeWithClientFactory(context.Background(), req, nil, nil, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model, MaxCompletionTokens: 32000}}}, defaultOpenCodeBaseURL, newOpenCodeHTTPClient)
	if err != nil {
		t.Fatalf("live free inference with client tool failed: %v", err)
	}
	var response struct {
		Choices []json.RawMessage `json:"choices"`
	}
	if err := json.Unmarshal(result.Payload, &response); err != nil || len(response.Choices) == 0 {
		t.Fatalf("live free inference returned no valid completion: err=%v", err)
	}
}
