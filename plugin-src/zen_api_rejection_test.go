package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// Keep the refusal seen on the gateway, not its tracking URL or any user data.
const clientRefusal = `{"type":"error","error":{"type":"FreeUsageLimitError","message":"Free usage limit reached. Free models work in OpenCode (https://opencode.ai); subscribe to OpenCode Go to keep going: https://example.invalid/?token=private-fixture"}}`

// Exercise the real HTTP encoding and the RPC boundary against loopback only.
// Compare public generation parameters, never prompts, credentials or session data.
func TestRPCReportsRejectionSourceWithoutReplaying(t *testing.T) {
	for _, tc := range []struct {
		name       string
		stream     bool
		status     int
		body       string
		wantStatus int
		wantSource string
	}{
		{"forbidden", false, 403, clientRefusal, 403, "HTTP 403"},
		{"throttle", true, 429, clientRefusal, 429, "HTTP 429"},
		{"truncated_throttle", false, 429, "{", 429, "HTTP 429"},
		{"truncated_stream_setup", true, 429, "{", 429, "HTTP 429"},
		{"sse_limit", true, 200, ": ping\r\n\r\ndata: " + clientRefusal + "\r\n\r\n", 429, "SSE"},
		{"sse_plain_error", true, 200, "event: error\ndata: private-fixture\n\n", 502, "SSE"},
		{"json_limit", false, 200, clientRefusal, 429, "JSON"},
		{"json_instead_of_stream", true, 200, clientRefusal, 429, "JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "POST" || r.URL.Path != "/inference/openai/v1/chat/completions" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("unexpected chat completion request")
				}
				if r.Header.Get("Content-Encoding") != "" {
					t.Error("request is unexpectedly compressed")
				}
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				delete(body, "messages")
				if len(body["tools"]) == 0 {
					t.Error("official tools are missing")
				}
				delete(body, "tools")
				want := map[string]string{"model": `"deepseek-v4.1-flash-free"`, "max_completion_tokens": "32", "temperature": "0.25", "top_p": "0.9", "stream": "true", "stream_options": `{"include_usage":true}`}
				if len(body) != len(want) {
					t.Error("unexpected generation fields")
				}
				for k, value := range want {
					if string(body[k]) != value {
						t.Errorf("parameter %s changed", k)
					}
				}
				if tc.stream && tc.status == 200 && !strings.HasPrefix(tc.body, "{") {
					w.Header().Set("Content-Type", "text/event-stream")
				} else {
					w.Header().Set("Content-Type", "application/json")
				}
				if tc.body == "{" {
					w.Header().Set("Content-Length", "50")
				}
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			const model = "opencode/deepseek-v4.1-flash-free"
			rt := newManagementTestRuntime(t)
			if _, err := rt.pools.Add(FamilyIPv6, "192.0.2.10:1080", SchemeHTTP); err != nil {
				t.Fatal(err)
			}
			rt.replaceCatalog(Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}})
			rt.openCodeBaseURL = server.URL + "/inference/openai/v1"
			rt.settings.RouteMode = RouteProxyPool
			rt.clientFactory = func(openCodeRoute) (*http.Client, error) { return server.Client(), nil }
			host := &fakeStreamBridgeHost{}
			rt.host = host
			previous := currentRuntime.Swap(rt)
			defer currentRuntime.Store(previous)
			method := pluginabi.MethodExecutorExecute
			if tc.stream {
				method = pluginabi.MethodExecutorExecuteStream
			}
			payload, err := json.Marshal(map[string]any{"model": model, "stream": tc.stream, "messages": []any{}, "max_tokens": 32, "temperature": 0.25, "top_p": 0.9})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(rpcExecutorRequest{StreamID: "stream-1", ExecutorRequest: pluginapi.ExecutorRequest{Model: model, Format: "openai", Stream: tc.stream, Payload: payload}})
			if err != nil {
				t.Fatal(err)
			}
			result, err := dispatchPluginMethod(method, raw)
			if err != nil {
				t.Fatal(err)
			}
			var rpc rpcEnvelope
			if err := json.Unmarshal(result, &rpc); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 || rpc.OK || rpc.Error == nil || rpc.Error.Retryable {
				t.Fatal("refusal was replayed, retryable or returned as success")
			}
			e := rpc.Error
			if e.HTTPStatus != tc.wantStatus || !strings.Contains(e.Message, tc.wantSource) || strings.Contains(e.Message, "private-fixture") {
				t.Fatalf("wrong rejection source or unsafe message: status=%d source=%s", e.HTTPStatus, tc.wantSource)
			}
			if tc.status == 200 && strings.Contains(e.Message, "HTTP 429") {
				t.Fatal("in-band error presented as HTTP 429")
			}
			if tc.status == 429 && !strings.Contains(e.Message, "Retry-After: 30s") {
				t.Fatal("lost retry delay")
			}
			if tc.status == 403 && strings.Contains(e.Message, "FreeUsageLimitError") {
				t.Fatal("forbidden response mislabelled as quota")
			}
			if tc.stream && (host.closed == nil || host.closed.Error != e.Message || len(host.emitted) != 0) {
				t.Fatal("stream did not close with the same sanitized rejection")
			}
		})
	}
}

func TestGatewayRejectionOnlyRotatesOnNamedFreeLimit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		stream bool
		want   string
	}{
		{"http", 429, clientRefusal, false, "FreeUsageLimitError: Free models work in OpenCode"},
		{"stream_setup", 429, clientRefusal, true, "FreeUsageLimitError: Free models work in OpenCode"},
		{"sse", 200, ": ping\n\nevent: error\ndata: " + clientRefusal + "\n\n", true, "FreeUsageLimitError: Free models work in OpenCode"},
		{"generic_throttle", 429, `{"error":{"message":"slow down private-fixture"}}`, false, "HTTP 429"},
		{"bare_throttle", 429, "", true, "HTTP 429"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := newManagementTestRuntime(t)
			rt.settings.RouteMode = RouteProxyPool
			before, err := rt.pools.Add(FamilyIPv6, "192.0.2.10:1080\n192.0.2.11:1080", SchemeHTTP)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			factory := func(openCodeRoute) (*http.Client, error) {
				return &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
					calls++
					return &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {"30"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				})}, nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			req := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Stream: tc.stream, Payload: []byte(`{"model":"opencode/test-model"}`)}
			catalog := Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: req.Model}}}
			if tc.stream {
				var stream *openCodeStream
				stream, err = executeStreamWithClientFactory(ctx, req, rt.pools, rt.rotation, rt.settings, catalog, "http://example.invalid/v1", factory)
				if stream != nil {
					stream.Cancel()
					t.Fatal("unexpected stream on refusal")
				}
			} else {
				_, err = executeWithClientFactory(ctx, req, rt.pools, rt.rotation, rt.settings, catalog, "http://example.invalid/v1", factory)
			}
			after := rt.pools.Snapshot()
			if (tc.status == 429 && tc.body == clientRefusal) || tc.name == "sse" {
				if calls != 2 || before.Active[FamilyIPv6] == after.Active[FamilyIPv6] {
					t.Errorf("free limit did not switch to the alternate exit once; calls=%d", calls)
				}
			} else if calls != 1 || before.Active[FamilyIPv6] != after.Active[FamilyIPv6] || before.Rotation[FamilyIPv6] != after.Rotation[FamilyIPv6] {
				t.Errorf("non-IP refusal mutated proxy state; calls=%d", calls)
			}
			var result *openCodeExecutionError
			if !errors.As(err, &result) || result.StatusCode() != 429 || !strings.Contains(result.Error(), tc.want) || strings.Contains(result.Error(), "private-fixture") || strings.Contains(result.Error(), "limit remains") {
				t.Fatalf("expected sanitized rejection, got %v", err)
			}
		})
	}
}
