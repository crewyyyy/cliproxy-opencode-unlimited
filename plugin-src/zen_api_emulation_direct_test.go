package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestProxyPoolExecutorSendsSuccessfulRequestOnce(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.60:1080:proxy-user:proxy-pass\n192.0.2.61:1080:proxy-user:proxy-pass", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	rotation := newRotationManager(store, func() time.Time { return now })
	var proxyHosts []string
	var requestModels []string
	var requestHeaders []http.Header
	factory := func(route openCodeRoute) (*http.Client, error) {
		if route.Mode != RouteProxyPool {
			return nil, errors.New("unexpected direct route")
		}
		proxyHosts = append(proxyHosts, route.Proxy.Host+":"+strconv.Itoa(int(route.Proxy.Port)))
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			var payload map[string]any
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				return nil, err
			}
			requestModels = append(requestModels, payload["model"].(string))
			requestHeaders = append(requestHeaders, request.Header.Clone())
			status, body := http.StatusOK, `{"id":"success"}`
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	sessionID := "ses_" + strings.Repeat("A", 26)
	request := pluginapi.ExecutorRequest{
		Model:  "opencode/test-model",
		Format: "openai",
		Headers: http.Header{
			"Authorization":         []string{"Bearer downstream-secret"},
			"X-OpenCode-Session-Id": []string{sessionID},
			"X-OpenCode-Project":    []string{"fixture-project"},
			"X-Session-Affinity":    []string{"fixture-affinity"},
		},
		Query:   url.Values{"user": []string{"fixture"}},
		Payload: []byte(`{"model":"opencode/test-model","messages":[{"role":"user","content":"hello"}]}`),
	}

	got, err := executeWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/test-model"}}}, "http://opencode.test/inference/openai/v1", factory)
	if err != nil {
		t.Fatalf("execute model: %v", err)
	}
	if string(got.Payload) != `{"id":"success"}` || len(proxyHosts) != 1 {
		t.Fatalf("response/proxy calls = %s/%d", got.Payload, len(proxyHosts))
	}
	if proxyHosts[0] != "192.0.2.60:1080" {
		t.Fatalf("unexpected proxy selection: %q", proxyHosts)
	}
	if requestModels[0] != "test-model" {
		t.Fatalf("upstream models = %#v", requestModels)
	}
	if len(requestHeaders) != 1 {
		t.Fatalf("captured headers = %d, want one attempt", len(requestHeaders))
	}
	for _, headers := range requestHeaders {
		if got := headers.Get("Authorization"); got != "Bearer public" {
			t.Fatalf("upstream Authorization = %q, want native public credential", got)
		}
		if got := headers.Get("User-Agent"); got != "opencode/latest/2.4.5/cli" {
			t.Fatalf("upstream User-Agent = %q", got)
		}
		if headers.Get("Content-Encoding") != "" || headers.Get("Accept") != "" {
			t.Fatalf("OpenCode transport headers = %#v", headers)
		}
	}
	if requestHeaders[0].Get("X-OpenCode-Session-Id") != sessionID {
		t.Fatal("unexpected session identifier")
	}
	for _, headers := range requestHeaders {
		if headers.Get("X-OpenCode-Project") != "fixture-project" || headers.Get("X-OpenCode-Client") != "cli" || headers.Get("X-Session-Affinity") != "fixture-affinity" || headers.Get("X-OpenCode-Session") != "fixture-affinity" || headers.Get("X-Session-Id") != "fixture-affinity" {
			t.Fatalf("OpenCode request identity headers = %#v", headers)
		}
	}
}
