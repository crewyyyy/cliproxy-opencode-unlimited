package main

import (
	"net/http"
	"sync/atomic"
	"testing"
)

type closeTrackingRoundTripper struct {
	closed atomic.Int32
}

func (*closeTrackingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, nil
}

func (r *closeTrackingRoundTripper) CloseIdleConnections() {
	r.closed.Add(1)
}

func TestOpenCodeTransportPoolCachesByRouteAndClosesIdleClients(t *testing.T) {
	factoryCalls := 0
	created := make([]*closeTrackingRoundTripper, 0, 3)
	pool := newOpenCodeTransportPool(func(route openCodeRoute) (*http.Client, error) {
		factoryCalls++
		transport := &closeTrackingRoundTripper{}
		created = append(created, transport)
		return &http.Client{Transport: transport}, nil
	})
	direct := openCodeRoute{Mode: RouteDirect}
	proxyA := openCodeRoute{Mode: RouteProxyPool, Proxy: ProxyEntry{ID: "proxy-a", Scheme: SchemeHTTP}}
	proxyB := openCodeRoute{Mode: RouteProxyPool, Proxy: ProxyEntry{ID: "proxy-b", Scheme: SchemeHTTP}}
	firstDirect, err := pool.ClientFor(direct)
	if err != nil {
		t.Fatalf("create direct client: %v", err)
	}
	againDirect, err := pool.ClientFor(direct)
	if err != nil {
		t.Fatalf("reuse direct client: %v", err)
	}
	firstProxyA, err := pool.ClientFor(proxyA)
	if err != nil {
		t.Fatalf("create proxy A client: %v", err)
	}
	firstProxyB, err := pool.ClientFor(proxyB)
	if err != nil {
		t.Fatalf("create proxy B client: %v", err)
	}
	if firstDirect != againDirect || firstDirect == firstProxyA || firstProxyA == firstProxyB || factoryCalls != 3 {
		t.Fatalf("route clients were not isolated/reused: factory calls=%d", factoryCalls)
	}
	pool.CloseIdleConnections()
	for _, transport := range created {
		if transport.closed.Load() != 1 {
			t.Fatalf("idle close calls = %d, want 1", transport.closed.Load())
		}
	}
	newProxyA, err := pool.ClientFor(proxyA)
	if err != nil {
		t.Fatalf("recreate proxy A client: %v", err)
	}
	if newProxyA == firstProxyA || factoryCalls != 4 {
		t.Fatal("closed route client was not discarded before reuse")
	}
}
