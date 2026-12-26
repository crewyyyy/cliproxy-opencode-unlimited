package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPoolStoreRotatesRoundRobinWithinSelectedFamily(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv4, "192.0.2.1:1080:u:p\n192.0.2.2:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add IPv4 pool: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.10:1080:u:p\n192.0.2.11:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add IPv6 pool: %v", err)
	}
	if _, err := store.SelectFamily(FamilyIPv6); err != nil {
		t.Fatalf("select IPv6 family: %v", err)
	}

	first, _, err := store.Rotate(FamilyIPv6)
	if err != nil {
		t.Fatalf("rotate first time: %v", err)
	}
	second, _, err := store.Rotate(FamilyIPv6)
	if err != nil {
		t.Fatalf("rotate second time: %v", err)
	}
	if first.Host != "192.0.2.11" || second.Host != "192.0.2.10" {
		t.Fatalf("IPv6 rotation = %q then %q, want .11 then .10", first.Host, second.Host)
	}
	if got := store.Snapshot().ActiveFamily; got != FamilyIPv6 {
		t.Fatalf("active family = %q, want ipv6", got)
	}
}

func TestPoolStorePersistsStateWithRestrictedFileModeAndRedactedJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.20:1080:private-user:private-pass", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("state file mode = %04o, want 0600", mode)
	}

	encoded, err := json.Marshal(store.Snapshot())
	if err != nil {
		t.Fatalf("marshal public snapshot: %v", err)
	}
	if strings.Contains(string(encoded), "private-user") || strings.Contains(string(encoded), "private-pass") {
		t.Fatalf("snapshot exposed credentials: %s", encoded)
	}

	reloaded, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("reload pool store: %v", err)
	}
	snapshot := reloaded.Snapshot()
	if len(snapshot.Pools[FamilyIPv6]) != 1 || snapshot.Pools[FamilyIPv6][0].Password != "private-pass" {
		t.Fatalf("persisted state did not round-trip: %#v", snapshot)
	}
}

func TestPoolStoreRejectsMissingRemovalAndEmptyFamilySelection(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Remove(FamilyIPv4, "missing"); err == nil {
		t.Fatal("removing a missing proxy returned no error")
	}
	if _, err := store.SelectFamily(FamilyIPv4); err == nil {
		t.Fatal("selecting an empty family returned no error")
	}
}

func TestPoolStoreConcurrentSnapshotsAndRotations(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "nested", "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.30:1080:u:p\n192.0.2.31:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxies: %v", err)
	}
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_, _, _ = store.Rotate(FamilyIPv6)
				_ = store.Snapshot()
			}
		}()
	}
	wg.Wait()
}

func TestPoolStoreAddingNewProxyClearsAutomaticBackoff(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.50:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add initial proxy: %v", err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	paused := RotationState{FailedHops: 3, BackoffUntil: now.Add(3 * time.Minute), LastFamily: FamilyIPv6}
	if _, err := store.SetRotationState(FamilyIPv6, paused); err != nil {
		t.Fatalf("set backoff state: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.51:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add fresh proxy: %v", err)
	}
	got := store.Snapshot().Rotation[FamilyIPv6]
	if got.FailedHops != 0 || !got.BackoffUntil.IsZero() {
		t.Fatalf("rotation state after adding proxy = %#v, want cleared backoff", got)
	}
}
