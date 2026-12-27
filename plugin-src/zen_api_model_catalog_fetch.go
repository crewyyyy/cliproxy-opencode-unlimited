package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	defaultCatalogURL  = "https://opencode.ai/inference/v1/models"
	maxCatalogBodySize = 8 << 20
)

func refreshCatalog(ctx context.Context, catalogURL string, entry ProxyEntry, modelPrefix string) (Catalog, error) {
	pool := newOpenCodeTransportPool(newOpenCodeHTTPClient)
	defer pool.CloseIdleConnections()
	return refreshCatalogWithRoute(ctx, catalogURL, openCodeRoute{Mode: RouteProxyPool, Proxy: entry}, modelPrefix, pool.ClientFor)
}

func refreshCatalogWithRoute(ctx context.Context, catalogURL string, route openCodeRoute, modelPrefix string, clientFactory openCodeClientFactory) (Catalog, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if catalogURL == "" {
		catalogURL = defaultCatalogURL
	}
	if _, err := url.ParseRequestURI(catalogURL); err != nil {
		return Catalog{}, fmt.Errorf("invalid OpenCode catalog URL")
	}
	identity, err := makeOpenCodeRequestIdentity(pluginapi.ExecutorRequest{}, "")
	if err != nil {
		return Catalog{}, err
	}
	routes, err := openCodeRouteCandidates(route)
	if err != nil {
		return Catalog{}, err
	}
	var lastErr error
	for _, candidate := range routes {
		body, status, err := fetchCatalogThroughRouteWithIdentity(ctx, catalogURL, candidate, identity, clientFactory)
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
		return ensureFreeCatalogSeed(catalog, modelPrefix), nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("OpenCode route request failed")
	}
	return Catalog{}, lastErr
}

func fetchCatalogThroughProxy(ctx context.Context, catalogURL, proxyRaw string) ([]byte, int, error) {
	identity, err := makeOpenCodeRequestIdentity(pluginapi.ExecutorRequest{}, "")
	if err != nil {
		return nil, 0, err
	}
	return fetchCatalogThroughProxyWithIdentity(ctx, catalogURL, proxyRaw, identity)
}

func fetchCatalogThroughProxyWithIdentity(ctx context.Context, catalogURL, proxyRaw string, identity openCodeRequestIdentity) ([]byte, int, error) {
	client, err := newProxyHTTPClient(proxyRaw)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid catalog proxy URL")
	}
	defer closeOpenCodeIdleConnections(client)
	return fetchCatalogThroughRouteWithIdentity(ctx, catalogURL, openCodeRoute{Mode: RouteProxyPool}, identity, func(openCodeRoute) (*http.Client, error) {
		return client, nil
	})
}

func fetchCatalogThroughRouteWithIdentity(ctx context.Context, catalogURL string, route openCodeRoute, identity openCodeRequestIdentity, clientFactory openCodeClientFactory) ([]byte, int, error) {
	client, err := clientFactory(route)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid OpenCode route")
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
	request.Header.Set("Authorization", openCodePublicBearer)
	applyOpenCodeRequestIdentity(request.Header, identity)
	requestClient := *client
	requestClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := requestClient.Do(request)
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
