package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// A bare chat body reaches the public upstream as an agent-shaped request;
// otherwise the free tier rejects it even when the model exists in discovery.
func TestFreeChatRequestUsesAgentShape(t *testing.T) {
	input := []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"Reply with exactly: pong"}],"max_tokens":256,"stream":false}`)
	wire, err := prepareOpenCodeRequestBody(input, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(wire, &body); err != nil {
		t.Fatal(err)
	}
	if body["stream"] != true {
		t.Fatalf("upstream stream = %v, want true", body["stream"])
	}
	options, _ := body["stream_options"].(map[string]any)
	if options["include_usage"] != true {
		t.Fatalf("stream usage missing: %v", options)
	}
	messages, _ := body["messages"].([]any)
	if len(messages) < 2 {
		t.Fatalf("messages = %v, want injected system message", messages)
	}
	system, _ := messages[0].(map[string]any)
	text, _ := system["content"].(string)
	if system["role"] != "system" || !strings.Contains(text, "You are opencode, an interactive CLI tool") {
		t.Fatal("official CLI prompt was not injected")
	}
	tools, _ := body["tools"].([]any)
	if len(tools) < 13 {
		t.Fatalf("official CLI tool set incomplete: %d tools", len(tools))
	}
	if body["reasoning_effort"] == "max" {
		t.Fatal("unexpected forced maximum reasoning")
	}
}
