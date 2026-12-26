package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDirectStreamRetriesQuotaBeforeFirstEvent(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.210:1080:u:p\n192.0.2.211:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	if err := store.SetOpenCodeAPIKey("test-only-opencode-key-placeholder"); err != nil {
		t.Fatalf("set API key: %v", err)
	}
	rotation := newRotationManager(store, func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) })
	var proxyHosts []string
	factory := func(proxyURL string) (*http.Client, error) {
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return nil, err
		}
		proxyHosts = append(proxyHosts, parsed.Host)
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			status, body := http.StatusTooManyRequests, `{"error":"FreeUsageLimitError"}`
			if parsed.Host == "192.0.2.211:1080" {
				status = http.StatusOK
				body = "data: {\"id\":\"stream-ok\",\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Stream: true, Payload: []byte(`{"model":"opencode/test-model","stream":true,"messages":[{"role":"user","content":"hello"}]}`)}

	stream, err := executeStreamWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/"}, "http://opencode.test/inference/openai/v1", factory)
	if err != nil {
		t.Fatalf("execute stream: %v", err)
	}
	var output strings.Builder
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatalf("stream chunk error: %v", chunk.Err)
		}
		output.Write(chunk.Payload)
	}
	if len(proxyHosts) != 2 || proxyHosts[0] != "192.0.2.210:1080" || proxyHosts[1] != "192.0.2.211:1080" {
		t.Fatalf("stream proxy sequence = %#v", proxyHosts)
	}
	if !strings.Contains(output.String(), "stream-ok") {
		t.Fatalf("stream output = %q", output.String())
	}
}

func TestDirectStreamDoesNotReplayAfterFirstPayloadAndRotatesForNextRequest(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.220:1080:u:p\n192.0.2.221:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	if err := store.SetOpenCodeAPIKey("test-only-opencode-key-placeholder"); err != nil {
		t.Fatalf("set API key: %v", err)
	}
	rotation := newRotationManager(store, time.Now)
	calls := 0
	factory := func(string) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			body := "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\ndata: {\"error\":\"free usage limit reached\"}\n\n"
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Stream: true, Payload: []byte(`{"model":"opencode/test-model","stream":true}`)}

	stream, err := executeStreamWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/"}, "http://opencode.test/inference/openai/v1", factory)
	if err != nil {
		t.Fatalf("execute stream: %v", err)
	}
	var output strings.Builder
	for chunk := range stream.Chunks {
		output.Write(chunk.Payload)
	}
	if calls != 1 || !strings.Contains(output.String(), "partial") {
		t.Fatalf("stream replayed after client-visible data: calls=%d output=%q", calls, output.String())
	}
	if store.Snapshot().Active[FamilyIPv6] != 1 {
		t.Fatal("late quota did not rotate the proxy for the next request")
	}
}
