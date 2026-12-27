package main

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestRouteModelHandlesOnlyPublishedOpenCodeModels(t *testing.T) {
	catalog := Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{
		{ID: "opencode/gpt-5.5", Name: "gpt-5.5"},
	}}
	got := routeModel(pluginapi.ModelRouteRequest{RequestedModel: "opencode/gpt-5.5"}, catalog, "opencode/")
	if !got.Handled || got.TargetKind != pluginapi.ModelRouteTargetSelf {
		t.Fatalf("published model route = %#v, want handled self route", got)
	}

	unknown := routeModel(pluginapi.ModelRouteRequest{RequestedModel: "opencode/not-in-catalog"}, catalog, "opencode/")
	if unknown.Handled {
		t.Fatalf("unknown model was handled: %#v", unknown)
	}
	unrelated := routeModel(pluginapi.ModelRouteRequest{RequestedModel: "anthropic/claude"}, catalog, "opencode/")
	if unrelated.Handled {
		t.Fatalf("unrelated provider model was handled: %#v", unrelated)
	}
}
