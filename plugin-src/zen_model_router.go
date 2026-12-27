package main

import (
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func catalogContainsModel(catalog Catalog, modelID string) bool {
	for _, model := range catalog.Models {
		if model.ID == modelID {
			return true
		}
	}
	return false
}

func routeModel(req pluginapi.ModelRouteRequest, catalog Catalog, modelPrefix string) pluginapi.ModelRouteResponse {
	if !catalog.FreeOnly {
		return pluginapi.ModelRouteResponse{Handled: false}
	}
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
				Reason:     "cliproxy-opencode-unlimited model",
			}
		}
	}
	return pluginapi.ModelRouteResponse{Handled: false}
}
