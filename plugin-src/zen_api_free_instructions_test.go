package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFreeChatPreservesStructuredSystemInstructions(t *testing.T) {
	input := []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"system","content":[{"type":"text","text":"Never run commands"}]},{"role":"developer","content":"Use plain text"},{"role":"user","content":"hi"}]}`)
	wire, err := prepareOpenCodeRequestBody(input, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(wire, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Messages) != 2 || body.Messages[0].Role != "system" || !strings.Contains(body.Messages[0].Content, "Never run commands") || !strings.Contains(body.Messages[0].Content, "Use plain text") || body.Messages[1].Role != "user" {
		t.Fatalf("client instructions were lost or reordered: %+v", body.Messages)
	}
}
