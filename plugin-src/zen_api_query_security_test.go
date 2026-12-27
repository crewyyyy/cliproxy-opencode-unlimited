package main

import (
	"net/url"
	"testing"
)

func TestOpenCodeURLHasNoQueryParameters(t *testing.T) {
	got, err := openCodeChatCompletionsURL("https://opencode.test/inference/openai/v1")
	if err != nil {
		t.Fatalf("build OpenCode URL: %v", err)
	}
	parsed, err := url.Parse(got)
	if err != nil {
		t.Fatalf("parse OpenCode URL: %v", err)
	}
	if parsed.RawQuery != "" || parsed.Path != "/inference/openai/v1/chat/completions" {
		t.Fatalf("OpenCode API URL = %q", parsed.String())
	}
}
