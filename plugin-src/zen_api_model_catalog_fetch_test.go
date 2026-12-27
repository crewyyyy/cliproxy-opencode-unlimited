package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestRefreshCatalogUsesSelectedHTTPProxyAndNativeFreeHeaders(t *testing.T) {
	const body = `{"data":[{"id":"free-chat","name":"Free Chat","type":"chat","cost":{"text":{"input":{"price":0},"output":{"price":0}}},"api":{"chat_completions":{"base_url":"https://opencode.ai/inference/openai/v1"}}}]}`
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "opencode.test" || r.URL.Path != "/inference/v1/models" {
			t.Errorf("proxy request target = %q, want absolute opencode.test models URL", r.URL.String())
		}
		if r.Header.Get("Authorization") != "Bearer public" {
			t.Error("catalog request did not use OpenCode's public free credential")
		}
		if r.Header.Get("User-Agent") != "opencode/latest/2.4.5/cli" || r.Header.Get("x-opencode-session-id") == "" || len(r.Header.Get("x-opencode-project")) != 40 || r.Header.Get("x-opencode-client") != "cli" {
			t.Errorf("catalog request is missing native OpenCode identity headers: %#v", r.Header)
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

	got, err := refreshCatalog(context.Background(), "http://opencode.test/inference/v1/models", entry, "opencode/")
	if err != nil {
		t.Fatalf("refresh catalog through proxy: %v", err)
	}
	if !catalogContainsModel(got, "opencode/free-chat") || !catalogContainsModel(got, "opencode/deepseek-v4.1-flash-free") {
		t.Fatalf("refreshed models = %#v", got.Models)
	}
}

func TestRefreshCatalogDoesNotFallBackToDirectConnection(t *testing.T) {
	entry := ProxyEntry{Host: "127.0.0.1", Port: 1, Scheme: SchemeHTTP, EgressFamily: FamilyIPv4}
	if _, err := refreshCatalog(context.Background(), "http://opencode.test/inference/v1/models", entry, "opencode/"); err == nil {
		t.Fatal("catalog refresh succeeded with an unavailable selected proxy")
	}
}
