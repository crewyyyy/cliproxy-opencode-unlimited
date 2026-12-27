package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDispatchFreeModelRequestWithoutStoredKey(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.253:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	var authorization string
	var userAgent string
	runtime := &pluginRuntime{
		settings:        pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect},
		pools:           store,
		rotation:        newRotationManager(store, nil),
		catalog:         Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/deepseek-v4.1-flash-free"}}},
		openCodeBaseURL: "http://opencode.test/inference/openai/v1",
		clientFactory: func(openCodeRoute) (*http.Client, error) {
			return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				authorization = request.Header.Get("Authorization")
				userAgent = request.Header.Get("User-Agent")
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"rpc-free-ok"}`)), Request: request}, nil
			})}, nil
		},
	}
	currentRuntime.Store(runtime)
	t.Cleanup(func() { currentRuntime.Store(nil) })

	request := rpcExecutorRequest{ExecutorRequest: pluginapi.ExecutorRequest{
		Model:   "opencode/deepseek-v4.1-flash-free",
		Format:  "openai",
		Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"hello"}]}`),
	}}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal executor request: %v", err)
	}
	result, err := dispatchPluginMethod(pluginabi.MethodExecutorExecute, raw)
	if err != nil {
		t.Fatalf("dispatch executor: %v", err)
	}
	var envelope rpcEnvelope
	if err := json.Unmarshal(result, &envelope); err != nil {
		t.Fatalf("decode executor envelope: %v", err)
	}
	if !envelope.OK || envelope.Error != nil {
		t.Fatalf("free-model RPC result = %#v, want success without stored key", envelope)
	}
	var response pluginapi.ExecutorResponse
	if err := json.Unmarshal(envelope.Result, &response); err != nil || string(response.Payload) != `{"id":"rpc-free-ok"}` {
		t.Fatalf("free-model RPC response = %#v, err=%v", response, err)
	}
	if authorization != "Bearer public" || userAgent != "opencode/latest/2.4.5/cli" {
		t.Fatalf("free-model request headers = authorization %q user-agent %q", authorization, userAgent)
	}
}
