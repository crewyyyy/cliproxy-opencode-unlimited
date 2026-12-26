package main

import (
	"bytes"
	"context"
	"encoding/json"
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
)

type openCodeClientFactory func(proxyURL string) (*http.Client, error)

func execute(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings) (pluginapi.ExecutorResponse, error) {
	return executeWithClientFactory(ctx, req, pools, rotation, settings, defaultOpenCodeBaseURL, newProxyHTTPClient)
}

func executeWithClientFactory(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, baseURL string, clientFactory openCodeClientFactory) (pluginapi.ExecutorResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if pools == nil || rotation == nil || clientFactory == nil {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode executor is unavailable")
	}
	if req.Stream {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("streaming request sent to non-stream executor")
	}
	if !supportsOpenCodeExecutorFormat(req.Format) {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("unsupported OpenCode executor format")
	}
	apiKey := pools.OpenCodeAPIKey()
	if apiKey == "" {
		return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode API key is not configured")
	}
	model, err := stripModelPrefix(req.Model, settings.ModelPrefix)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	body := req.Payload
	if len(body) == 0 {
		body = req.OriginalRequest
	}
	body, err = rewriteModelField(body, model)
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}

	family := pools.Snapshot().ActiveFamily
	for attempt := 0; attempt <= maxFailedCustomHops; attempt++ {
		snapshot := pools.Snapshot()
		entry, err := activeProxy(snapshot, family)
		if err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
		requestCtx, cancelRequest := context.WithTimeout(ctx, 2*time.Minute)
		response, err := doOpenCodeRequest(requestCtx, req, body, baseURL, apiKey, entry, clientFactory)
		if err != nil {
			cancelRequest()
			return pluginapi.ExecutorResponse{}, err
		}
		responseBody, readErr := readOpenCodeResponse(response.Body)
		responseHeaders := safeResponseHeaders(response.Header)
		status := response.StatusCode
		cancelRequest()
		if readErr != nil {
			return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode response could not be read")
		}
		if status >= http.StatusOK && status < http.StatusMultipleChoices {
			rotation.markSuccess(family, entry.ID)
			return pluginapi.ExecutorResponse{Payload: responseBody, Headers: responseHeaders}, nil
		}
		if !isOpenCodeFreeLimit(status, responseHeaders, responseBody) {
			return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode upstream returned HTTP %d", status)
		}
		retry, err := rotateFailedProxy(ctx, rotation, family, entry.ID)
		if err != nil {
			return pluginapi.ExecutorResponse{}, err
		}
		if !retry {
			return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode free-tier limit remains")
		}
	}
	return pluginapi.ExecutorResponse{}, fmt.Errorf("OpenCode free-tier limit remains after proxy rotation")
}

func rotateFailedProxy(ctx context.Context, rotation *RotationManager, family EgressFamily, failedProxyID string) (bool, error) {
	for {
		decision, err := rotation.rotateAfterQuota(family, failedProxyID)
		if err != nil {
			return false, err
		}
		if decision.Stale {
			return true, nil
		}
		if !decision.PausedUntil.IsZero() {
			return false, nil
		}
		if decision.Wait > 0 {
			if err := waitForRotation(ctx, decision.Wait); err != nil {
				return false, fmt.Errorf("proxy rotation wait canceled")
			}
			continue
		}
		return decision.Rotate && decision.Retry, nil
	}
}

func supportsOpenCodeExecutorFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "openai", "chat-completions", "chat_completions", "openai-chat-completions", "openai_chat_completions":
		return true
	default:
		return false
	}
}

func doOpenCodeRequest(ctx context.Context, original pluginapi.ExecutorRequest, body []byte, baseURL, apiKey string, entry ProxyEntry, clientFactory openCodeClientFactory) (*http.Response, error) {
	proxyURLs, err := proxyURLCandidates(entry)
	if err != nil {
		return nil, fmt.Errorf("OpenCode proxy is invalid")
	}
	requestURL, err := openCodeChatCompletionsURL(baseURL, original.Query)
	if err != nil {
		return nil, fmt.Errorf("OpenCode endpoint is invalid")
	}
	var lastErr error
	for index, proxy := range proxyURLs {
		client, err := clientFactory(proxy)
		if err != nil {
			lastErr = err
			continue
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("OpenCode request could not be built")
		}
		request.Close = true
		request.Header = safeUpstreamHeaders(original.Headers)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+apiKey)
		if request.Header.Get("Accept") == "" {
			request.Header.Set("Accept", "application/json")
		}
		response, err := client.Do(request)
		if err != nil {
			lastErr = err
			continue
		}
		if response.StatusCode == http.StatusProxyAuthRequired && index+1 < len(proxyURLs) {
			_ = response.Body.Close()
			continue
		}
		return response, nil
	}
	if lastErr != nil {
		return nil, fmt.Errorf("OpenCode proxy request failed")
	}
	return nil, fmt.Errorf("OpenCode proxy request failed")
}

func openCodeChatCompletionsURL(baseURL string, query url.Values) (string, error) {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("invalid OpenCode base URL")
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/chat/completions"
	values := base.Query()
	for key, items := range query {
		values[key] = append([]string(nil), items...)
	}
	base.RawQuery = values.Encode()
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

func rewriteModelField(body []byte, model string) ([]byte, error) {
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
	updated, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode OpenCode request body")
	}
	return updated, nil
}

func safeUpstreamHeaders(headers http.Header) http.Header {
	out := make(http.Header)
	for name, values := range headers {
		switch strings.ToLower(name) {
		case "authorization", "x-api-key", "x-goog-api-key", "proxy-authorization", "cookie", "set-cookie", "host", "content-length":
			continue
		}
		for _, value := range values {
			out.Add(name, value)
		}
	}
	return out
}

func cloneQuery(query url.Values) url.Values {
	out := make(url.Values, len(query))
	for key, values := range query {
		out[key] = append([]string(nil), values...)
	}
	return out
}

func waitForRotation(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
