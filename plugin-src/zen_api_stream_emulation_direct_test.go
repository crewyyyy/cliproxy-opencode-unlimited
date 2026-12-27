package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDirectStreamDoesNotRequireProxyPoolOrRotationManager(t *testing.T) {
	factory := func(route openCodeRoute) (*http.Client, error) {
		if route.Mode != RouteDirect {
			t.Fatalf("stream used route %#v", route)
		}
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			body := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\\n\\ndata: [DONE]\\n\\n"
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/free", Format: "openai", Stream: true, Payload: []byte(`{"model":"opencode/free","stream":true,"messages":[]}`)}
	stream, err := executeStreamWithClientFactory(context.Background(), request, nil, nil, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: request.Model}}}, "http://opencode.test/v1", factory)
	if err != nil {
		t.Fatalf("execute direct stream without proxy dependencies: %v", err)
	}
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatalf("stream error: %v", chunk.Err)
		}
	}
}

func TestProxyPoolStreamDeliversSuccessfulStreamOnce(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.210:1080:u:p\n192.0.2.211:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	rotation := newRotationManager(store, func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) })
	var proxyHosts []string
	var requestHeaders []http.Header
	factory := func(route openCodeRoute) (*http.Client, error) {
		if route.Mode != RouteProxyPool {
			return nil, errors.New("unexpected direct route")
		}
		proxyHosts = append(proxyHosts, route.Proxy.Host+":"+strconv.Itoa(int(route.Proxy.Port)))
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			requestHeaders = append(requestHeaders, request.Header.Clone())
			body := "data: {\"id\":\"stream-ok\",\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Stream: true, Payload: []byte(`{"model":"opencode/test-model","stream":true,"messages":[{"role":"user","content":"hello"}]}`)}

	stream, err := executeStreamWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/test-model"}}}, "http://opencode.test/inference/openai/v1", factory)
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
	if len(proxyHosts) != 1 || proxyHosts[0] != "192.0.2.210:1080" {
		t.Fatalf("stream proxy sequence = %#v", proxyHosts)
	}
	if !strings.Contains(output.String(), "stream-ok") {
		t.Fatalf("stream output = %q", output.String())
	}
	if len(requestHeaders) != 1 || requestHeaders[0].Get("Content-Type") != "application/json" {
		t.Fatal("expected one upstream JSON request")
	}
}

func TestStreamRequestMatchesCapturedOpenCodeEnvelope(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.218:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	var capturedURL string
	var capturedHeader http.Header
	var capturedBody []byte
	var capturedClose bool
	duplicatePath := filepath.Join(t.TempDir(), "duplicate-request.json")
	t.Setenv("OPENCODE_REQUEST_DUPLICATE_PATH", duplicatePath)
	factory := func(openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			capturedURL = request.URL.String()
			capturedHeader = request.Header.Clone()
			capturedClose = request.Close
			capturedBody, err = io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			responseBody := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(responseBody)), Request: request}, nil
		})}, nil
	}
	const model = "deepseek-v4.1-flash-free"
	request := pluginapi.ExecutorRequest{Model: "opencode/" + model, Format: "openai", Stream: true, Query: url.Values{"beta": {"true"}}, Payload: []byte(`{"model":"opencode/` + model + `","max_tokens":128000,"reasoning_effort":"medium","stream":true,"tools":[{"type":"function","function":{"name":"fixture_tool","parameters":{"type":"object"}}}]}`)}
	catalog := Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/" + model, MaxCompletionTokens: 32000}}}
	stream, err := executeStreamWithClientFactory(context.Background(), request,
		store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, catalog,
		"https://opencode.test/inference/openai/v1", factory)
	if err != nil {
		t.Fatalf("execute stream: %v", err)
	}
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatalf("stream chunk: %v", chunk.Err)
		}
	}
	if capturedURL != "https://opencode.test/inference/openai/v1/chat/completions" {
		t.Fatalf("upstream URL = %q", capturedURL)
	}
	if capturedHeader.Get("Content-Type") != "application/json" || capturedHeader.Get("Content-Encoding") != "" {
		t.Fatalf("request content headers = %#v", capturedHeader)
	}
	if capturedHeader.Get("Accept") != "" || capturedClose {
		t.Fatal("OpenCode fetch request has unexpected explicit Accept or close header")
	}
	if capturedHeader.Get("Authorization") != "Bearer public" || capturedHeader.Get("User-Agent") != "opencode/latest/2.4.5/cli" {
		t.Fatal("OpenCode protocol headers changed")
	}
	body := capturedBody
	duplicate, err := os.ReadFile(duplicatePath)
	if err != nil || !bytes.Equal(duplicate, body) {
		t.Fatalf("saved request duplicate does not match the outgoing JSON body: err=%v", err)
	}
	duplicateInfo, err := os.Stat(duplicatePath)
	if err != nil {
		t.Fatalf("stat saved request duplicate: %v", err)
	}
	if duplicateInfo.Mode().Perm() != 0o600 {
		t.Fatalf("saved request duplicate permissions = %o, want 600", duplicateInfo.Mode().Perm())
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if got["model"] != model || got["stream"] != true || got["max_completion_tokens"] != float64(32000) {
		t.Fatalf("request model, streaming, or output limit mismatch")
	}
	if _, ok := got["max_tokens"]; ok {
		t.Fatal("legacy max_tokens was sent instead of max_completion_tokens")
	}
	if got["reasoning_effort"] != "medium" {
		t.Fatalf("caller reasoning_effort was changed: %#v", got["reasoning_effort"])
	}
	if options, ok := got["stream_options"].(map[string]any); !ok || options["include_usage"] != true {
		t.Fatal("stream usage options are missing")
	}
	if tools, ok := got["tools"].([]any); !ok || len(tools) != 14 {
		t.Fatal("caller and official tool definitions were not sent")
	}
}

func TestProxyPoolStreamReturnsSanitizedLateErrorWithoutReplay(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.220:1080:u:p\n192.0.2.221:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	rotation := newRotationManager(store, time.Now)
	calls := 0
	factory := func(openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			body := "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\ndata: " + clientRefusal + "\n\n"
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Stream: true, Payload: []byte(`{"model":"opencode/test-model","stream":true}`)}

	stream, err := executeStreamWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/test-model"}}}, "http://opencode.test/inference/openai/v1", factory)
	if err != nil {
		t.Fatalf("execute stream: %v", err)
	}
	var output strings.Builder
	var streamErr error
	for chunk := range stream.Chunks {
		output.Write(chunk.Payload)
		if chunk.Err != nil {
			streamErr = chunk.Err
		}
	}
	if calls != 1 || strings.Count(output.String(), "partial") != 1 || strings.Contains(output.String(), "private-fixture") {
		t.Fatal("partial output was replayed or the raw error was forwarded")
	}
	if streamErr == nil || !strings.Contains(streamErr.Error(), "FreeUsageLimitError") || strings.Contains(streamErr.Error(), "private-fixture") {
		t.Fatalf("late rejection not preserved safely: %v", streamErr)
	}
	if store.Snapshot().Active[FamilyIPv6] != 0 {
		t.Fatal("late rejection changed the selected proxy")
	}
}
