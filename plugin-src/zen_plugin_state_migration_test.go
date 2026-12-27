package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigurePluginMigratesLegacyStateAndDropsKey(t *testing.T) {
	root := t.TempDir()
	oldDataDir := filepath.Join(root, "opencode-egress")
	newDataDir := filepath.Join(root, "cliproxy-opencode-unlimited")
	oldStatePath := filepath.Join(oldDataDir, "state.json")

	oldStore, err := newPoolStore(oldStatePath)
	if err != nil {
		t.Fatalf("create legacy state: %v", err)
	}
	if _, err := oldStore.Add(FamilyIPv6, "192.0.2.10:8080:legacy-user:legacy-pass", SchemeHTTP); err != nil {
		t.Fatalf("seed legacy proxy: %v", err)
	}
	rotation := RotationState{LastHop: time.Unix(1_800_000_000, 0), FailedHops: 2, LastFamily: FamilyIPv6}
	if _, err := oldStore.SetRotationState(FamilyIPv6, rotation); err != nil {
		t.Fatalf("seed legacy rotation: %v", err)
	}
	legacyState, err := os.ReadFile(oldStatePath)
	if err != nil {
		t.Fatalf("read legacy state fixture: %v", err)
	}
	var legacyDocument map[string]json.RawMessage
	if err := json.Unmarshal(legacyState, &legacyDocument); err != nil {
		t.Fatalf("decode legacy state fixture: %v", err)
	}
	legacyKey, err := json.Marshal("legacy-key-fixture")
	if err != nil {
		t.Fatalf("marshal legacy key fixture: %v", err)
	}
	legacyDocument["opencode_api_key"] = legacyKey
	legacyState, err = json.Marshal(legacyDocument)
	if err != nil {
		t.Fatalf("encode legacy state fixture: %v", err)
	}
	if err := os.WriteFile(oldStatePath, legacyState, 0o600); err != nil {
		t.Fatalf("write legacy state fixture: %v", err)
	}

	config, err := json.Marshal(struct {
		ConfigYAML []byte `json:"config_yaml"`
	}{ConfigYAML: []byte("data_dir: " + newDataDir + "\n")})
	if err != nil {
		t.Fatalf("marshal plugin config: %v", err)
	}
	defer shutdownPlugin()
	if err := configurePlugin(config); err != nil {
		t.Fatalf("configure renamed plugin: %v", err)
	}
	runtime, err := getCurrentRuntime()
	if err != nil {
		t.Fatalf("get configured runtime: %v", err)
	}
	snapshot := runtime.pools.Snapshot()
	if len(snapshot.Pools[FamilyIPv6]) != 1 || snapshot.Pools[FamilyIPv6][0].Host != "192.0.2.10" {
		t.Fatalf("migrated IPv6 pool = %#v, want the legacy proxy", snapshot.Pools[FamilyIPv6])
	}
	if got := snapshot.Rotation[FamilyIPv6]; got.FailedHops != 2 || !got.LastHop.Equal(rotation.LastHop) {
		t.Fatalf("migrated rotation = %#v, want %#v", got, rotation)
	}

	for _, path := range []string{oldStatePath, filepath.Join(newDataDir, "state.json")} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read migrated state %s: %v", path, err)
		}
		if strings.Contains(string(data), "legacy-key-fixture") || strings.Contains(string(data), `"opencode_api_key"`) {
			t.Fatalf("migrated state %s still contains the legacy API key", path)
		}
	}
}
