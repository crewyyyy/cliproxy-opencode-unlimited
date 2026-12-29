package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestRotatingProxyGenerationAdvancesAcrossFreshExitRetries(t *testing.T) {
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
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	var bodies []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			attempts++
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			bodies = append(bodies, string(body))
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
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Headers: http.Header{"x-session-id": {"rotating-proxy-session"}}, Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ping"}]}`)}
	response, err := executeWithSessionStore(context.Background(), req, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool, RotatingProxy: true}, sessions, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatalf("fresh mobile exit should succeed: %v", err)
	}
	if attempts != 3 || !strings.Contains(string(response.Payload), "pong") {
		t.Fatalf("attempts=%d response=%s", attempts, response.Payload)
	}
	if len(bodies) != 3 || bodies[0] == bodies[1] || bodies[1] == bodies[2] {
		firstChanged := len(bodies) == 3 && bodies[0] != bodies[1]
		secondChanged := len(bodies) == 3 && bodies[1] != bodies[2]
		t.Fatalf("fresh-exit profile advances failed: attempts=%d first_changed=%t second_changed=%t", len(bodies), firstChanged, secondChanged)
	}
	if store.Snapshot().Active[FamilyIPv4] != 0 {
		t.Fatal("rotating single endpoint changed saved proxy selection")
	}
	sessionID, err := sessions.GetOrCreate("session:rotating-proxy-session")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessions.ContextGeneration(sessionID); got != 2 {
		t.Fatalf("context generation after two retries = %d, want 2", got)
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
