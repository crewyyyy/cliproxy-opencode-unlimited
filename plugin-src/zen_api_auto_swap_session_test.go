package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestAutoSwapAdvancesOnlyFailedStableSessionGeneration(t *testing.T) {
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
	var bodies []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		used = append(used, route.Proxy.ID)
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			bodies = append(bodies, string(body))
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
	_, err = executeWithSessionStore(context.Background(), req, pools, newRotationManager(pools, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, sessions, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatal(err)
	}
	if len(used) != 3 || used[0] == used[1] || used[1] != used[2] {
		t.Fatalf("stable session did not keep its successful proxy: %v", used)
	}
	if len(bodies) != 3 || bodies[0] == bodies[1] || bodies[1] != bodies[2] {
		changedOnSwap := len(bodies) == 3 && bodies[0] != bodies[1]
		stableAfterSwap := len(bodies) == 3 && bodies[1] == bodies[2]
		t.Fatalf("body profile stability failed: requests=%d changed_on_swap=%t stable_after_swap=%t", len(bodies), changedOnSwap, stableAfterSwap)
	}
	if route, ok := sessions.RouteKey(other); !ok || route != (openCodeRoute{Mode: RouteProxyPool, Proxy: pools.Snapshot().Pools[FamilyIPv6][0]}).key() {
		t.Fatal("another session was unbound")
	}
	stableSessionID, err := sessions.GetOrCreate("session:stable-test-session")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessions.ContextGeneration(stableSessionID); got != 1 {
		t.Fatalf("failed stable session generation = %d, want 1", got)
	}
	if got := sessions.ContextGeneration(other); got != 0 {
		t.Fatalf("unrelated session generation = %d, want 0", got)
	}
}

func TestContextGenerationAdvancesOnlyForItsSession(t *testing.T) {
	path := t.TempDir() + "/sessions.json"
	store, err := newOpenCodeSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	first := "ses_" + strings.Repeat("A", 26)
	second := "ses_" + strings.Repeat("B", 26)
	if got := store.ContextGeneration(first); got != 0 {
		t.Fatalf("initial generation = %d, want 0", got)
	}
	if got := store.AdvanceContextGeneration(first); got != 1 {
		t.Fatalf("advanced generation = %d, want 1", got)
	}
	if got := store.AdvanceContextGeneration(first); got != 2 {
		t.Fatalf("second generation = %d, want 2", got)
	}
	if got := store.ContextGeneration(second); got != 0 {
		t.Fatalf("unrelated session generation = %d, want 0", got)
	}
	reloaded, err := newOpenCodeSessionStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.ContextGeneration(first); got != 0 {
		t.Fatalf("generation persisted across process state reload: got %d, want 0", got)
	}
	var nilStore *openCodeSessionStore
	if got := nilStore.AdvanceContextGeneration(first); got != 0 {
		t.Fatalf("nil store generation = %d, want 0", got)
	}
	if got := store.AdvanceContextGeneration("invalid"); got != 0 {
		t.Fatalf("invalid session generation = %d, want 0", got)
	}
}
