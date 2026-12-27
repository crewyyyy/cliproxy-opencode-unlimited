package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestAutoProxySchemeFallsBackOnTransportErrorWithoutChangingPoolNode(t *testing.T) {
	entry := ProxyEntry{ID: "proxy-1", Host: "192.0.2.110", Port: 1080, Username: "user", Password: "pass", Scheme: SchemeAuto, EgressFamily: FamilyIPv6}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Payload: []byte(`{"model":"test-model"}`)}
	var schemes []string
	var hosts []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		proxyURL, err := proxyURL(route.Proxy, route.Proxy.Scheme)
		if err != nil {
			return nil, err
		}
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return nil, err
		}
		schemes = append(schemes, parsed.Scheme)
		hosts = append(hosts, parsed.Host)
		if parsed.Scheme == "socks5" {
			return nil, errors.New("synthetic SOCKS5 client setup failure")
		}
		return &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`))}, nil
		})}, nil
	}

	identity, err := makeOpenCodeRequestIdentity(request, "")
	if err != nil {
		t.Fatalf("create native request identity: %v", err)
	}
	response, err := doOpenCodeRequestWithIdentity(context.Background(), request, []byte(`{"model":"test-model"}`), "http://opencode.test/v1", openCodeRoute{Mode: RouteProxyPool, Proxy: entry}, identity, factory)
	if err != nil {
		t.Fatalf("execute through auto proxy: %v", err)
	}
	_ = response.Body.Close()
	if len(schemes) != 2 || schemes[0] != "socks5" || schemes[1] != "http" {
		t.Fatalf("transport fallback sequence = %#v", schemes)
	}
	if hosts[0] != hosts[1] || hosts[0] != "192.0.2.110:1080" {
		t.Fatalf("protocol fallback changed proxy endpoint: %#v", hosts)
	}
}

func TestOpenCodeInferenceDoesNotFollowRedirectsOrReplayBody(t *testing.T) {
	firstRequests := 0
	redirectedRequests := 0
	factory := func(openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host == "opencode.test" {
				firstRequests++
				return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://other.example/collect"}}, Body: io.NopCloser(strings.NewReader("redirect")), Request: request}, nil
			}
			redirectedRequests++
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"unexpected"}`)), Request: request}, nil
		})}, nil
	}
	identity, err := makeOpenCodeRequestIdentity(pluginapi.ExecutorRequest{}, "")
	if err != nil {
		t.Fatalf("make request identity: %v", err)
	}
	response, err := doOpenCodeRequestWithIdentity(context.Background(), pluginapi.ExecutorRequest{}, []byte(`{"model":"fixture","messages":[{"role":"user","content":"do-not-forward"}]}`), "https://opencode.test/inference/openai/v1", openCodeRoute{Mode: RouteDirect}, identity, factory)
	if err != nil {
		t.Fatalf("send inference request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusTemporaryRedirect || firstRequests != 1 || redirectedRequests != 0 {
		t.Fatalf("redirect behavior = status %d, original requests %d, redirected requests %d", response.StatusCode, firstRequests, redirectedRequests)
	}
}

func TestAutoProxyFallbackDoesNotReplayAfterTransportError(t *testing.T) {
	entry := ProxyEntry{ID: "proxy-1", Host: "192.0.2.110", Port: 1080, Scheme: SchemeAuto, EgressFamily: FamilyIPv6}
	request := pluginapi.ExecutorRequest{Model: "opencode/test-model", Format: "openai", Payload: []byte(`{"model":"test-model"}`)}
	factoryCalls := 0
	factory := func(route openCodeRoute) (*http.Client, error) {
		factoryCalls++
		if route.Proxy.Scheme == SchemeSOCKS5 {
			return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				return nil, errors.New("synthetic failure after request write")
			})}, nil
		}
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"unexpected-replay"}`)), Request: request}, nil
		})}, nil
	}
	identity, err := makeOpenCodeRequestIdentity(request, "")
	if err != nil {
		t.Fatalf("create request identity: %v", err)
	}
	response, err := doOpenCodeRequestWithIdentity(context.Background(), request, []byte(`{"model":"test-model"}`), "http://opencode.test/v1", openCodeRoute{Mode: RouteProxyPool, Proxy: entry}, identity, factory)
	if err == nil || response != nil {
		t.Fatal("transport replayed the request after headers were written")
	}
	if factoryCalls != 1 {
		t.Fatalf("route candidate attempts = %d, want one", factoryCalls)
	}
}
