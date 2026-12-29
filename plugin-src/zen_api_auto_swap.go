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
func requestWithFreeLimitSwap(ctx context.Context, req pluginapi.ExecutorRequest, body, clientBody []byte, baseURL string, route openCodeRoute, identity openCodeRequestIdentity, clientFactory openCodeClientFactory, pools *poolStore, rotation *RotationManager, sessions *openCodeSessionStore, settings pluginSettings) (*http.Response, openCodeRoute, openCodeContextProfileState, error) {
	if isRotatingSingleProxy(route, settings, pools) {
		return requestViaRotatingProxy(ctx, req, body, clientBody, baseURL, route, identity, clientFactory, sessions)
	}
	profiledBody, profile, err := applyOpenCodeContextProfile(body, clientBody, identity, route, sessions)
	if err != nil {
		return nil, route, profile, err
	}
	response, err := doOpenCodeRequestWithIdentity(ctx, req, profiledBody, baseURL, route, identity, clientFactory)
	if err != nil || response == nil || response.StatusCode != http.StatusTooManyRequests || route.Mode != RouteProxyPool || rotation == nil {
		return response, route, profile, err
	}
	refusal, readErr := readOpenCodeResponse(response.Body)
	response.Body = io.NopCloser(bytes.NewReader(refusal))
	if readErr != nil {
		return response, route, profile, nil
	}
	detail, _ := gatewayDetail(refusal)
	if !isOpenCodeFreeLimit(response.StatusCode, detail) {
		return response, route, profile, nil
	}
	next, ok := alternateFreeRoute(route, identity, pools, rotation, sessions, settings)
	if !ok {
		return response, route, profile, nil
	}
	response.Body.Close()
	nextBody, nextProfile, err := applyOpenCodeContextProfile(body, clientBody, identity, next, sessions)
	if err != nil {
		return nil, next, nextProfile, err
	}
	response, err = doOpenCodeRequestWithIdentity(ctx, req, nextBody, baseURL, next, identity, clientFactory)
	return response, next, nextProfile, err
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
	if err != nil || next.key() == route.key() {
		return route, false
	}
	if sessions != nil && identity.stableSession {
		sessions.AdvanceContextGeneration(identity.sessionID)
	}
	return next, true
}
