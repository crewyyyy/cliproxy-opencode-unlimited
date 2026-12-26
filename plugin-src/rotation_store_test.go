package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPoolStorePersistsRotationBackoffAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	want := RotationState{
		LastHop:      now,
		LastGoodHop:  now,
		FailedHops:   2,
		BackoffUntil: now.Add(3 * time.Minute),
		LastFamily:   FamilyIPv6,
	}
	if _, err := store.SetRotationState(FamilyIPv6, want); err != nil {
		t.Fatalf("persist rotation state: %v", err)
	}

	reloaded, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("reload pool store: %v", err)
	}
	got := reloaded.Snapshot().Rotation[FamilyIPv6]
	if got.FailedHops != want.FailedHops || got.LastFamily != want.LastFamily || !got.LastHop.Equal(want.LastHop) || !got.LastGoodHop.Equal(want.LastGoodHop) || !got.BackoffUntil.Equal(want.BackoffUntil) {
		t.Fatalf("rotation state after reload = %#v, want %#v", got, want)
	}
}
