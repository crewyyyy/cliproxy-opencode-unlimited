package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDirectExecutorDoesNotRequireProxyPoolOrRotationManager(t *testing.T) {
	calls := 0
	factory := func(route openCodeRoute) (*http.Client, error) {
		if route.Mode != RouteDirect {
			t.Fatalf("direct request used route %#v", route)
		}
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/free", Format: "openai", Payload: []byte(`{"model":"opencode/free","messages":[]}`)}
	_, err := executeWithClientFactory(context.Background(), request, nil, nil, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: request.Model}}}, "http://opencode.test/v1", factory)
	if err != nil {
		t.Fatalf("execute without proxy dependencies: %v", err)
	}
	if calls != 1 {
		t.Fatalf("upstream calls = %d, want one", calls)
	}
}

func TestDirectRouteDoesNotRequireProxyPool(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	calls := 0
	factory := func(route openCodeRoute) (*http.Client, error) {
		calls++
		if route.Mode != RouteDirect {
			t.Fatalf("direct request used route %#v", route)
		}
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{
		Model:   "opencode/test-model",
		Format:  "openai",
		Payload: []byte(`{"model":"opencode/test-model","messages":[{"role":"user","content":"hello"}]}`),
	}
	_, err = executeWithClientFactory(context.Background(), request, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/test-model"}}}, "http://opencode.test/inference/openai/v1", factory)
	if err != nil {
		t.Fatalf("execute direct route: %v", err)
	}
	if calls != 1 {
		t.Fatalf("client factory calls = %d, want 1", calls)
	}
}

func TestProxyPoolRouteUsesActiveProxy(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.60:1080:user:pass", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	route, err := resolveOpenCodeRoute(pluginSettings{RouteMode: RouteProxyPool}, store)
	if err != nil {
		t.Fatalf("resolve pool route: %v", err)
	}
	if route.Mode != RouteProxyPool || route.Proxy.EgressFamily != FamilyIPv6 || route.Proxy.Host != "192.0.2.60" {
		t.Fatalf("resolved pool route = %#v", route)
	}
}

func TestProxyPoolRouteUsesSelectedIPv4Proxy(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv4, "192.0.2.50:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add IPv4 proxy: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "[2001:db8::50]:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add IPv6 proxy: %v", err)
	}
	if _, err := store.SelectFamily(FamilyIPv4); err != nil {
		t.Fatalf("select IPv4 family: %v", err)
	}
	route, err := resolveOpenCodeRoute(pluginSettings{RouteMode: RouteProxyPool}, store)
	if err != nil {
		t.Fatalf("resolve selected IPv4 route: %v", err)
	}
	if route.Proxy.EgressFamily != FamilyIPv4 || route.Proxy.Host != "192.0.2.50" {
		t.Fatalf("selected route = %#v, want the IPv4 proxy", route)
	}
}
