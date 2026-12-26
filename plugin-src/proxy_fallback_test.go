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
	factory := func(proxyURL string) (*http.Client, error) {
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return nil, err
		}
		schemes = append(schemes, parsed.Scheme)
		hosts = append(hosts, parsed.Host)
		return &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			if parsed.Scheme == "socks5" {
				return nil, errors.New("synthetic SOCKS5 handshake failure")
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`))}, nil
		})}, nil
	}

	response, err := doOpenCodeRequest(context.Background(), request, []byte(`{"model":"test-model"}`), "http://opencode.test/v1", "test-only-opencode-key-placeholder", entry, factory)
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
