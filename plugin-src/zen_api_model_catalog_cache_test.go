package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestCatalogCachePersistsLastValidModelsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	want := Catalog{
		Models:    []pluginapi.ModelInfo{{ID: "opencode/test-model", Object: "model", OwnedBy: "opencode", Type: "chat"}},
		UpdatedAt: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
		FreeOnly:  true,
	}
	if err := saveCatalogCache(path, want); err != nil {
		t.Fatalf("save catalog cache: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat catalog cache: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("catalog cache mode = %04o, want 0600", info.Mode().Perm())
	}
	got, err := loadCatalogCache(path)
	if err != nil {
		t.Fatalf("load catalog cache: %v", err)
	}
	if !reflect.DeepEqual(got.Models, want.Models) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("catalog cache round-trip = %#v, want %#v", got, want)
	}
}

func TestCatalogCacheRejectsMalformedData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatalf("write malformed cache fixture: %v", err)
	}
	if _, err := loadCatalogCache(path); err == nil {
		t.Fatal("malformed catalog cache returned no error")
	}
}
