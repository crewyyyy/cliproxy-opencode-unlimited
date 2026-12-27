package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDispatchSelfRouteExecutesNormalizedOpenAIRequestOffline(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference/openai/v1/chat/completions" {
			t.Errorf("upstream path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer public" || r.Header.Get("User-Agent") != "opencode/latest/2.4.5/cli" || r.Header.Get("x-opencode-session-id") == "" {
			t.Error("plugin did not emulate native OpenCode free headers")
		}
		if r.Header.Get("Content-Encoding") != "" {
			t.Error("upstream request is unexpectedly compressed")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if !strings.Contains(string(body), `"model":"test-model"`) {
			t.Errorf("upstream model was not prefix-stripped: %s", body)
		}
		_, _ = w.Write([]byte(`{"id":"offline-success"}`))
	}))
	defer upstream.Close()

	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.250:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	var proxyURLSeen string
	runtime := &pluginRuntime{
		settings:        pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool},
		pools:           store,
		rotation:        newRotationManager(store, nil),
		openCodeBaseURL: upstream.URL + "/inference/openai/v1",
		clientFactory: func(route openCodeRoute) (*http.Client, error) {
			proxyURL, err := proxyURL(route.Proxy, route.Proxy.Scheme)
			if err != nil {
				return nil, err
			}
			parsed, err := url.Parse(proxyURL)
			if err != nil {
				return nil, err
			}
			proxyURLSeen = parsed.Host
			return upstream.Client(), nil
		},
	}
	currentRuntime.Store(runtime)
	t.Cleanup(func() { currentRuntime.Store(nil) })
	runtime.replaceCatalog(Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/test-model"}}, FreeOnly: true})

	routeBody, err := json.Marshal(pluginapi.ModelRouteRequest{RequestedModel: "opencode/test-model"})
	if err != nil {
		t.Fatalf("marshal route request: %v", err)
	}
	routeRaw, err := dispatchPluginMethod(pluginabi.MethodModelRoute, routeBody)
	if err != nil {
		t.Fatalf("dispatch model route: %v", err)
	}
	var routeEnvelope rpcEnvelope
	if err := json.Unmarshal(routeRaw, &routeEnvelope); err != nil {
		t.Fatalf("decode route envelope: %v", err)
	}
	var route pluginapi.ModelRouteResponse
	if err := json.Unmarshal(routeEnvelope.Result, &route); err != nil || !route.Handled || route.TargetKind != pluginapi.ModelRouteTargetSelf {
		t.Fatalf("model route = %#v, err=%v", route, err)
	}

	executorBody, err := json.Marshal(rpcExecutorRequest{ExecutorRequest: pluginapi.ExecutorRequest{
		Model:   "opencode/test-model",
		Format:  "openai",
		Payload: []byte(`{"model":"opencode/test-model","messages":[{"role":"user","content":"hello"}]}`),
	}})
	if err != nil {
		t.Fatalf("marshal executor request: %v", err)
	}
	executorRaw, err := dispatchPluginMethod(pluginabi.MethodExecutorExecute, executorBody)
	if err != nil {
		t.Fatalf("dispatch executor request: %v", err)
	}
	var executorEnvelope rpcEnvelope
	if err := json.Unmarshal(executorRaw, &executorEnvelope); err != nil {
		t.Fatalf("decode executor envelope: %v", err)
	}
	var response pluginapi.ExecutorResponse
	if err := json.Unmarshal(executorEnvelope.Result, &response); err != nil || string(response.Payload) != `{"id":"offline-success"}` {
		t.Fatalf("executor response = %#v, err=%v", response, err)
	}
	if proxyURLSeen != "192.0.2.250:1080" {
		t.Fatalf("executor did not select the configured proxy: %q", proxyURLSeen)
	}
}
