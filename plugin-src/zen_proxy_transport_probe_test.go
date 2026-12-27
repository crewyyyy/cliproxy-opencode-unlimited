package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestProbeProxyReportsActualEgressFamily(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.IsAbs() || r.URL.Host != "ip-check.test" {
			t.Errorf("probe did not use selected HTTP proxy: target=%q", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"ip":"2001:db8::44"}`)
	}))
	defer proxy.Close()
	parsed, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatalf("parse local test proxy: %v", err)
	}
	port, err := strconv.ParseUint(parsed.Port(), 10, 16)
	if err != nil {
		t.Fatalf("parse local proxy port: %v", err)
	}
	entry := ProxyEntry{ID: "test-node", Host: parsed.Hostname(), Port: uint16(port), Scheme: SchemeHTTP, EgressFamily: FamilyIPv6}
	got, err := probeProxy(context.Background(), "http://ip-check.test/ip", entry, FamilyIPv6)
	if err != nil {
		t.Fatalf("probe selected proxy: %v", err)
	}
	if got.ExitIP != "2001:db8::44" || !got.FamilyMatch || got.ID != entry.ID {
		t.Fatalf("probe result = %#v", got)
	}
}

func TestEgressFamilyMismatchIsReported(t *testing.T) {
	if egressFamilyMatches("198.51.100.10", FamilyIPv6) {
		t.Fatal("IPv4 exit unexpectedly matched IPv6 pool")
	}
	if !egressFamilyMatches("198.51.100.10", FamilyIPv4) {
		t.Fatal("IPv4 exit did not match IPv4 pool")
	}
}
