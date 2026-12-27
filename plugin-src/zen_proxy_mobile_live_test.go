package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Opt-in: use a captured, successful OpenCode CLI request to isolate the
// inference transport from request shaping. Both inputs stay outside the repo.
func TestLiveMobileProxyPreservesOfficialCLIRequest(t *testing.T) {
	rawProxy, fixturePath := os.Getenv("OPENCODE_TEST_PROXY_URL"), os.Getenv("OPENCODE_TEST_CAPTURE_PATH")
	if rawProxy == "" || fixturePath == "" {
		t.Skip("requires an explicit live proxy and a captured CLI request")
	}
	proxy, err := url.Parse(rawProxy)
	if err != nil { t.Fatal(err) }
	port, err := strconv.Atoi(proxy.Port())
	if err != nil { t.Fatal(err) }
	var fixture struct {
		URL string `json:"url"`
		Headers map[string]string `json:"headers"`
		Body string `json:"body"`
	}
	data, err := os.ReadFile(fixturePath)
	if err != nil { t.Fatal(err) }
	if err := json.Unmarshal(data, &fixture); err != nil { t.Fatal(err) }
	user, password := "", ""
	if proxy.User != nil {
		user = proxy.User.Username()
		password, _ = proxy.User.Password()
	}
	route := openCodeRoute{Mode: RouteProxyPool, Proxy: ProxyEntry{Host: proxy.Hostname(), Port: uint16(port), Username: user, Password: password, Scheme: SchemeHTTP, EgressFamily: FamilyIPv4}}
	client, err := newOpenCodeHTTPClient(route)
	if err != nil { t.Fatal(err) }
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, fixture.URL, strings.NewReader(fixture.Body))
	if err != nil { t.Fatal(err) }
	for name, value := range fixture.Headers { request.Header.Set(name, value) }
	request.Header.Set("Authorization", "Bearer public")
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil { t.Fatalf("official CLI request through mobile proxy failed: %v", err) }
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil { t.Fatal(err) }
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), "pong") {
		t.Fatalf("official CLI request through mobile proxy: HTTP %d, free_limit=%v, bytes=%d", response.StatusCode, strings.Contains(string(body), "FreeUsageLimitError"), len(body))
	}
}
