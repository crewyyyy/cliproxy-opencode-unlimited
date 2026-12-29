package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpenCodeContextProfileIsStableBySessionRouteAndGeneration(t *testing.T) {
	route := openCodeRoute{Mode: RouteProxyPool, Proxy: ProxyEntry{ID: "proxy-one", Scheme: SchemeHTTP}}
	first := openCodeContextProfile("ses_"+strings.Repeat("A", 26), route, 4)
	if got := openCodeContextProfile("ses_"+strings.Repeat("A", 26), route, 4); got != first {
		t.Fatalf("same profile inputs produced %d and %d", first, got)
	}
	if got := openCodeContextProfile("ses_"+strings.Repeat("A", 26), route, 5); got == first {
		t.Fatal("advancing the generation did not change the profile")
	}
	otherRoute := route
	otherRoute.Proxy.ID = "proxy-two"
	if got := openCodeContextProfile("ses_"+strings.Repeat("A", 26), otherRoute, 4); got == first {
		t.Fatal("changing the route did not change the profile")
	}
}

func TestRandomizeOpenCodeRequestBodyChangesOnlyOlderContext(t *testing.T) {
	original, err := json.Marshal(map[string]any{
		"model": "opencode/deepseek-v4.1-flash-free",
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "Bash", "description": "Execute, tool.", "parameters": map[string]any{"type": "object"}}}},
		"messages": []any{
			map[string]any{"role": "system", "content": "SYSTEM, old. inline `code, exact.` url https://example.test/a,b.\n```go\nfmt.Println(\"keep, this.\")\n```"},
			map[string]any{"role": "user", "content": "OLD, question?"},
			map[string]any{"role": "assistant", "content": "OLD, answer."},
			map[string]any{"role": "user", "content": "CURRENT, exact."},
			map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "Bash", "arguments": `{"x":1}`}}}},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "CURRENT TOOL, exact."},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareOpenCodeRequestBody(original, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatal(err)
	}
	profile := openCodeContextProfile("ses_"+strings.Repeat("A", 26), openCodeRoute{Mode: RouteProxyPool, Proxy: ProxyEntry{ID: "proxy-one", Scheme: SchemeHTTP}}, 1)
	got, err := randomizeOpenCodeRequestBody(prepared, original, profile)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := randomizeOpenCodeRequestBody(prepared, original, profile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(repeated) {
		t.Fatal("same session profile produced different request bodies")
	}
	var body struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
		Messages []struct {
			Role       string `json:"role"`
			Content    string `json:"content"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) < 2 || body.Tools[0].Function.Name == body.Tools[1].Function.Name {
		t.Fatalf("tool definitions were not preserved and shuffled: %+v", body.Tools)
	}
	if len(body.Messages) < 6 {
		t.Fatalf("message history was truncated: %+v", body.Messages)
	}
	system := body.Messages[0].Content
	if strings.Contains(system, "SYSTEM, old.") {
		t.Fatal("historical system text was not randomized")
	}
	for _, protected := range []string{"`code, exact.`", "https://example.test/a,b.", "fmt.Println(\"keep, this.\")"} {
		if !strings.Contains(system, protected) {
			t.Fatalf("protected text %q changed or disappeared: %s", protected, system)
		}
	}
	if body.Messages[3].Content != "CURRENT, exact." {
		t.Fatalf("latest user message changed: %q", body.Messages[3].Content)
	}
	if len(body.Messages[4].ToolCalls) != 1 || body.Messages[4].ToolCalls[0].ID != "call_1" || body.Messages[4].ToolCalls[0].Function.Arguments != `{"x":1}` {
		t.Fatalf("current-turn tool payload changed: %+v", body.Messages[4])
	}
	if body.Messages[5].ToolCallID != "call_1" || body.Messages[5].Content != "CURRENT TOOL, exact." {
		t.Fatalf("current-turn tool result changed: %+v", body.Messages[5])
	}
}

func TestProfileToolNamesRoundTrip(t *testing.T) {
	original := []byte(`{"tools":[{"type":"function","function":{"name":"Bash"}}]}`)
	profile := uint64(0x1234567890abcdef)
	names := freeToolNamesForProfile(original, profile)
	var wireName string
	for candidate, clientName := range names {
		if clientName == "Bash" && strings.HasPrefix(candidate, "mcp_") {
			wireName = candidate
			break
		}
	}
	if wireName == "" || wireName == clientToolWireName("Bash") {
		t.Fatalf("profile-specific tool alias missing or unchanged: %q", wireName)
	}
	response := []byte(`{"choices":[{"message":{"tool_calls":[{"type":"function","function":{"name":"` + wireName + `","arguments":"{}"}}]}}]}`)
	restored, err := restoreOpenCodeToolNamesForProfile(response, original, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(restored), `"name":"Bash"`) {
		t.Fatalf("profile alias was not restored: %s", restored)
	}
}

func TestRandomizeOpenCodeRequestLeavesMessagesUnchangedWithoutUserBoundary(t *testing.T) {
	original, err := json.Marshal(map[string]any{
		"model": "opencode/deepseek-v4.1-flash-free",
		"messages": []any{
			map[string]any{"role": "system", "content": "SYSTEM, preserve."},
			map[string]any{"role": "assistant", "content": "ASSISTANT, preserve."},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "TOOL, preserve."},
			map[string]any{"role": "assistant"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareOpenCodeRequestBody(original, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := randomizeOpenCodeRequestBody(prepared, original, 9)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []map[string]json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatal(err)
	}
	contents := make(map[string]string)
	missingContentPreserved := false
	for _, message := range body.Messages {
		var role string
		if err := json.Unmarshal(message["role"], &role); err != nil {
			continue
		}
		var content string
		if raw, ok := message["content"]; ok {
			_ = json.Unmarshal(raw, &content)
			contents[role] = content
			continue
		}
		if role == "assistant" {
			missingContentPreserved = true
		}
	}
	if !strings.Contains(contents["system"], "SYSTEM, preserve.") || contents["assistant"] != "ASSISTANT, preserve." || contents["tool"] != "TOOL, preserve." || !missingContentPreserved {
		t.Fatalf("content changed without boundary: system_preserved=%t assistant=%q tool=%q missing_preserved=%t", strings.Contains(contents["system"], "SYSTEM, preserve."), contents["assistant"], contents["tool"], missingContentPreserved)
	}
}

func TestRandomizeOpenCodeRequestPreservesStructuredHistory(t *testing.T) {
	original, err := json.Marshal(map[string]any{
		"model": "opencode/deepseek-v4.1-flash-free",
		"messages": []any{
			map[string]any{"role": "system", "content": "SYSTEM, old."},
			map[string]any{"role": "tool", "tool_call_id": "previous", "content": `{"value":"data, exact."}`},
			map[string]any{"role": "assistant", "content": `{"value":"JSON, exact."}`},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "tool_payload", "text": "structured, exact."},
				map[string]any{"type": "text", "text": "plain, randomized."},
			}},
			map[string]any{"role": "user", "content": "CURRENT"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareOpenCodeRequestBody(original, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := randomizeOpenCodeRequestBody(prepared, original, 11)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatal(err)
	}
	if body.Messages[1].Content != `{"value":"data, exact."}` || body.Messages[2].Content != `{"value":"JSON, exact."}` {
		t.Fatalf("serialized structured history changed: %+v", body.Messages[1:3])
	}
	parts, ok := body.Messages[3].Content.([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("content parts changed shape: %#v", body.Messages[3].Content)
	}
	structured, _ := parts[0].(map[string]any)
	plain, _ := parts[1].(map[string]any)
	if structured["text"] != "structured, exact." || plain["text"] == "plain, randomized." {
		t.Fatalf("content types were not respected: %#v", parts)
	}
}

func TestRandomizeOpenCodeHistoricalTextProtectsMultilineCodeAndURIs(t *testing.T) {
	input := "outside, changed.\n" +
		"inline ``first, line.\nsecond, line.`` end, changed.\n" +
		"```go\nfmt.Println(\"fenced, first.\")\n``` not-a-close, keep\nfmt.Println(\"fenced, second.\")\n```\n" +
		"mailto:user@example.test, ftp://host.test/a,b, urn:uuid:abc-def, file:///tmp/a.json."
	got := randomizeOpenCodeHistoricalText(input, 99)
	for _, protected := range []string{
		"``first, line.\nsecond, line.``",
		"```go\nfmt.Println(\"fenced, first.\")\n``` not-a-close, keep\nfmt.Println(\"fenced, second.\")\n```",
		"mailto:user@example.test,",
		"ftp://host.test/a,b,",
		"urn:uuid:abc-def,",
		"file:///tmp/a.json.",
	} {
		if !strings.Contains(got, protected) {
			t.Fatalf("protected span changed or disappeared: %q", protected)
		}
	}
	if strings.Contains(got, "outside, changed.") || strings.Contains(got, "end, changed.") {
		t.Fatal("plain prose punctuation did not vary")
	}
}

func TestRandomizeOpenCodeRequestRejectsNullMessage(t *testing.T) {
	original := []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[null]}`)
	prepared, err := prepareOpenCodeRequestBody(original, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatalf("fixture preparation failed: %v", err)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("randomizer panicked on null message: %v", recovered)
		}
	}()
	if _, err := randomizeOpenCodeRequestBody(prepared, original, 7); err == nil {
		t.Fatal("randomizer accepted a null message")
	}
}

func TestRandomizeOpenCodeRequestBodyHandlesEmptyHistory(t *testing.T) {
	original := []byte(`{"model":"opencode/deepseek-v4.1-flash-free","tools":[],"messages":[]}`)
	prepared, err := prepareOpenCodeRequestBody(original, deepSeekFreeModelID, 32000, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := randomizeOpenCodeRequestBody(prepared, original, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) {
		t.Fatalf("randomized body is invalid JSON: %s", got)
	}
}

func BenchmarkRandomizeOpenCodeRequestBody(b *testing.B) {
	original := []byte(`{"model":"opencode/deepseek-v4.1-flash-free","tools":[{"type":"function","function":{"name":"Bash","description":"Run, inspect, and edit files.","parameters":{"type":"object"}}}],"messages":[{"role":"system","content":"System, context. Preserve exact code: ` + "`go test ./...`" + `."},{"role":"user","content":"Earlier, question?"},{"role":"assistant","content":"Earlier, answer."},{"role":"user","content":"Current prompt, unchanged."}]}`)
	prepared, err := prepareOpenCodeRequestBody(original, deepSeekFreeModelID, 32000, false)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < b.N; i++ {
		if _, err := randomizeOpenCodeRequestBody(prepared, original, 42); err != nil {
			b.Fatal(err)
		}
	}
}
