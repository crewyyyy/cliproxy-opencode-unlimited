package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFreeChatRenamesClientToolAndItsHistory(t *testing.T) {
	input := []byte(`{"model":"opencode/deepseek-v4.1-flash-free","tools":[{"type":"function","function":{"name":"Bash","description":"Execute a command","parameters":{"type":"object"}}}],"messages":[{"role":"user","content":"run"},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"Bash","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":"ok"}]}`)
	wire, err := prepareOpenCodeRequestBody(input, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Tools []struct {
			Function struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"function"`
		} `json:"tools"`
		Messages []struct {
			ToolCalls []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(wire, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != 14 || !strings.HasPrefix(body.Tools[0].Function.Name, "mcp_") || body.Tools[0].Function.Name == "Bash" {
		t.Fatalf("client tool leaked onto public wire: %+v", body.Tools)
	}
	if !strings.Contains(body.Tools[0].Function.Description, "\u00a0") || body.Messages[2].ToolCalls[0].Function.Name != body.Tools[0].Function.Name {
		t.Fatal("tool description or conversation history was not shaped consistently")
	}
}

func TestFreeChatRestoresOpaqueToolNameInResponse(t *testing.T) {
	original := []byte(`{"tools":[{"type":"function","function":{"name":"Bash"}}]}`)
	wireName := clientToolWireName("Bash")
	response := []byte(`{"choices":[{"message":{"tool_calls":[{"type":"function","function":{"name":"` + wireName + `","arguments":"{}"}}]}}]}`)
	got, err := restoreOpenCodeToolNames(response, original)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatal(err)
	}
	if body.Choices[0].Message.ToolCalls[0].Function.Name != "Bash" {
		t.Fatalf("downstream tool name was not restored: %s", got)
	}
}
