package main

import (
	"embed"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed web/*
var webFS embed.FS

func servePluginResource(path string) pluginapi.ManagementResponse {
	assets := map[string]struct {
		file        string
		contentType string
		cache       string
	}{
		"/admin":                               {file: "web/zen_proxy_pool_dashboard.html", contentType: "text/html; charset=utf-8", cache: "no-store"},
		"/assets/zen_proxy_pool_dashboard.js":  {file: "web/zen_proxy_pool_dashboard.js", contentType: "application/javascript; charset=utf-8", cache: "no-cache"},
		"/assets/zen_proxy_pool_dashboard.css": {file: "web/zen_proxy_pool_dashboard.css", contentType: "text/css; charset=utf-8", cache: "no-cache"},
	}
	asset, ok := assets[strings.TrimSpace(path)]
	if !ok {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusNotFound,
			Headers:    http.Header{"Cache-Control": []string{"no-store"}},
			Body:       []byte("not found"),
		}
	}
	body, err := webFS.ReadFile(asset.file)
	if err != nil {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusNotFound,
			Headers:    http.Header{"Cache-Control": []string{"no-store"}},
			Body:       []byte("asset not found"),
		}
	}
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers: http.Header{
			"Content-Type":           []string{asset.contentType},
			"Cache-Control":          []string{asset.cache},
			"X-Content-Type-Options": []string{"nosniff"},
		},
		Body: body,
	}
}
