package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Run with OPENCODE_LIVE_TEST=1 to exercise the real public inference endpoint.
func TestLiveFreeChatGeneration(t *testing.T) {
	if os.Getenv("OPENCODE_LIVE_TEST") != "1" {
		t.Skip("requires an explicit live upstream request")
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"Reply with exactly: pong"}],"max_tokens":256}`)}
	result, err := executeWithClientFactory(context.Background(), req, nil, nil, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model, MaxCompletionTokens: 32000}}}, defaultOpenCodeBaseURL, newOpenCodeHTTPClient)
	if err != nil {
		t.Fatalf("live free inference failed: %v", err)
	}
	var response struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(result.Payload, &response); err != nil {
		t.Fatalf("decode live completion: %v", err)
	}
	if len(response.Choices) == 0 || response.Choices[0].Message.Content != "pong" {
		t.Fatalf("live free inference returned no expected text (choices=%d)", len(response.Choices))
	}
}
