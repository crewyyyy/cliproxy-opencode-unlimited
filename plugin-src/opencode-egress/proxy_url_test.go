package main

import (
	"net/url"
	"testing"
)

func TestProxyURLEncodesCredentialsAndIPv6Host(t *testing.T) {
	entry := ProxyEntry{Host: "2001:db8::1", Port: 1080, Username: "user@ops", Password: "p:ss", Scheme: SchemeAuto}
	raw, err := proxyURL(entry, SchemeSOCKS5)
	if err != nil {
		t.Fatalf("build SOCKS5 proxy URL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse generated proxy URL: %v", err)
	}
	username := parsed.User.Username()
	password, _ := parsed.User.Password()
	if parsed.Scheme != "socks5" || parsed.Host != "[2001:db8::1]:1080" || username != "user@ops" || password != "p:ss" {
		t.Fatalf("generated proxy URL fields are wrong: scheme=%q host=%q user=%q password=%q", parsed.Scheme, parsed.Host, username, password)
	}
}

func TestProxyURLCanForceHTTPForAutoEntries(t *testing.T) {
	entry := ProxyEntry{Host: "proxy.example", Port: 8080, Username: "alice", Password: "secret", Scheme: SchemeAuto}
	raw, err := proxyURL(entry, SchemeHTTP)
	if err != nil {
		t.Fatalf("build HTTP proxy URL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse generated proxy URL: %v", err)
	}
	if parsed.Scheme != "http" || parsed.Host != "proxy.example:8080" {
		t.Fatalf("generated HTTP proxy URL = %q", raw)
	}
}
