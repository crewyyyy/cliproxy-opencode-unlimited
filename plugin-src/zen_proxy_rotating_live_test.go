package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestLiveRotatingMobileProxyGeneration(t *testing.T) {
	proxyURL := os.Getenv("OPENCODE_TEST_PROXY_URL")
	if proxyURL == "" {
		t.Skip("requires an explicit mobile HTTP proxy")
	}
	store, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(FamilyIPv4, proxyURL, SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SelectFamily(FamilyIPv4); err != nil {
		t.Fatal(err)
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"Reply with exactly: pong"}],"max_tokens":256}`)}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	transportPool := newOpenCodeTransportPool(newOpenCodeHTTPClient)
	defer transportPool.CloseIdleConnections()
	result, err := executeWithClientFactory(ctx, req, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool, RotatingProxy: true}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model, MaxCompletionTokens: 32000}}}, defaultOpenCodeBaseURL, transportPool.ClientFor)
	if err != nil {
		t.Fatalf("mobile proxy generation: %v", err)
	}
	var response struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(result.Payload, &response); err != nil || len(response.Choices) == 0 || response.Choices[0].Message.Content != "pong" {
		t.Fatalf("mobile proxy generation returned no pong; choices=%d decode_error=%v", len(response.Choices), err)
	}
}
