package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestConfigurePluginSeedsDeepSeekFreeModelWhenCatalogCacheIsMissing(t *testing.T) {
	t.Cleanup(func() { currentRuntime.Store(nil) })
	dataDir := t.TempDir()
	raw, err := json.Marshal(map[string]any{"config_yaml": []byte("data_dir: " + filepath.ToSlash(dataDir) + "\n")})
	if err != nil {
		t.Fatalf("marshal lifecycle settings: %v", err)
	}
	if err := configurePlugin(raw); err != nil {
		t.Fatalf("configure plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get configured runtime: %v", err)
	}
	catalog := runtime.currentCatalog()
	if !catalog.FreeOnly || !catalogContainsModel(catalog, "opencode/deepseek-v4.1-flash-free") {
		t.Fatalf("startup fallback catalog = %#v, want the free DeepSeek model", catalog)
	}
	model := catalog.Models[0]
	if model.MaxCompletionTokens != 32000 || model.OutputTokenLimit != 32000 {
		t.Fatalf("fallback output limits = %d/%d, want 32000/32000", model.MaxCompletionTokens, model.OutputTokenLimit)
	}
}
