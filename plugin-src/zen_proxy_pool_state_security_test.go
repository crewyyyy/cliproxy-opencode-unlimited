package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPoolStorePersistsProxyCredentialsPrivatelyWithoutOpenCodeKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.10:1080:proxy-user:proxy-pass", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}

	public, err := json.Marshal(store.Snapshot())
	if err != nil {
		t.Fatalf("marshal public snapshot: %v", err)
	}
	if strings.Contains(string(public), "proxy-user") || strings.Contains(string(public), "proxy-pass") {
		t.Fatal("public pool snapshot exposed proxy credentials")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode = %04o, want 0600", info.Mode().Perm())
	}
	persisted, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	if strings.Contains(string(persisted), `"opencode_api_key"`) {
		t.Fatal("pool state still contains the plugin-owned OpenCode API-key field")
	}

	reloaded, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("reload pool store: %v", err)
	}
	entries := reloaded.Snapshot().Pools[FamilyIPv6]
	if len(entries) != 1 || entries[0].Username != "proxy-user" || entries[0].Password != "proxy-pass" {
		t.Fatalf("proxy credentials did not persist for server-side transport: %#v", entries)
	}
}
