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

func TestExecuteDoesNotRotateOnUnauthorizedResponse(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.230:1080:u:p\n192.0.2.231:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	rotation := newRotationManager(store, time.Now)
	factory := func(openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"invalid_api_key"}`)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Payload: []byte(`{"model":"opencode/test-model"}`)}
	if _, err := executeWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/test-model"}}}, "http://opencode.test/v1", factory); err == nil {
		t.Fatal("unauthorized OpenCode response returned no error")
	}
	if store.Snapshot().Active[FamilyIPv6] != 0 || store.Snapshot().Rotation[FamilyIPv6].FailedHops != 0 {
		t.Fatal("unauthorized response rotated or counted the proxy as a quota failure")
	}
}

func TestExecuteKeepsFamilySnapshotDuringConcurrentPanelSwitch(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv4, "192.0.2.242:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add IPv4 pool: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.240:1080:u:p\n192.0.2.241:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add IPv6 pool: %v", err)
	}
	rotation := newRotationManager(store, func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) })
	var proxyHosts []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		proxyURL, err := proxyURL(route.Proxy, route.Proxy.Scheme)
		if err != nil {
			return nil, err
		}
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return nil, err
		}
		proxyHosts = append(proxyHosts, parsed.Host)
		if len(proxyHosts) == 1 {
			if _, err := store.SelectFamily(FamilyIPv4); err != nil {
				return nil, err
			}
		}
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			status, body := http.StatusOK, `{"id":"success"}`
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Payload: []byte(`{"model":"opencode/test-model"}`)}
	_, err = executeWithClientFactory(context.Background(), request, store, rotation, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/test-model"}}}, "http://opencode.test/v1", factory)
	if err != nil {
		t.Fatalf("execute model: %v", err)
	}
	if len(proxyHosts) != 1 || proxyHosts[0] != "192.0.2.240:1080" {
		t.Fatalf("request changed egress family mid-flight: %#v", proxyHosts)
	}
	if store.Snapshot().ActiveFamily != FamilyIPv4 {
		t.Fatal("panel family selection was not applied for subsequent requests")
	}
}
