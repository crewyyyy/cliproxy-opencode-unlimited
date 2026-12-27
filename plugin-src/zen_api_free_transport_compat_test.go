package main

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestPublicChatUsesNativeV2RequestHeadersAndProject(t *testing.T) {
	identity, err := makeOpenCodeRequestIdentity(pluginapi.ExecutorRequest{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(identity.projectID) {
		t.Fatalf("project ID should be request-scoped 40-character hex, got %q", identity.projectID)
	}
	request, err := buildOpenCodeEmulatorRequest(context.Background(), []byte(`{"model":"deepseek-v4.1-flash-free","stream":true}`), defaultOpenCodeBaseURL, identity)
	if err != nil {
		t.Fatal(err)
	}
	defer request.Body.Close()
	if request.URL.String() != "https://opencode.ai/inference/openai/v1/chat/completions" {
		t.Fatalf("wrong v2 endpoint: %s", request.URL)
	}
	if request.Header.Get("Authorization") != "Bearer public" || request.Header.Get("User-Agent") != "opencode/latest/2.4.5/cli" || request.Header.Get("x-opencode-client") != "cli" {
		t.Fatalf("wrong public upstream identity: %#v", request.Header)
	}
	if request.Header.Get("Content-Encoding") != "" {
		t.Fatalf("request must be plain JSON, got encoding %q", request.Header.Get("Content-Encoding"))
	}
	body, err := io.ReadAll(request.Body)
	if err != nil || !strings.Contains(string(body), `"stream":true`) {
		t.Fatalf("upstream request body is not readable JSON: %q, %v", body, err)
	}
	if request.Method != http.MethodPost {
		t.Fatalf("upstream method = %s", request.Method)
	}
}
