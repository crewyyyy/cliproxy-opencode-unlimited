package main

import (
	"context"
	"encoding/json"
	"fmt"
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
	ActiveFamily EgressFamily                    `json:"active_family"`
	Pools        map[EgressFamily]familyPoolView `json:"pools"`
	Rotation     map[EgressFamily]RotationState  `json:"rotation"`
}

type statusView struct {
	Provider         string         `json:"provider"`
	ProviderReady    bool           `json:"provider_ready"`
	APIKeyConfigured bool           `json:"api_key_configured"`
	ActiveFamily     EgressFamily   `json:"active_family"`
	ActiveProxy      string         `json:"active_proxy,omitempty"`
	PoolCounts       map[string]int `json:"pool_counts"`
	AutoSwap         bool           `json:"auto_swap"`
	Rotation         RotationState  `json:"rotation"`
	Models           int            `json:"models"`
	CatalogUpdated   time.Time      `json:"catalog_updated,omitempty"`
	CatalogError     string         `json:"catalog_error,omitempty"`
}

type poolMutation struct {
	Family  EgressFamily `json:"family"`
	Scheme  ProxyScheme  `json:"scheme"`
	Entries string       `json:"entries"`
	ID      string       `json:"id"`
}

type settingsMutation struct {
	APIKey       *string       `json:"api_key"`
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
			{Path: "/admin", Menu: "OpenCode egress", Description: "Управление пулами прокси OpenCode и автоматической сменой выхода"},
			{Path: "/assets/admin.js"},
			{Path: "/assets/admin.css"},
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
		return jsonResponse(http.StatusOK, buildPoolView(runtime.pools.Snapshot())), nil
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
	if input.APIKey != nil {
		if err := runtime.pools.SetOpenCodeAPIKey(*input.APIKey); err != nil {
			return jsonResponse(http.StatusInternalServerError, map[string]string{"error": "could not save OpenCode API key"})
		}
	}
	if input.ActiveFamily != nil {
		if _, err := runtime.pools.SelectFamily(*input.ActiveFamily); err != nil {
			return jsonResponse(http.StatusConflict, map[string]string{"error": "selected proxy pool is empty or invalid"})
		}
	}
	return jsonResponse(http.StatusOK, buildPoolView(runtime.pools.Snapshot()))
}

func handlePoolAdd(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input poolMutation
	if err := json.Unmarshal(body, &input); err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid pool body"})
	}
	snapshot, err := runtime.pools.Add(input.Family, input.Entries, input.Scheme)
	if err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "proxy list is invalid"})
	}
	return jsonResponse(http.StatusOK, buildPoolView(snapshot))
}

func handlePoolRemove(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input poolMutation
	if err := json.Unmarshal(body, &input); err != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid pool body"})
	}
	snapshot, err := runtime.pools.Remove(input.Family, input.ID)
	if err != nil {
		return jsonResponse(http.StatusNotFound, map[string]string{"error": "proxy entry not found"})
	}
	return jsonResponse(http.StatusOK, buildPoolView(snapshot))
}

func handlePoolRotate(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input struct {
		Family EgressFamily `json:"family"`
	}
	if len(body) > 0 && json.Unmarshal(body, &input) != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid rotation body"})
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
	return jsonResponse(http.StatusOK, buildPoolView(runtime.pools.Snapshot()))
}

func handlePoolTest(runtime *pluginRuntime, body []byte) pluginapi.ManagementResponse {
	var input struct {
		Family EgressFamily `json:"family"`
		ID     string       `json:"id"`
	}
	if len(body) > 0 && json.Unmarshal(body, &input) != nil {
		return jsonResponse(http.StatusBadRequest, map[string]string{"error": "invalid test request"})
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
	result, err := probeProxy(context.Background(), "https://api64.ipify.org?format=json", entry, family)
	if err != nil {
		return jsonResponse(http.StatusBadGateway, map[string]string{"error": "proxy test failed"})
	}
	return jsonResponse(http.StatusOK, result)
}

func buildStatusView(runtime *pluginRuntime) statusView {
	snapshot := runtime.pools.Snapshot()
	activeProxyLabel := ""
	if active, err := activeProxy(snapshot, snapshot.ActiveFamily); err == nil {
		activeProxyLabel = safeProxyLabel(active)
	}
	catalog := runtime.currentCatalog()
	keyConfigured := runtime.pools.HasOpenCodeAPIKey()
	return statusView{
		Provider:         "opencode",
		ProviderReady:    keyConfigured,
		APIKeyConfigured: keyConfigured,
		ActiveFamily:     snapshot.ActiveFamily,
		ActiveProxy:      activeProxyLabel,
		PoolCounts: map[string]int{
			string(FamilyIPv4): len(snapshot.Pools[FamilyIPv4]),
			string(FamilyIPv6): len(snapshot.Pools[FamilyIPv6]),
		},
		AutoSwap:       true,
		Rotation:       snapshot.Rotation[snapshot.ActiveFamily],
		Models:         len(catalog.Models),
		CatalogUpdated: catalog.UpdatedAt,
		CatalogError:   catalog.Err,
	}
}

func buildPoolView(snapshot PoolSnapshot) poolView {
	pools := make(map[EgressFamily]familyPoolView, 2)
	for _, family := range []EgressFamily{FamilyIPv4, FamilyIPv6} {
		activeIndex := snapshot.Active[family]
		entries := snapshot.Pools[family]
		view := familyPoolView{Family: family, Active: activeIndex, Count: len(entries), Entries: make([]poolEntryView, 0, len(entries))}
		for index, entry := range entries {
			view.Entries = append(view.Entries, poolEntryView{
				ID:           entry.ID,
				Endpoint:     safeProxyLabel(entry),
				Scheme:       entry.Scheme,
				EgressFamily: entry.EgressFamily,
				Active:       index == activeIndex,
			})
		}
		pools[family] = view
	}
	return poolView{ActiveFamily: snapshot.ActiveFamily, Pools: pools, Rotation: snapshot.Rotation}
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
	var body []byte
	var status int
	var lastErr error
	for _, proxy := range proxyURLs {
		body, status, lastErr = fetchCatalogThroughProxy(ctx, endpoint, proxy)
		if lastErr == nil {
			break
		}
	}
	if lastErr != nil {
		return probeResult{}, lastErr
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return probeResult{}, fmt.Errorf("proxy test returned HTTP %d", status)
	}
	var response struct {
		IP string `json:"ip"`
	}
	if json.Unmarshal(body, &response) != nil || net.ParseIP(strings.TrimSpace(response.IP)) == nil {
		return probeResult{}, fmt.Errorf("proxy test returned invalid IP")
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
