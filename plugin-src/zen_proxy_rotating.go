package main

import (
	"bytes"
	"context"
	"io"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const rotatingProxyMaxAttempts = 3

// A provider-managed rotating proxy can keep the same endpoint while issuing
// a new exit IP for each TCP connection. It is not a pool of static proxies.
func isRotatingSingleProxy(route openCodeRoute, settings pluginSettings, pools *poolStore) bool {
	if !settings.RotatingProxy || route.Mode != RouteProxyPool || pools == nil {
		return false
	}
	entries := pools.Snapshot().Pools[route.Proxy.EgressFamily]
	return len(entries) == 1 && entries[0].ID == route.Proxy.ID
}

func requestViaRotatingProxy(ctx context.Context, req pluginapi.ExecutorRequest, body []byte, baseURL string, route openCodeRoute, identity openCodeRequestIdentity, clientFactory openCodeClientFactory) (*http.Response, openCodeRoute, error) {
	route.fresh = true
	for attempt := 0; attempt < rotatingProxyMaxAttempts; attempt++ {
		response, err := doOpenCodeRequestWithIdentity(ctx, req, body, baseURL, route, identity, clientFactory)
		if err != nil || response == nil || response.StatusCode != http.StatusTooManyRequests {
			return response, route, err
		}
		refusal, readErr := readOpenCodeResponse(response.Body)
		response.Body = io.NopCloser(bytes.NewReader(refusal))
		if readErr != nil {
			return response, route, nil
		}
		detail, _ := gatewayDetail(refusal)
		if !isOpenCodeFreeLimit(response.StatusCode, detail) || attempt+1 >= rotatingProxyMaxAttempts {
			return response, route, nil
		}
		response.Body.Close()
	}
	return nil, route, ctx.Err()
}
