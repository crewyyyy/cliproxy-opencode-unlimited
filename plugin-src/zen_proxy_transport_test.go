package main

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestHTTPProxyConnectHandshakeUsesRequestDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for proxy fixture: %v", err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		accepted <- conn
		reader := bufio.NewReader(conn)
		for {
			line, err := reader.ReadString('\n')
			if err != nil || line == "\r\n" {
				return
			}
		}
	}()
	client, err := newProxyHTTPClient("http://" + listener.Addr().String())
	if err != nil {
		t.Fatalf("create HTTP proxy client: %v", err)
	}
	transport := client.Transport.(*http.Transport)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		_, err := transport.DialTLSContext(ctx, "tcp", "opencode.ai:443")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("silent CONNECT proxy unexpectedly succeeded")
		}
		if time.Since(start) > 500*time.Millisecond {
			t.Fatalf("silent CONNECT proxy blocked for %s past request deadline", time.Since(start))
		}
	case <-time.After(500 * time.Millisecond):
		select {
		case conn := <-accepted:
			_ = conn.Close()
		default:
		}
		t.Fatal("CONNECT handshake did not honor the request deadline")
	}
}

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
	if !ok || transport.DialContext == nil || transport.DialTLSContext == nil || transport.Proxy == nil {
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
	request, err := http.NewRequest(http.MethodGet, "http://opencode.test", nil)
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
