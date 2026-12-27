package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestConfigurePluginLoadsRuntimeSettingsAndProtectedState(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := filepath.Join(t.TempDir(), "plugin-data")
	configYAML := []byte("model_prefix: oc/\ndata_dir: " + dataDir + "\n")
	raw, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	if err := configurePlugin(raw); err != nil {
		t.Fatalf("configure plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get configured runtime: %v", err)
	}
	if runtime.settings.ModelPrefix != "oc/" || runtime.settings.DataDir != dataDir {
		t.Fatalf("runtime settings = %#v", runtime.settings)
	}
	if got := runtime.pools.Snapshot().ActiveFamily; got != FamilyIPv6 {
		t.Fatalf("runtime active family = %q, want ipv6", got)
	}
}

func TestRuntimeReconfigurationReusesSessionAndPoolStateWriters(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := t.TempDir()
	configure := func() {
		t.Helper()
		configYAML := []byte("data_dir: " + dataDir + "\nroute_mode: direct\n")
		lifecycle, err := json.Marshal(map[string]any{"config_yaml": configYAML})
		if err != nil {
			t.Fatalf("marshal config: %v", err)
		}
		if err := configurePlugin(lifecycle); err != nil {
			t.Fatalf("configure runtime: %v", err)
		}
	}
	configure()
	oldRuntime, err := getCurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	configure()
	newRuntime, err := getCurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	lateID, err := oldRuntime.sessionIDs.GetOrCreate("late-write-from-old-runtime")
	if err != nil {
		t.Fatalf("write session from old runtime: %v", err)
	}
	newID, err := newRuntime.sessionIDs.GetOrCreate("late-write-from-old-runtime")
	if err != nil || newID != lateID {
		t.Fatalf("reconfigured runtime produced different session ID: %q, err=%v", newID, err)
	}
	if _, err := oldRuntime.pools.Add(FamilyIPv4, "192.0.2.41:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("write proxy pool from old runtime: %v", err)
	}
	if len(newRuntime.pools.Snapshot().Pools[FamilyIPv4]) != 1 {
		t.Fatal("reconfigured runtime lost a proxy-pool mutation from the prior runtime")
	}
}

func TestRuntimeConfigRouteModeChangeInvalidatesSessionBindings(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := t.TempDir()
	configure := func(mode string) {
		t.Helper()
		configYAML := []byte("data_dir: " + dataDir + "\nroute_mode: " + mode + "\n")
		lifecycle, err := json.Marshal(map[string]any{"config_yaml": configYAML})
		if err != nil {
			t.Fatalf("marshal config: %v", err)
		}
		if err := configurePlugin(lifecycle); err != nil {
			t.Fatalf("configure route mode %s: %v", mode, err)
		}
	}
	configure("proxy_pool")
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get runtime: %v", err)
	}
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.31:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	sessionID, err := runtime.sessionIDs.GetOrCreate("config-route-change")
	if err != nil {
		t.Fatalf("create session identity: %v", err)
	}
	active, err := activeProxy(runtime.pools.Snapshot(), FamilyIPv6)
	if err != nil {
		t.Fatalf("get active proxy: %v", err)
	}
	if err := runtime.sessionIDs.BindRoute(sessionID, (openCodeRoute{Mode: RouteProxyPool, Proxy: active}).key()); err != nil {
		t.Fatalf("bind route: %v", err)
	}
	configure("direct")
	runtime, err = getCurrentRuntime()
	if err != nil {
		t.Fatalf("get reconfigured runtime: %v", err)
	}
	if _, ok := runtime.sessionIDs.RouteKey(sessionID); ok {
		t.Fatal("route-mode config change left a stale proxy binding")
	}
}

func TestRuntimeCatalogSnapshotIsIsolatedFromCallerMutation(t *testing.T) {
	runtime := &pluginRuntime{}
	runtime.replaceCatalog(Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/gpt-5.5"}}, FreeOnly: true})
	first := runtime.currentCatalog()
	first.Models[0].ID = "changed"
	second := runtime.currentCatalog()
	if second.Models[0].ID != "opencode/gpt-5.5" {
		t.Fatalf("caller mutated runtime catalog: %#v", second.Models)
	}
}

func TestConfigurePluginLoadsPersistedCatalogAtStartup(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := t.TempDir()
	want := Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/cached-model"}}, UpdatedAt: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC), FreeOnly: true}
	if err := saveCatalogCache(filepath.Join(dataDir, "catalog.json"), want); err != nil {
		t.Fatalf("save catalog fixture: %v", err)
	}
	configYAML := []byte("data_dir: " + dataDir + "\n")
	raw, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	if err := configurePlugin(raw); err != nil {
		t.Fatalf("configure plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get configured runtime: %v", err)
	}
	got := runtime.currentCatalog()
	if !catalogContainsModel(got, "opencode/cached-model") || !catalogContainsModel(got, "opencode/deepseek-v4.1-flash-free") || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("startup catalog = %#v, want cached model plus free DeepSeek fallback", got)
	}
}

func TestDirectRuntimeStartsWithMalformedProxyStateWithoutOverwritingIt(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := t.TempDir()
	statePath := filepath.Join(dataDir, "state.json")
	if err := os.WriteFile(statePath, []byte("not valid state"), 0o600); err != nil {
		t.Fatalf("write malformed state fixture: %v", err)
	}
	lifecycle, err := json.Marshal(map[string]any{"config_yaml": []byte("data_dir: " + dataDir + "\nroute_mode: direct\n")})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := configurePlugin(lifecycle); err != nil {
		t.Fatalf("configure direct runtime: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get runtime: %v", err)
	}
	state, err := os.ReadFile(statePath)
	if err != nil || string(state) != "not valid state" {
		t.Fatalf("malformed proxy state was altered: %q, err=%v", state, err)
	}
	runtime.clientFactory = func(route openCodeRoute) (*http.Client, error) {
		if route.Mode != RouteDirect {
			return nil, fmt.Errorf("request did not use direct route")
		}
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/deepseek-v4.1-flash-free", Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[]}`)}
	if _, err := executeWithSessionStore(context.Background(), request, runtime.pools, runtime.rotation, runtime.settings, runtime.sessionIDs, runtime.currentCatalog(), runtime.openCodeBaseURL, runtime.clientFactory); err != nil {
		t.Fatalf("execute using direct route: %v", err)
	}
}

func TestDirectRuntimeStartsWhenLegacyProxyStateCannotBeMigrated(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataRoot := t.TempDir()
	dataDir := filepath.Join(dataRoot, "plugin-data")
	legacyDir := filepath.Join(dataRoot, "opencode-egress")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatalf("create legacy state directory: %v", err)
	}
	legacyPath := filepath.Join(legacyDir, "state.json")
	if err := os.WriteFile(legacyPath, []byte("not valid state"), 0o600); err != nil {
		t.Fatalf("write malformed legacy state: %v", err)
	}
	lifecycle, err := json.Marshal(map[string]any{"config_yaml": []byte("data_dir: " + dataDir + "\nroute_mode: direct\n")})
	if err != nil {
		t.Fatal(err)
	}
	if err := configurePlugin(lifecycle); err != nil {
		t.Fatalf("configure direct runtime: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil || runtime.poolError == "" {
		t.Fatalf("direct runtime pool error = %q, err=%v", runtime.poolError, err)
	}
	legacy, err := os.ReadFile(legacyPath)
	if err != nil || string(legacy) != "not valid state" {
		t.Fatalf("legacy proxy state was altered: %q, err=%v", legacy, err)
	}
}

func TestRuntimeRefreshCatalogUsesDirectRouteWithoutProxyPool(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	runtime := &pluginRuntime{
		settings:    pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect},
		pools:       store,
		rotation:    newRotationManager(store, nil),
		catalogPath: filepath.Join(t.TempDir(), "catalog.json"),
		clientFactory: func(route openCodeRoute) (*http.Client, error) {
			if route.Mode != RouteDirect {
				t.Fatalf("catalog refresh route = %#v, want direct", route)
			}
			return &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				body := `{"data":[{"id":"deepseek-v4.1-flash-free","name":"DeepSeek V4.1 Flash 1214 Free","type":"chat","cost":{"text":{"input":{"price":0},"output":{"price":0}}},"api":{"chat-completions":{}}}]}`
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			})}, nil
		},
	}
	if err := runtime.refreshCatalog(context.Background()); err != nil {
		t.Fatalf("refresh catalog over direct route: %v", err)
	}
	if !catalogContainsModel(runtime.currentCatalog(), "opencode/deepseek-v4.1-flash-free") {
		t.Fatal("direct catalog route did not publish the free DeepSeek model")
	}
}

func TestRuntimePersistsOpenCodeSessionIdentityWithoutPersistingSeed(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := t.TempDir()
	configYAML := []byte("data_dir: " + dataDir + "\nroute_mode: direct\n")
	lifecycle, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	const sessionSeed = "claude-session-persist-fixture"
	var capturedSessionIDs []string
	configure := func() {
		if err := configurePlugin(lifecycle); err != nil {
			t.Fatalf("configure plugin: %v", err)
		}
		runtime, err := getCurrentRuntime()
		if err != nil {
			t.Fatalf("get runtime: %v", err)
		}
		runtime.clientFactory = func(route openCodeRoute) (*http.Client, error) {
			if route.Mode != RouteDirect {
				return nil, fmt.Errorf("request did not use direct route")
			}
			return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				capturedSessionIDs = append(capturedSessionIDs, request.Header.Get("x-opencode-session-id"))
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`)), Request: request}, nil
			})}, nil
		}
	}
	call := func() {
		raw, err := json.Marshal(rpcExecutorRequest{ExecutorRequest: pluginapi.ExecutorRequest{
			Model:   "opencode/deepseek-v4.1-flash-free",
			Format:  "openai",
			Headers: http.Header{"x-claude-code-session-id": {sessionSeed}},
			Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"ignored"}]}`),
		}})
		if err != nil {
			t.Fatalf("marshal executor request: %v", err)
		}
		result, err := dispatchPluginMethod(pluginabi.MethodExecutorExecute, raw)
		if err != nil {
			t.Fatalf("dispatch executor: %v", err)
		}
		var envelope rpcEnvelope
		if err := json.Unmarshal(result, &envelope); err != nil || !envelope.OK {
			t.Fatalf("executor response = %#v, err=%v", envelope, err)
		}
	}
	configure()
	call()
	first := capturedSessionIDs[len(capturedSessionIDs)-1]
	call()
	if capturedSessionIDs[len(capturedSessionIDs)-1] != first {
		t.Fatal("same logical Claude session received different OpenCode IDs")
	}
	configure()
	call()
	if capturedSessionIDs[len(capturedSessionIDs)-1] != first {
		t.Fatal("OpenCode session ID changed after plugin runtime reload")
	}
	state, err := os.ReadFile(filepath.Join(dataDir, "session-identities.json"))
	if err != nil {
		t.Fatalf("read session identity state: %v", err)
	}
	if strings.Contains(string(state), sessionSeed) {
		t.Fatal("raw inbound session seed was persisted")
	}
}

func TestRuntimeReusesHTTPConnectionForSameRoute(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	var connections atomic.Int32
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ok"}`)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	dataDir := t.TempDir()
	configYAML := []byte("data_dir: " + dataDir + "\nroute_mode: direct\n")
	lifecycle, err := json.Marshal(map[string]any{"config_yaml": configYAML})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	if err := configurePlugin(lifecycle); err != nil {
		t.Fatalf("configure plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get runtime: %v", err)
	}
	runtime.openCodeBaseURL = server.URL
	for attempt := 0; attempt < 2; attempt++ {
		request, err := json.Marshal(rpcExecutorRequest{ExecutorRequest: pluginapi.ExecutorRequest{
			Model:   "opencode/deepseek-v4.1-flash-free",
			Format:  "openai",
			Headers: http.Header{"x-claude-code-session-id": {"connection-reuse-session"}},
			Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[]}`),
		}})
		if err != nil {
			t.Fatalf("marshal executor request: %v", err)
		}
		result, err := dispatchPluginMethod(pluginabi.MethodExecutorExecute, request)
		if err != nil {
			t.Fatalf("dispatch executor request: %v", err)
		}
		var envelope rpcEnvelope
		if err := json.Unmarshal(result, &envelope); err != nil || !envelope.OK {
			t.Fatalf("executor response = %#v, err=%v", envelope, err)
		}
	}
	if requests.Load() != 2 || connections.Load() != 1 {
		t.Fatalf("upstream requests/connections = %d/%d, want 2/1", requests.Load(), connections.Load())
	}
}
