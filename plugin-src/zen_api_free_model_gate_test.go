package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestLegacyCatalogCacheWithoutFreeOnlyMarkerIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	legacy := []byte(`{"models":[{"id":"opencode/paid-model","object":"model","owned_by":"opencode","type":"chat"}],"updated_at":"2026-12-26T00:00:00Z"}`)
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatalf("write legacy catalog: %v", err)
	}
	catalog, err := loadCatalogCache(path)
	if err == nil || len(catalog.Models) != 0 {
		t.Fatalf("legacy catalog = %#v, error %v; want rejected without routed models", catalog, err)
	}
}

func TestRouteModelRejectsCatalogWithoutFreeOnlyMarker(t *testing.T) {
	catalog := Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/paid-model", Type: "chat"}}}
	got := routeModel(pluginapi.ModelRouteRequest{RequestedModel: "opencode/paid-model"}, catalog, "opencode/")
	if got.Handled {
		t.Fatalf("unvalidated catalog model was routed: %#v", got)
	}
}
