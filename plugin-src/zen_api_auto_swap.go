package main

import (
	"bytes"
	"context"
	"io"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// requestWithFreeLimitSwap makes at most one alternate attempt. A generic 429
// is not evidence that the exit IP was limited; only the named free-tier
// refusal can advance the existing proxy pool's cooldown-managed rotation.
func requestWithFreeLimitSwap(ctx context.Context, req pluginapi.ExecutorRequest, body []byte, baseURL string, route openCodeRoute, identity openCodeRequestIdentity, clientFactory openCodeClientFactory, pools *poolStore, rotation *RotationManager, sessions *openCodeSessionStore, settings pluginSettings) (*http.Response, openCodeRoute, error) {
	if isRotatingSingleProxy(route, settings, pools) {
		return requestViaRotatingProxy(ctx, req, body, baseURL, route, identity, clientFactory)
	}
	response, err := doOpenCodeRequestWithIdentity(ctx, req, body, baseURL, route, identity, clientFactory)
	if err != nil || response == nil || response.StatusCode != http.StatusTooManyRequests || route.Mode != RouteProxyPool || rotation == nil {
		return response, route, err
	}
	refusal, readErr := readOpenCodeResponse(response.Body)
	response.Body = io.NopCloser(bytes.NewReader(refusal))
	if readErr != nil {
		return response, route, nil
	}
	detail, _ := gatewayDetail(refusal)
	if !isOpenCodeFreeLimit(response.StatusCode, detail) {
		return response, route, nil
	}
	next, ok := alternateFreeRoute(route, identity, pools, rotation, sessions, settings)
	if !ok {
		return response, route, nil
	}
	response.Body.Close()
	response, err = doOpenCodeRequestWithIdentity(ctx, req, body, baseURL, next, identity, clientFactory)
	return response, next, err
}

func alternateFreeRoute(route openCodeRoute, identity openCodeRequestIdentity, pools *poolStore, rotation *RotationManager, sessions *openCodeSessionStore, settings pluginSettings) (openCodeRoute, bool) {
	if route.Mode != RouteProxyPool || rotation == nil {
		return route, false
	}
	decision, err := rotation.rotateAfterQuota(route.Proxy.EgressFamily, route.Proxy.ID)
	if err != nil || !decision.Retry {
		return route, false
	}
	if sessions != nil && identity.stableSession {
		if err := sessions.UnbindRoute(identity.sessionID, route.key()); err != nil {
			return route, false
		}
	}
	next, err := resolveSessionOpenCodeRoute(settings, pools, identity.sessionID, identity.stableSession, sessions)
	return next, err == nil && next.key() != route.key()
}
