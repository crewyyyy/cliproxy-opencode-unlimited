package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenCodeRequestEmulatorPreservesToolsWithoutSystemPrompt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/inference/openai/v1/chat/completions" {
			t.Fatalf("request = %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer public" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("User-Agent") != openCodeNativeUserAgent {
			t.Fatalf("user-agent = %q", r.Header.Get("User-Agent"))
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("body: %v", err)
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("json: %v", err)
		}
		if _, ok := payload["system"]; ok {
			t.Fatal("emulator injected a system prompt")
		}
		if len(payload["tools"].([]any)) != 2 {
			t.Fatalf("tools = %#v", payload["tools"])
		}
		if payload["model"] != "deepseek-v4.1-flash-free" {
			t.Fatalf("model = %#v", payload["model"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	identity := openCodeRequestIdentity{
		sessionID: "ses_0123456789abcdef0123456789",
		projectID: "fixture-project",
		affinity:  "ses_0123456789abcdef0123456789",
	}
	body := []byte(`{"model":"deepseek-v4.1-flash-free","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"read_file"}},{"type":"function","function":{"name":"shell"}}],"stream":true}`)
	request, err := buildOpenCodeEmulatorRequest(context.Background(), body, server.URL+"/inference/openai/v1", identity)
	if err != nil {
		t.Fatalf("build emulator request: %v", err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("emulator request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if !strings.Contains(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("content-type = %q", response.Header.Get("Content-Type"))
	}
}
