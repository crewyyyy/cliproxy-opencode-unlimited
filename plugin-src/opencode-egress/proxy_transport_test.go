package main

import (
	"net/http"
	"net/url"
	"testing"
)

func TestNewProxyHTTPClientBuildsSOCKS5Dialer(t *testing.T) {
	entry := ProxyEntry{Host: "proxy.example", Port: 1080, Username: "user", Password: "pass", Scheme: SchemeSOCKS5}
	proxyURL, err := proxyURL(entry, SchemeSOCKS5)
	if err != nil {
		t.Fatalf("build proxy URL: %v", err)
	}
	client, err := newProxyHTTPClient(proxyURL)
	if err != nil {
		t.Fatalf("build SOCKS5 client: %v", err)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.DialContext == nil || transport.Proxy != nil {
		t.Fatalf("SOCKS5 transport = %#v", client.Transport)
	}
}

func TestNewProxyHTTPClientUsesEncodedHTTPProxyCredentials(t *testing.T) {
	entry := ProxyEntry{Host: "proxy.example", Port: 8080, Username: "user@corp", Password: "p:/@ss", Scheme: SchemeHTTP}
	proxyURL, err := proxyURL(entry, SchemeHTTP)
	if err != nil {
		t.Fatalf("build proxy URL: %v", err)
	}
	client, err := newProxyHTTPClient(proxyURL)
	if err != nil {
		t.Fatalf("build HTTP client: %v", err)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", client.Transport)
	}
	request, err := http.NewRequest(http.MethodGet, "https://opencode.test", nil)
	if err != nil {
		t.Fatalf("build probe request: %v", err)
	}
	got, err := transport.Proxy(request)
	if err != nil {
		t.Fatalf("resolve request proxy: %v", err)
	}
	if got == nil || got.Host != "proxy.example:8080" {
		t.Fatalf("selected proxy = %#v", got)
	}
	if got.User == nil {
		t.Fatal("proxy credentials are missing from transport URL")
	}
	password, ok := got.User.Password()
	if got.User.Username() != "user@corp" || !ok || password != "p:/@ss" {
		t.Fatal("proxy credentials were not round-tripped through URL encoding")
	}
	if _, err := url.Parse(proxyURL); err != nil {
		t.Fatalf("proxy URL is invalid: %v", err)
	}
}
