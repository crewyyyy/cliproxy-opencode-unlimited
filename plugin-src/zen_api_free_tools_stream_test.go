package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestStreamingExecutorRestoresFragmentedClientToolName(t *testing.T) {
	name := clientToolWireName("Bash")
	events := `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"` + name[:7] + `","arguments":""}}]}}]}` + "\n\n" +
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"name":"` + name[7:] + `","arguments":"{}"}}]}}]}` + "\n\n" +
		"data: [DONE]\n\n"
	factory := func(openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(events)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Stream: true, Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"run"}],"tools":[{"type":"function","function":{"name":"Bash","parameters":{"type":"object"}}}]}`)}
	stream, err := executeStreamWithClientFactory(context.Background(), req, nil, nil, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		output.Write(chunk.Payload)
	}
	if strings.Contains(output.String(), name) || !strings.Contains(output.String(), `"name":"Bash"`) || !strings.Contains(output.String(), `"arguments":"{}"`) {
		t.Fatalf("stream leaked/failed to restore a fragmented tool name: %s", output.String())
	}
}

func TestStreamingExecutorRestoresProfiledToolAfterAutoSwap(t *testing.T) {
	pools, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pools.Add(FamilyIPv6, "192.0.2.31:1080\n192.0.2.32:1080", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err := sessions.GetOrCreate("session:stable-stream-session")
	if err != nil {
		t.Fatal(err)
	}
	first := pools.Snapshot().Pools[FamilyIPv6][0].ID
	var attemptBodies []string
	var responseAlias string
	factory := func(route openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			attemptBodies = append(attemptBodies, string(body))
			if route.Proxy.ID == first {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(clientRefusal)), Request: request}, nil
			}
			var wire struct {
				Tools []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tools"`
			}
			if err := json.Unmarshal(body, &wire); err != nil {
				return nil, err
			}
			for _, tool := range wire.Tools {
				if strings.HasPrefix(tool.Function.Name, "mcp_") {
					responseAlias = tool.Function.Name
					break
				}
			}
			if len(responseAlias) <= 7 {
				return nil, io.ErrUnexpectedEOF
			}
			sessions.AdvanceContextGeneration(sessionID)
			events := `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"` + responseAlias[:7] + `","arguments":""}}]}}]}` + "\n\n" +
				`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"name":"` + responseAlias[7:] + `","arguments":"{}"}}]}}]}` + "\n\n" +
				"data: [DONE]\n\n"
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(events)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Stream: true, Headers: http.Header{"x-session-id": {"stable-stream-session"}}, Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"system","content":"older, context."},{"role":"user","content":"run"}],"tools":[{"type":"function","function":{"name":"Bash","parameters":{"type":"object"}}}]}`)}
	stream, err := executeStreamWithSessionStore(context.Background(), req, pools, newRotationManager(pools, nil), pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, sessions, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		output.Write(chunk.Payload)
	}
	if len(attemptBodies) != 2 || attemptBodies[0] == attemptBodies[1] {
		changedOnSwap := len(attemptBodies) == 2 && attemptBodies[0] != attemptBodies[1]
		t.Fatalf("stream retry profile change failed: attempts=%d changed_on_swap=%t", len(attemptBodies), changedOnSwap)
	}
	if responseAlias == clientToolWireName("Bash") {
		t.Fatal("retry did not use a session-profiled tool alias")
	}
	if strings.Contains(output.String(), responseAlias) || !strings.Contains(output.String(), `"name":"Bash"`) {
		t.Fatalf("stream leaked/failed to restore a profiled tool name: %s", output.String())
	}
	if got := sessions.ContextGeneration(sessionID); got != 2 {
		t.Fatalf("concurrent stream session generation = %d, want 2", got)
	}
}
