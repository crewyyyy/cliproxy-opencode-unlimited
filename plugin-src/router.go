package main

import (
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func routeModel(req pluginapi.ModelRouteRequest, catalog Catalog, modelPrefix string) pluginapi.ModelRouteResponse {
	modelPrefix = strings.TrimSpace(modelPrefix)
	if modelPrefix == "" {
		modelPrefix = "opencode/"
	}
	if !strings.HasSuffix(modelPrefix, "/") {
		modelPrefix += "/"
	}
	requested := strings.TrimSpace(req.RequestedModel)
	if !strings.HasPrefix(requested, modelPrefix) {
		return pluginapi.ModelRouteResponse{Handled: false}
	}
	for _, model := range catalog.Models {
		if model.ID == requested {
			return pluginapi.ModelRouteResponse{
				Handled:    true,
				TargetKind: pluginapi.ModelRouteTargetSelf,
				Reason:     "opencode-egress model",
			}
		}
	}
	return pluginapi.ModelRouteResponse{Handled: false}
}
