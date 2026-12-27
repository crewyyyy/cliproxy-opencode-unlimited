package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestAutoSwapRebindsOnlyTheFailedStableSession(t *testing.T) {
	pools, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pools.Add(FamilyIPv6, "192.0.2.10:1080\n192.0.2.11:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	other := "ses_" + strings.Repeat("B", 26)
	first := pools.Snapshot().Pools[FamilyIPv6][0].ID
	if err := sessions.BindRoute(other, openCodeRoute{Mode: RouteProxyPool, Proxy: pools.Snapshot().Pools[FamilyIPv6][0]}.key()); err != nil {
		t.Fatal(err)
	}
	var used []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		used = append(used, route.Proxy.ID)
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			if route.Proxy.ID == first {
				return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(clientRefusal)), Request: request}, nil
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"pong"}}]}`)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Headers: http.Header{"x-session-id": {"stable-test-session"}}, Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ping"}]}`)}
	_, err = executeWithSessionStore(context.Background(), req, pools, newRotationManager(pools, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, sessions, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatal(err)
	}
	if len(used) != 2 || used[0] == used[1] {
		t.Fatalf("stable session stuck on failed proxy: %v", used)
	}
	if route, ok := sessions.RouteKey(other); !ok || route != (openCodeRoute{Mode: RouteProxyPool, Proxy: pools.Snapshot().Pools[FamilyIPv6][0]}).key() {
		t.Fatal("another session was unbound")
	}
}
