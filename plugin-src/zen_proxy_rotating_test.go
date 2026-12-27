package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestRotatingSingleProxyTriesFreshExitsUntilOneSucceeds(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(FamilyIPv4, "192.0.2.21:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SelectFamily(FamilyIPv4); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	factory := func(route openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			attempts++
			if !request.Close {
				t.Fatal("rotating proxy request reused a connection instead of obtaining a new exit")
			}
			if attempts < 3 {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(clientRefusal)), Request: request}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"pong"}}]}`)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ping"}]}`)}
	response, err := executeWithClientFactory(context.Background(), req, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool, RotatingProxy: true}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatalf("fresh mobile exit should succeed: %v", err)
	}
	if attempts != 3 || !strings.Contains(string(response.Payload), "pong") {
		t.Fatalf("attempts=%d response=%s", attempts, response.Payload)
	}
	if store.Snapshot().Active[FamilyIPv4] != 0 {
		t.Fatal("rotating single endpoint changed saved proxy selection")
	}
}

func TestRotatingSingleProxyStopsAfterThreeNamedLimits(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(FamilyIPv4, "192.0.2.21:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SelectFamily(FamilyIPv4); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	factory := func(route openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			attempts++
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(clientRefusal)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ping"}]}`)}
	_, err = executeWithClientFactory(context.Background(), req, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool, RotatingProxy: true}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err == nil || attempts != 3 {
		t.Fatalf("unbounded retries or missing error: attempts=%d err=%v", attempts, err)
	}
}

func TestRotatingSingleProxyDoesNotRetryGeneric429(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(FamilyIPv4, "192.0.2.21:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SelectFamily(FamilyIPv4); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	factory := func(route openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			attempts++
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"generic throttle"}}`)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ping"}]}`)}
	_, err = executeWithClientFactory(context.Background(), req, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool, RotatingProxy: true}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err == nil || attempts != 1 {
		t.Fatalf("generic 429 was retried: attempts=%d err=%v", attempts, err)
	}
}
