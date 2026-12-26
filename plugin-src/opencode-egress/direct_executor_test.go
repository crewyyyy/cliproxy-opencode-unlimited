package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestDirectExecutorAcceptsOpenAIFormatUsesStoredKeyAndRetriesNextProxy(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.60:1080:proxy-user:proxy-pass\n192.0.2.61:1080:proxy-user:proxy-pass", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	if err := store.SetOpenCodeAPIKey("test-only-opencode-key-placeholder"); err != nil {
		t.Fatalf("set OpenCode API key: %v", err)
	}

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	rotation := newRotationManager(store, func() time.Time { return now })
	var proxyHosts []string
	var requestModels []string
	var requestAuth []string
	factory := func(proxyURL string) (*http.Client, error) {
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return nil, err
		}
		proxyHosts = append(proxyHosts, parsed.Host)
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			var payload map[string]any
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				return nil, err
			}
			requestModels = append(requestModels, payload["model"].(string))
			requestAuth = append(requestAuth, request.Header.Get("Authorization"))
			status, body := http.StatusTooManyRequests, `{"error":"FreeUsageLimitError"}`
			if parsed.Host == "192.0.2.61:1080" {
				status, body = http.StatusOK, `{"id":"success"}`
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{
		Model:   "opencode/test-model",
		Format:  "openai",
		Headers: http.Header{"Authorization": []string{"Bearer downstream-secret"}, "X-Test": []string{"preserve"}},
		Query:   url.Values{"user": []string{"fixture"}},
		Payload: []byte(`{"model":"opencode/test-model","messages":[{"role":"user","content":"hello"}]}`),
	}

	got, err := executeWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/"}, "http://opencode.test/inference/openai/v1", factory)
	if err != nil {
		t.Fatalf("execute model: %v", err)
	}
	if string(got.Payload) != `{"id":"success"}` || len(proxyHosts) != 2 {
		t.Fatalf("response/proxy calls = %s/%d", got.Payload, len(proxyHosts))
	}
	if proxyHosts[0] != "192.0.2.60:1080" || proxyHosts[1] != "192.0.2.61:1080" {
		t.Fatalf("proxy was not swapped in order: %q", proxyHosts)
	}
	if requestModels[0] != "test-model" || requestModels[1] != "test-model" {
		t.Fatalf("upstream models = %#v", requestModels)
	}
	for _, auth := range requestAuth {
		if auth != "Bearer test-only-opencode-key-placeholder" {
			t.Fatalf("upstream Authorization = %q", auth)
		}
	}
}
