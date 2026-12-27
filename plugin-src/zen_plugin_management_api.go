package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	managementBase = "/v0/management/plugins/" + pluginID
	resourceBase   = "/v0/resource/plugins/" + pluginID
)

type managementRoute struct {
	Method string
	Path   string
}

type managementResource struct {
	Path        string
	Menu        string
	Description string
}

type managementRegistrationResponse struct {
	Routes    []managementRoute
	Resources []managementResource
}

type managementRequest struct {
	Method         string
	Path           string
	Headers        http.Header
	Query          url.Values
	Body           []byte
	HostCallbackID string `json:"host_callback_id,omitempty"`
}

type poolEntryView struct {
	Probe        *entryProbe  `json:"probe,omitempty"`
	ID           string       `json:"id"`
	Endpoint     string       `json:"endpoint"`
	Scheme       ProxyScheme  `json:"scheme"`
	EgressFamily EgressFamily `json:"egress_family"`
	Active       bool         `json:"active"`
}

type familyPoolView struct {
	Family  EgressFamily    `json:"family"`
	Active  int             `json:"active_index"`
	Count   int             `json:"count"`
	Entries []poolEntryView `json:"entries"`
}

type poolView struct {
	Testing      bool                            `json:"testing"`
	ActiveFamily EgressFamily                    `json:"active_family"`
	Pools        map[EgressFamily]familyPoolView `json:"pools"`
	Rotation     map[EgressFamily]RotationState  `json:"rotation"`
}

type statusView struct {
	Health         healthView     `json:"health"`
	Provider       string         `json:"provider"`
	ProviderReady  bool           `json:"provider_ready"`
	RouteMode      RouteMode      `json:"route_mode"`
	PoolError      string         `json:"pool_error,omitempty"`
	ActiveFamily   EgressFamily   `json:"active_family"`
	ActiveProxy    string         `json:"active_proxy,omitempty"`
	PoolCounts     map[string]int `json:"pool_counts"`
	AutoSwap       bool           `json:"auto_swap"`
	Rotation       RotationState  `json:"rotation"`
	Models         int            `json:"models"`
	CatalogUpdated time.Time      `json:"catalog_updated,omitempty"`
	CatalogError   string         `json:"catalog_error,omitempty"`
}

type poolMutation struct {
	Family  EgressFamily `json:"family"`
	Scheme  ProxyScheme  `json:"scheme"`
	Entries string       `json:"entries"`
	ID      string       `json:"id"`
}

type settingsMutation struct {
	ActiveFamily *EgressFamily `json:"active_family"`
}

type probeResult struct {
	ID          string       `json:"id"`
	Endpoint    string       `json:"endpoint"`
	ExitIP      string       `json:"exit_ip,omitempty"`
	FamilyMatch bool         `json:"family_match"`
	Family      EgressFamily `json:"family"`
	LatencyMS   int64        `json:"latency_ms"`
}

func buildManagementRegistration() managementRegistrationResponse {
	return managementRegistrationResponse{
		Routes: []managementRoute{
			{Method: http.MethodGet, Path: managementBase + "/status"},
			{Method: http.MethodPut, Path: managementBase + "/settings"},
			{Method: http.MethodGet, Path: managementBase + "/pool"},
			{Method: http.MethodPost, Path: managementBase + "/pool"},
			{Method: http.MethodDelete, Path: managementBase + "/pool"},
			{Method: http.MethodPost, Path: managementBase + "/pool/rotate"},
			{Method: http.MethodPost, Path: managementBase + "/pool/test"},
			{Method: http.MethodGet, Path: managementBase + "/models"},
			{Method: http.MethodPost, Path: managementBase + "/models/refresh"},
		},
		Resources: []managementResource{
			{Path: "/admin", Menu: "OpenCode Proxy", Description: "Состояние и смена прокси OpenCode"},
			{Path: "/assets/zen_proxy_pool_dashboard.js"},
			{Path: "/assets/zen_proxy_pool_dashboard.css"},
		},
	}
}

func handleManagementRequest(raw []byte, runtime *pluginRuntime) (pluginapi.ManagementResponse, error) {
	var request managementRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &request); err != nil {
			return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid request"}), nil
		}
	}
	if runtime == nil || runtime.pools == nil {
		return jsonResponse(http.StatusServiceUnavailable, map[string]string{"error": "plugin runtime unavailable"}), nil
	}
	path := strings.TrimRight(strings.TrimSpace(request.Path), "/")
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	if strings.HasPrefix(path, resourceBase+"/") {
		if method != http.MethodGet {
			return jsonResponse(http.StatusMethodNotAllowed, map[string]string{"error": "only GET is allowed"}), nil
		}
		return servePluginResource(strings.TrimPrefix(path, resourceBase)), nil
	}
	if !strings.HasPrefix(path, managementBase+"/") {
		return jsonResponse(http.StatusNotFound, map[string]string{"error": "unknown route"}), nil
	}
	sub := strings.TrimPrefix(path, managementBase)
	switch {
	case method == http.MethodGet && sub == "/status":
		return jsonResponse(http.StatusOK, buildStatusView(runtime)), nil
	case method == http.MethodPut && sub == "/settings":
		return handleSettings(runtime, request.Body), nil
	case method == http.MethodGet && sub == "/pool":
		return jsonResponse(http.StatusOK, runtime.poolView()), nil
	case method == http.MethodPost && sub == "/pool":
		return handlePoolAdd(runtime, request.Body), nil
	case method == http.MethodDelete && sub == "/pool":
		return handlePoolRemove(runtime, request.Body), nil
	case method == http.MethodPost && sub == "/pool/rotate":
		return handlePoolRotate(runtime, request.Body), nil
	case method == http.MethodPost && sub == "/pool/test":
		return handlePoolTest(runtime, request.Body), nil
	case method == http.MethodGet && sub == "/models":
		return jsonResponse(http.StatusOK, runtime.currentCatalog()), nil
	case method == http.MethodPost && sub == "/models/refresh":
		if err := runtime.refreshCatalog(context.Background()); err != nil {
			return jsonResponse(http.StatusBadGateway, map[string]string{"error": "OpenCode model catalog refresh failed"}), nil
		}
		return jsonResponse(http.StatusOK, runtime.currentCatalog()), nil
	default:
		return jsonResponse(http.StatusNotFound, map[string]string{"error": "route not found"}), nil
	}
}

func handleSettings(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input settingsMutation
	if err := json.Unmarshal(body, &input); err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid settings body"})
	}
	unlockRoutes := runtime.lockRouteChange()
	defer unlockRoutes()
	if input.ActiveFamily != nil {
		if err := runtime.invalidateEgressRoutes(); err != nil {
			return jsonResponse(http.StatusInternalServerError, map[string]string{"error": "could not update session routes"})
		}
		if _, err := runtime.pools.SelectFamily(*input.ActiveFamily); err != nil {
			return jsonResponse(http.StatusConflict, map[string]string{"error": "selected proxy pool is empty or invalid"})
		}
	}
	return jsonResponse(http.StatusOK, runtime.poolView())
}

func handlePoolAdd(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input poolMutation
	if err := json.Unmarshal(body, &input); err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid pool body"})
	}
	unlockRoutes := runtime.lockRouteChange()
	defer unlockRoutes()
	if err := runtime.invalidateEgressRoutes(); err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]string{"error": "could not update session routes"})
	}
	if _, err := runtime.pools.Add(input.Family, input.Entries, input.Scheme); err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "proxy list is invalid"})
	}
	return jsonResponse(http.StatusOK, runtime.poolView())
}

func handlePoolRemove(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input poolMutation
	if err := json.Unmarshal(body, &input); err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid pool body"})
	}
	unlockRoutes := runtime.lockRouteChange()
	defer unlockRoutes()
	if err := runtime.invalidateEgressRoutes(); err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]string{"error": "could not update session routes"})
	}
	if _, err := runtime.pools.Remove(input.Family, input.ID); err != nil {
		return jsonResponse(http.StatusNotFound, map[string]string{"error": "proxy entry not found"})
	}
	runtime.pools.mu.Lock()
	delete(runtime.checks.results, input.ID)
	runtime.pools.mu.Unlock()
	return jsonResponse(http.StatusOK, runtime.poolView())
}

func handlePoolRotate(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input struct {
		Family EgressFamily `json:"family"`
	}
	if len(body) > 0 && json.Unmarshal(body, &input) != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid rotation body"})
	}
	unlockRoutes := runtime.lockRouteChange()
	defer unlockRoutes()
	if err := runtime.invalidateEgressRoutes(); err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]string{"error": "could not update session routes"})
	}
	snapshot := runtime.pools.Snapshot()
	family := input.Family
	if family == "" {
		family = snapshot.ActiveFamily
	}
	_, snapshot, err := runtime.pools.Rotate(family)
	if err != nil {
		return jsonResponse(http.StatusConflict, map[string]string{"error": "proxy pool is empty"})
	}
	if err := runtime.rotation.reset(family); err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]string{"error": "could not reset rotation state"})
	}
	if err := runtime.rotation.markHop(family); err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]string{"error": "could not save rotation state"})
	}
	return jsonResponse(http.StatusOK, runtime.poolView())
}

func handlePoolTest(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input struct {
		All    bool         `json:"all"`
		Family EgressFamily `json:"family"`
		ID     string       `json:"id"`
	}
	if len(body) > 0 && json.Unmarshal(body, &input) != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid test request"})
	}
	if input.All {
		if !runtime.requestPoolCheck() {
			return jsonResponse(http.StatusServiceUnavailable, map[string]string{"error": "pool checks unavailable"})
		}
		return jsonResponse(http.StatusAccepted, map[string]bool{"testing": true})
	}
	snapshot := runtime.pools.Snapshot()
	family := input.Family
	if family == "" {
		family = snapshot.ActiveFamily
	}
	entry, err := proxyByID(snapshot, family, input.ID)
	if err != nil {
		return jsonResponse(http.StatusConflict, map[string]string{"error": "proxy entry is not available"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	started := time.Now()
	result, err := probeProxy(ctx, probeURL, entry, family)
	runtime.saveProbe(entry, started, result, err)
	if err != nil {
		return jsonResponse(http.StatusBadGateway, map[string]string{"error": "proxy test failed"})
	}
	return jsonResponse(http.StatusOK, result)
}

func buildStatusView(runtime *pluginRuntime) statusView {
	runtime.pools.mu.RLock()
	snapshot := runtime.pools.snapshot // published snapshots are copy-on-write
	health := runtime.healthLocked()
	runtime.pools.mu.RUnlock()
	activeProxyLabel := ""
	if active, err := activeProxy(snapshot, snapshot.ActiveFamily); err == nil {
		activeProxyLabel = safeProxyLabel(active)
	}
	catalog := runtime.currentCatalog()
	routeMode := runtime.settings.RouteMode
	if routeMode == "" {
		routeMode = RouteDirect
	}
	providerReady := catalog.FreeOnly && len(catalog.Models) > 0
	if routeMode == RouteProxyPool {
		providerReady = providerReady && activeProxyLabel != ""
	} else {
		activeProxyLabel = ""
	}
	return statusView{
		Health:        health,
		Provider:      "opencode",
		ProviderReady: providerReady,
		RouteMode:     routeMode,
		PoolError:     runtime.poolError,
		ActiveFamily:  snapshot.ActiveFamily,
		ActiveProxy:   activeProxyLabel,
		PoolCounts: map[string]int{
			string(FamilyIPv4): len(snapshot.Pools[FamilyIPv4]),
			string(FamilyIPv6): len(snapshot.Pools[FamilyIPv6]),
		},
		AutoSwap:       routeMode == RouteProxyPool && len(snapshot.Pools[snapshot.ActiveFamily]) > 1,
		Rotation:       snapshot.Rotation[snapshot.ActiveFamily],
		Models:         len(catalog.Models),
		CatalogUpdated: catalog.UpdatedAt,
		CatalogError:   catalog.Err,
	}
}

func (r *pluginRuntime) poolView() poolView {
	r.pools.mu.RLock()
	defer r.pools.mu.RUnlock()
	snapshot := r.pools.snapshot
	pools := make(map[EgressFamily]familyPoolView, 2)
	for _, family := range []EgressFamily{FamilyIPv4, FamilyIPv6} {
		activeIndex := snapshot.Active[family]
		entries := snapshot.Pools[family]
		view := familyPoolView{Family: family, Active: activeIndex, Count: len(entries), Entries: make([]poolEntryView, 0, len(entries))}
		for index, entry := range entries {
			view.Entries = append(view.Entries, poolEntryView{
				Probe:        r.checks.results[entry.ID],
				ID:           entry.ID,
				Endpoint:     safeProxyLabel(entry),
				Scheme:       entry.Scheme,
				EgressFamily: entry.EgressFamily,
				Active:       index == activeIndex,
			})
		}
		pools[family] = view
	}
	return poolView{Testing: r.checks.testing, ActiveFamily: snapshot.ActiveFamily, Pools: pools, Rotation: snapshot.Rotation}
}

func proxyByID(snapshot PoolSnapshot, family EgressFamily, id string) (ProxyEntry, error) {
	entries := snapshot.Pools[family]
	if len(entries) == 0 {
		return ProxyEntry{}, fmt.Errorf("proxy pool is empty")
	}
	if id == "" {
		index := snapshot.Active[family]
		if index < 0 || index >= len(entries) {
			return ProxyEntry{}, fmt.Errorf("invalid active proxy index")
		}
		return entries[index], nil
	}
	for _, entry := range entries {
		if entry.ID == id {
			return entry, nil
		}
	}
	return ProxyEntry{}, fmt.Errorf("proxy entry not found")
}

func probeProxy(ctx context.Context, endpoint string, entry ProxyEntry, family EgressFamily) (probeResult, error) {
	started := time.Now()
	proxyURLs, err := proxyURLCandidates(entry)
	if err != nil {
		return probeResult{}, err
	}
	// This is an exit check, not a catalog request. Send no provider headers or session IDs.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return probeResult{}, errProbeResponse
	}
	var resp *http.Response
	for index, proxy := range proxyURLs {
		client, err := newProxyHTTPClient(proxy)
		if err != nil {
			continue
		}
		// Reserve part of the same total deadline for an HTTP fallback if SOCKS stalls.
		if deadline, ok := ctx.Deadline(); ok && index+1 < len(proxyURLs) {
			client.Timeout = time.Until(deadline) / 2
		}
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err = client.Do(request)
		client.CloseIdleConnections()
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return probeResult{}, ctx.Err()
		}
	}
	if resp == nil {
		return probeResult{}, fmt.Errorf("proxy did not answer")
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return probeResult{}, errProbeResponse
	}
	var response struct {
		IP string `json:"ip"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if ctx.Err() != nil {
		return probeResult{}, ctx.Err()
	}
	if err != nil || len(body) > 4096 || json.Unmarshal(body, &response) != nil || net.ParseIP(response.IP) == nil {
		return probeResult{}, errProbeResponse
	}
	return probeResult{
		ID:          entry.ID,
		Endpoint:    safeProxyLabel(entry),
		ExitIP:      response.IP,
		FamilyMatch: egressFamilyMatches(response.IP, family),
		Family:      family,
		LatencyMS:   time.Since(started).Milliseconds(),
	}, nil
}

func egressFamilyMatches(raw string, family EgressFamily) bool {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return false
	}
	switch family {
	case FamilyIPv4:
		return ip.To4() != nil
	case FamilyIPv6:
		return ip.To4() == nil
	default:
		return false
	}
}

func jsonResponse(status int, value any) pluginapi.ManagementResponse {
	body, err := json.Marshal(value)
	if err != nil {
		status = http.StatusInternalServerError
		body = []byte(`{"error":"encoding failed"}`)
	}
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers: http.Header{
			"Content-Type":           []string{"application/json; charset=utf-8"},
			"Cache-Control":          []string{"no-store"},
			"X-Content-Type-Options": []string{"nosniff"},
		},
		Body: body,
	}
}
