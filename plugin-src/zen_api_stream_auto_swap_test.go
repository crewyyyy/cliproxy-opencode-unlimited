package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestStreamPreludeFreeLimitSwapsBeforeSendingOutput(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.10:1080\n192.0.2.11:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	first := store.Snapshot().Pools[FamilyIPv6][0].ID
	var used []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		used = append(used, route.Proxy.ID)
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			body := "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"pong\"}}]}\n\ndata: [DONE]\n\n"
			if route.Proxy.ID == first {
				body = "event: error\ndata: " + clientRefusal + "\n\n"
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Stream: true, Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ping"}]}`)}
	stream, err := executeStreamWithClientFactory(context.Background(), req, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatalf("stream prelude rejection was not retried on alternate exit: %v", err)
	}
	var output strings.Builder
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		output.Write(chunk.Payload)
	}
	if len(used) != 2 || used[0] == used[1] || !strings.Contains(output.String(), "pong") || strings.Contains(output.String(), "FreeUsageLimitError") {
		t.Fatalf("stream did not swap before output: routes=%v output=%q", used, output.String())
	}
}
