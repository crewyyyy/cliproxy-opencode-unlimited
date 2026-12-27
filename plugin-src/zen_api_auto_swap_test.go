package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestFreeLimitRotatesProxyAndRetriesOnce(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.10:1080\n192.0.2.11:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	before := store.Snapshot()
	first := before.Pools[FamilyIPv6][before.Active[FamilyIPv6]].ID
	var used []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		used = append(used, route.Proxy.ID)
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			if route.Proxy.ID == first {
				return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"30"}}, Body: io.NopCloser(strings.NewReader(clientRefusal)), Request: request}, nil
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"pong"}}]}`)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ping"}]}`)}
	result, err := executeWithClientFactory(context.Background(), req, store, newRotationManager(store, func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatalf("alternative proxy should succeed: %v", err)
	}
	if !strings.Contains(string(result.Payload), "pong") {
		t.Fatalf("wrong response: %s", result.Payload)
	}
	if len(used) != 2 || used[0] == used[1] || store.Snapshot().Active[FamilyIPv6] == before.Active[FamilyIPv6] {
		t.Fatalf("no alternate proxy retry: routes=%v", used)
	}
}

func TestGeneric429DoesNotSwapProxy(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.10:1080\n192.0.2.11:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	before := store.Snapshot()
	calls := 0
	factory := func(openCodeRoute) (*http.Client, error) {
		calls++
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"slow down"}}`)), Request: request}, nil
		})}, nil
	}
	model := "opencode/test-free"
	_, err = executeWithClientFactory(context.Background(), pluginapi.ExecutorRequest{Model: model, Payload: []byte(`{"messages":[{"role":"user","content":"ping"}]}`)}, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	var rejection *openCodeExecutionError
	if !errors.As(err, &rejection) || rejection.StatusCode() != 429 || calls != 1 || store.Snapshot().Active[FamilyIPv6] != before.Active[FamilyIPv6] {
		t.Fatalf("generic 429 changed route or error: calls=%d err=%v", calls, err)
	}
}
