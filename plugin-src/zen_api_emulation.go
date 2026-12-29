package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	defaultOpenCodeBaseURL   = "https://opencode.ai/inference/openai/v1"
	maxOpenCodeResponseBytes = 32 << 20
	openCodePublicBearer     = "Bearer public"
	openCodeNativeUserAgent  = "opencode/latest/2.4.5/cli"

	openCodeDefaultHeaderTimeout  = 5 * time.Minute
	openCodeDeepSeekHeaderTimeout = 10 * time.Minute
	openCodeStreamTimeout         = 15 * time.Minute
)

type openCodeRequestIdentity struct {
	sessionID       string
	parentSessionID string
	projectID       string
	affinity        string
	stableSession   bool
}

type openCodeRoute struct {
	generation uint64
	fresh      bool
	Mode       RouteMode
	Proxy      ProxyEntry
}

type openCodeClientFactory func(route openCodeRoute) (*http.Client, error)

func (route openCodeRoute) key() string {
	if route.Mode == RouteDirect {
		return "direct"
	}
	return "proxy:" + route.Proxy.ID + ":" + string(route.Proxy.Scheme)
}

func resolveOpenCodeRoute(settings pluginSettings, pools *poolStore) (openCodeRoute, error) {
	mode := settings.RouteMode
	if mode == "" {
		mode = RouteDirect
	}
	switch mode {
	case RouteDirect:
		return openCodeRoute{Mode: RouteDirect}, nil
	case RouteProxyPool:
		if pools == nil {
			return openCodeRoute{}, fmt.Errorf("proxy pool is unavailable")
		}
		snapshot := pools.Snapshot()
		entry, err := activeProxy(snapshot, snapshot.ActiveFamily)
		if err != nil {
			return openCodeRoute{}, err
		}
		return openCodeRoute{Mode: RouteProxyPool, Proxy: entry, generation: snapshot.generation}, nil
	default:
		return openCodeRoute{}, fmt.Errorf("invalid OpenCode route mode")
	}
}

func openCodeHeaderValue(headers http.Header, name string) string {
	if value := headers.Get(name); value != "" {
		return value
	}
	for key, values := range headers {
		if !strings.EqualFold(key, name) {
			continue
		}
		for _, value := range values {
			if value != "" {
				return value
			}
		}
	}
	return ""
}

func metadataString(metadata map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := metadata[key]
		if !ok {
			continue
		}
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	return ""
}

const openCodeIDAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func makeOpenCodeRequestIdentity(req pluginapi.ExecutorRequest, configuredProjectID string) (openCodeRequestIdentity, error) {
	return makeOpenCodeRequestIdentityWithStore(req, configuredProjectID, nil)
}

func makeOpenCodeRequestIdentityWithStore(req pluginapi.ExecutorRequest, configuredProjectID string, store *openCodeSessionStore) (openCodeRequestIdentity, error) {
	headers := req.Headers
	sessionID := strings.TrimSpace(openCodeHeaderValue(headers, "x-opencode-session-id"))
	stableSession := validOpenCodeSessionID(sessionID)
	if !stableSession {
		stableSeed := openCodeHeaderValue(headers, "x-session-id")
		if stableSeed == "" {
			stableSeed = openCodeHeaderValue(headers, "x-opencode-session")
		}
		if stableSeed == "" {
			stableSeed = openCodeHeaderValue(headers, "x-claude-code-session-id")
		}
		if stableSeed == "" {
			stableSeed = metadataString(req.Metadata, "session_id", "sessionID", "session")
		}
		var err error
		if stableSeed != "" {
			stableSession = true
			if store != nil {
				sessionID, err = store.GetOrCreate("session:" + stableSeed)
			} else {
				sessionID, err = generateOpenCodeSessionID()
			}
		} else {
			sessionID, err = generateOpenCodeSessionID()
		}
		if err != nil {
			return openCodeRequestIdentity{}, err
		}
	}
	affinity := strings.TrimSpace(openCodeHeaderValue(headers, "x-session-affinity"))
	if affinity == "" {
		affinity = metadataString(req.Metadata, "session_affinity", "sessionAffinity", "affinity")
	}
	projectID := strings.TrimSpace(openCodeHeaderValue(headers, "x-opencode-project"))
	if projectID == "" {
		projectID = strings.TrimSpace(openCodeHeaderValue(headers, "x-project-id"))
	}
	if projectID == "" {
		projectID = metadataString(req.Metadata, "project_id", "projectID", "project")
	}
	if projectID == "" {
		projectID = strings.TrimSpace(configuredProjectID)
	}
	if projectID == "" {
		generated := make([]byte, 20)
		if _, err := rand.Read(generated); err != nil {
			return openCodeRequestIdentity{}, fmt.Errorf("generate OpenCode project ID: %w", err)
		}
		projectID = hex.EncodeToString(generated)
	}
	parentSessionID := strings.TrimSpace(openCodeHeaderValue(headers, "x-opencode-parent-session-id"))
	if !validOpenCodeSessionID(parentSessionID) {
		parentSessionID = ""
		parentSeed := openCodeHeaderValue(headers, "x-parent-session-id")
		if parentSeed == "" {
			parentSeed = metadataString(req.Metadata, "parent_session_id", "parentSessionID", "parent_session")
		}
		if parentSeed != "" {
			var err error
			if store != nil {
				parentSessionID, err = store.GetOrCreate("session:" + parentSeed)
			} else {
				parentSessionID, err = generateOpenCodeSessionID()
			}
			if err != nil {
				return openCodeRequestIdentity{}, err
			}
		}
	}
	if affinity == "" {
		if parentSessionID != "" {
			affinity = parentSessionID
		} else {
			affinity = sessionID
		}
	}
	return openCodeRequestIdentity{sessionID: sessionID, parentSessionID: parentSessionID, projectID: projectID, affinity: affinity, stableSession: stableSession}, nil
}

func validOpenCodeSessionID(value string) bool {
	if len(value) != len("ses_")+26 || !strings.HasPrefix(value, "ses_") {
		return false
	}
	for _, char := range strings.TrimPrefix(value, "ses_") {
		if !strings.ContainsRune(openCodeIDAlphabet, char) {
			return false
		}
	}
	return true
}

func applyOpenCodeRequestIdentity(headers http.Header, identity openCodeRequestIdentity) {
	headers.Set("User-Agent", openCodeNativeUserAgent)
	headers.Set("x-opencode-session-id", identity.sessionID)
	headers.Set("x-session-affinity", identity.affinity)
	headers.Set("X-Session-Id", identity.affinity)
	headers.Set("x-opencode-project", identity.projectID)
	headers.Set("x-opencode-session", identity.affinity)
	headers.Set("x-opencode-client", "cli")
	if identity.parentSessionID != "" {
		headers.Set("x-opencode-parent-session-id", identity.parentSessionID)
		headers.Set("x-parent-session-id", identity.parentSessionID)
	}
}

type openCodeExecutionError struct {
	statusCode int
	message    string
}

func (e *openCodeExecutionError) Error() string { return e.message }

func (e *openCodeExecutionError) StatusCode() int { return e.statusCode }

func openCodeRequestTimeout(model string, streaming bool) time.Duration {
	if streaming {
		return openCodeStreamTimeout
	}
	if model == deepSeekFreeModelID {
		return openCodeDeepSeekHeaderTimeout
	}
	return openCodeDefaultHeaderTimeout
}

func execute(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, catalog Catalog) (pluginapi.ExecutorResponse, error) {
	return executeWithClientFactory(ctx, req, pools, rotation, settings, catalog, defaultOpenCodeBaseURL, newOpenCodeHTTPClient)
}

func executeWithClientFactory(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, catalog Catalog, baseURL string, clientFactory openCodeClientFactory) (pluginapi.ExecutorResponse, error) {
	return executeWithSessionStore(ctx, req, pools, rotation, settings, nil, catalog, baseURL, clientFactory)
}

func executeWithSessionStore(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, sessionStore *openCodeSessionStore, catalog Catalog, baseURL string, clientFactory openCodeClientFactory) (pluginapi.ExecutorResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if clientFactory == nil || settings.RouteMode == RouteProxyPool && (pools == nil || rotation == nil) {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode executor is unavailable")
	}
	if req.Stream {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("streaming request sent to non-stream executor")
	}
	if !supportsOpenCodeExecutorFormat(req.Format) {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("unsupported OpenCode executor format")
	}
	model, err := stripModelPrefix(req.Model, settings.ModelPrefix)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	if !catalog.FreeOnly || !catalogContainsModel(catalog, req.Model) {
		return pluginapi.ExecutorResponse{}, &openCodeExecutionError{statusCode: http.StatusNotFound, message: "OpenCode free model is not available"}
	}
	body := req.Payload
	if len(body) == 0 {
		body = req.OriginalRequest
	}
	clientBody := body
	body, err = prepareOpenCodeRequestBody(body, model, openCodeOutputTokenLimit(catalog, req.Model), req.Stream)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	_ = captureOpenCodeRequestDuplicate(body)
	identity, err := makeOpenCodeRequestIdentityWithStore(req, settings.ProjectID, sessionStore)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}

	route, err := resolveSessionOpenCodeRoute(settings, pools, identity.sessionID, identity.stableSession, sessionStore)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	requestCtx, cancelRequest := context.WithTimeout(ctx, openCodeRequestTimeout(model, false))
	response, route, profile, err := requestWithFreeLimitSwap(requestCtx, req, body, clientBody, baseURL, route, identity, clientFactory, pools, rotation, sessionStore, settings)
	if err != nil {
		rotation.observeFailure(requestCtx, route, err)
		cancelRequest()
		return pluginapi.ExecutorResponse{}, err
	}
	responseBody, readErr := readOpenCodeResponse(response.Body)
	responseHeaders := safeResponseHeaders(response.Header)
	status := response.StatusCode
	if status >= 200 && status < 300 && readErr != nil {
		rotation.observeFailure(requestCtx, route, readErr)
	}
	cancelRequest()
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return pluginapi.ExecutorResponse{}, gatewayRejection(status, responseHeaders, responseBody)
	}
	if readErr != nil {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode response could not be read")
	}
	if strings.HasPrefix(strings.ToLower(responseHeaders.Get("Content-Type")), "text/event-stream") {
		responseBody, err = collapseOpenCodeChatSSE(responseBody)
		if err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
		responseHeaders.Set("Content-Type", "application/json")
	}
	if rejection := inBandRejection("JSON", responseHeaders, responseBody, false); rejection != nil {
		return pluginapi.ExecutorResponse{}, rejection
	}
	if profile.active {
		responseBody, err = restoreOpenCodeToolNamesForProfile(responseBody, clientBody, profile.key)
	} else {
		responseBody, err = restoreOpenCodeToolNames(responseBody, clientBody)
	}
	if err != nil {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("decode OpenCode tool response")
	}
	if route.Mode == RouteProxyPool {
		rotation.completed(route)
	}
	return pluginapi.ExecutorResponse{Payload: responseBody, Headers: responseHeaders}, nil
}

func supportsOpenCodeExecutorFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "openai", "chat-completions", "chat_completions", "openai-chat-completions", "openai_chat_completions":
		return true
	default:
		return false
	}
}

func buildOpenCodeEmulatorRequest(ctx context.Context, body []byte, baseURL string, identity openCodeRequestIdentity) (*http.Request, error) {
	requestURL, err := openCodeChatCompletionsURL(baseURL)
	if err != nil {
		return nil, fmt.Errorf("OpenCode endpoint is invalid")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("OpenCode request could not be built")
	}
	request.Header = make(http.Header)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", openCodePublicBearer)
	applyOpenCodeRequestIdentity(request.Header, identity)
	return request, nil
}

func doOpenCodeRequestWithIdentity(ctx context.Context, _ pluginapi.ExecutorRequest, body []byte, baseURL string, route openCodeRoute, identity openCodeRequestIdentity, clientFactory openCodeClientFactory) (*http.Response, error) {
	routes, err := openCodeRouteCandidates(route)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for index, candidate := range routes {
		client, err := clientFactory(candidate)
		if err != nil {
			lastErr = err
			continue
		}
		request, err := buildOpenCodeEmulatorRequest(ctx, body, baseURL, identity)
		if err != nil {
			return nil, err
		}
		if candidate.fresh {
			request.Close = true
		}
		requestClient := *client
		requestClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		response, err := requestClient.Do(request)
		if err != nil {
			var setupErr *openCodeProxySetupError
			if errors.As(err, &setupErr) && index+1 < len(routes) {
				lastErr = err
				continue
			}
			if transportFailure(err) {
				return nil, errTransportFailed
			}
			return nil, fmt.Errorf("OpenCode request failed")
		}
		return response, nil
	}
	if lastErr != nil {
		return nil, fmt.Errorf("OpenCode route request failed")
	}
	return nil, fmt.Errorf("OpenCode route request failed")
}

func openCodeRouteCandidates(route openCodeRoute) ([]openCodeRoute, error) {
	switch route.Mode {
	case RouteDirect:
		return []openCodeRoute{route}, nil
	case RouteProxyPool:
		if _, err := proxyURL(route.Proxy, route.Proxy.Scheme); err != nil && route.Proxy.Scheme != SchemeAuto {
			return nil, fmt.Errorf("OpenCode proxy is invalid")
		}
		if route.Proxy.Scheme == SchemeAuto {
			first, second := route, route
			first.Proxy.Scheme = SchemeSOCKS5
			second.Proxy.Scheme = SchemeHTTP
			return []openCodeRoute{first, second}, nil
		}
		return []openCodeRoute{route}, nil
	default:
		return nil, fmt.Errorf("invalid OpenCode route mode")
	}
}

func openCodeChatCompletionsURL(baseURL string) (string, error) {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("invalid OpenCode base URL")
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/chat/completions"
	base.RawQuery = ""
	base.Fragment = ""
	return base.String(), nil
}

func readOpenCodeResponse(body io.ReadCloser) ([]byte, error) {
	if body == nil {
		return nil, fmt.Errorf("OpenCode response body is empty")
	}
	defer body.Close()
	limited, err := io.ReadAll(io.LimitReader(body, maxOpenCodeResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(limited) > maxOpenCodeResponseBytes {
		return nil, fmt.Errorf("OpenCode response is too large")
	}
	return limited, nil
}

func safeResponseHeaders(headers http.Header) http.Header {
	out := make(http.Header)
	for name, values := range headers {
		switch strings.ToLower(name) {
		case "set-cookie", "content-length", "transfer-encoding", "connection", "proxy-authenticate":
			continue
		}
		for _, value := range values {
			out.Add(name, value)
		}
	}
	return out
}

func activeProxy(snapshot PoolSnapshot, family EgressFamily) (ProxyEntry, error) {
	entries := snapshot.Pools[family]
	if len(entries) == 0 {
		return ProxyEntry{}, fmt.Errorf("selected proxy pool is empty")
	}
	index := snapshot.Active[family]
	if index < 0 || index >= len(entries) {
		return ProxyEntry{}, fmt.Errorf("selected proxy index is invalid")
	}
	return entries[index], nil
}

func stripModelPrefix(model, prefix string) (string, error) {
	model = strings.TrimSpace(model)
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = "opencode/"
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	if !strings.HasPrefix(model, prefix) || len(model) == len(prefix) {
		return "", fmt.Errorf("model is outside the OpenCode namespace")
	}
	return strings.TrimPrefix(model, prefix), nil
}

func openCodeOutputTokenLimit(catalog Catalog, model string) int64 {
	for _, entry := range catalog.Models {
		if entry.ID == model && entry.MaxCompletionTokens > 0 {
			return entry.MaxCompletionTokens
		}
	}
	return 32000
}

func prepareOpenCodeRequestBody(body []byte, model string, outputLimit int64, streaming bool) ([]byte, error) {
	if len(body) == 0 {
		return nil, fmt.Errorf("OpenCode request body is empty")
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf("decode OpenCode request body")
	}
	encodedModel, err := json.Marshal(model)
	if err != nil {
		return nil, fmt.Errorf("encode OpenCode model name")
	}
	document["model"] = encodedModel
	requestedLimit := outputLimit
	for _, key := range []string{"max_completion_tokens", "max_tokens"} {
		var requested int64
		if json.Unmarshal(document[key], &requested) == nil && requested > 0 && requested < requestedLimit {
			requestedLimit = requested
		}
	}
	delete(document, "max_tokens")
	if requestedLimit > 0 {
		document["max_completion_tokens"], err = json.Marshal(requestedLimit)
		if err != nil {
			return nil, fmt.Errorf("encode OpenCode output limit")
		}
	}
	document["stream"], err = json.Marshal(streaming)
	if err != nil {
		return nil, fmt.Errorf("encode OpenCode stream option")
	}
	if err := shapeFreeChatRequest(document, model); err != nil {
		return nil, err
	}
	return json.Marshal(document)
}
