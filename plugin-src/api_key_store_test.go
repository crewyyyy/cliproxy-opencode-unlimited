package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPoolStorePersistsOpenCodeAPIKeyWithoutExposingSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	const syntheticKey = "test-only-opencode-key-placeholder"
	if err := store.SetOpenCodeAPIKey(syntheticKey); err != nil {
		t.Fatalf("save OpenCode API key: %v", err)
	}
	if !store.HasOpenCodeAPIKey() || store.OpenCodeAPIKey() != syntheticKey {
		t.Fatal("saved API key was not available to the executor")
	}

	public, err := json.Marshal(store.Snapshot())
	if err != nil {
		t.Fatalf("marshal public snapshot: %v", err)
	}
	if strings.Contains(string(public), syntheticKey) || strings.Contains(string(public), "opencode_api_key") {
		t.Fatal("public pool snapshot exposed the API key")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode = %04o, want 0600", info.Mode().Perm())
	}

	reloaded, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("reload pool store: %v", err)
	}
	if !reloaded.HasOpenCodeAPIKey() || reloaded.OpenCodeAPIKey() != syntheticKey {
		t.Fatal("OpenCode API key did not persist across reload")
	}
}
