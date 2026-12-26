package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestRefreshCatalogUsesSelectedHTTPProxy(t *testing.T) {
	const body = `{"data":[{"id":"gpt-5.5","name":"GPT 5.5","type":"chat","api":{"chat_completions":{"base_url":"https://opencode.ai/inference/openai/v1"}}}]}`
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "opencode.test" || r.URL.Path != "/inference/v1/models" {
			t.Errorf("proxy request target = %q, want absolute opencode.test models URL", r.URL.String())
		}
		if r.Header.Get("Authorization") != "Bearer test-only-opencode-key-placeholder" {
			t.Error("catalog request omitted the locally configured API key")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatalf("parse test proxy URL: %v", err)
	}
	port, err := strconv.ParseUint(proxyURL.Port(), 10, 16)
	if err != nil {
		t.Fatalf("parse test proxy port: %v", err)
	}
	entry := ProxyEntry{Host: proxyURL.Hostname(), Port: uint16(port), Scheme: SchemeHTTP, EgressFamily: FamilyIPv6}

	got, err := refreshCatalog(context.Background(), "http://opencode.test/inference/v1/models", entry, "opencode/", "test-only-opencode-key-placeholder")
	if err != nil {
		t.Fatalf("refresh catalog through proxy: %v", err)
	}
	if len(got.Models) != 1 || got.Models[0].ID != "opencode/gpt-5.5" {
		t.Fatalf("refreshed models = %#v", got.Models)
	}
}

func TestRefreshCatalogDoesNotFallBackToDirectConnection(t *testing.T) {
	entry := ProxyEntry{Host: "127.0.0.1", Port: 1, Scheme: SchemeHTTP, EgressFamily: FamilyIPv4}
	if _, err := refreshCatalog(context.Background(), "http://opencode.test/inference/v1/models", entry, "opencode/"); err == nil {
		t.Fatal("catalog refresh succeeded with an unavailable selected proxy")
	}
}
