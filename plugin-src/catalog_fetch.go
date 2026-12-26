package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultCatalogURL  = "https://opencode.ai/inference/v1/models"
	maxCatalogBodySize = 8 << 20
)

func refreshCatalog(ctx context.Context, catalogURL string, entry ProxyEntry, modelPrefix string, apiKeys ...string) (Catalog, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if catalogURL == "" {
		catalogURL = defaultCatalogURL
	}
	if _, err := url.ParseRequestURI(catalogURL); err != nil {
		return Catalog{}, fmt.Errorf("invalid OpenCode catalog URL")
	}
	apiKey := ""
	if len(apiKeys) > 0 {
		apiKey = strings.TrimSpace(apiKeys[0])
	}
	proxyURLs, err := proxyURLCandidates(entry)
	if err != nil {
		return Catalog{}, err
	}
	var lastErr error
	for _, proxy := range proxyURLs {
		body, status, err := fetchCatalogThroughProxy(ctx, catalogURL, proxy, apiKey)
		if err != nil {
			lastErr = err
			continue
		}
		if status == http.StatusProxyAuthRequired {
			lastErr = fmt.Errorf("catalog proxy authentication failed")
			continue
		}
		if status < http.StatusOK || status >= http.StatusMultipleChoices {
			return Catalog{}, fmt.Errorf("OpenCode model catalog returned HTTP %d", status)
		}
		catalog, err := parseCatalog(body, modelPrefix)
		if err != nil {
			return Catalog{}, err
		}
		return catalog, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("catalog proxy request failed")
	}
	return Catalog{}, lastErr
}

func fetchCatalogThroughProxy(ctx context.Context, catalogURL, proxyRaw string, apiKeys ...string) ([]byte, int, error) {
	client, err := newProxyHTTPClient(proxyRaw)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid catalog proxy URL")
	}
	if transport, ok := client.Transport.(*http.Transport); ok {
		defer transport.CloseIdleConnections()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, catalogURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("create catalog request")
	}
	request.Header.Set("Accept", "application/json")
	if len(apiKeys) > 0 && strings.TrimSpace(apiKeys[0]) != "" {
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKeys[0]))
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, 0, fmt.Errorf("OpenCode model catalog request failed")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxCatalogBodySize+1))
	if err != nil {
		return nil, response.StatusCode, fmt.Errorf("read OpenCode model catalog")
	}
	if len(body) > maxCatalogBodySize {
		return nil, response.StatusCode, fmt.Errorf("OpenCode model catalog is too large")
	}
	return body, response.StatusCode, nil
}
