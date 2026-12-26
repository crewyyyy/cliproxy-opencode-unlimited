package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRotateAfterQuotaClearsExpiredBackoff(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.190:1080:u:p\n192.0.2.191:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	state := RotationState{FailedHops: 3, BackoffUntil: now.Add(-time.Second), LastFamily: FamilyIPv6}
	if _, err := store.SetRotationState(FamilyIPv6, state); err != nil {
		t.Fatalf("seed expired backoff: %v", err)
	}
	failedID := store.Snapshot().Pools[FamilyIPv6][0].ID
	manager := newRotationManager(store, func() time.Time { return now })
	decision, err := manager.rotateAfterQuota(FamilyIPv6, failedID)
	if err != nil {
		t.Fatalf("rotate after expired backoff: %v", err)
	}
	if !decision.Rotate || store.Snapshot().Active[FamilyIPv6] != 1 {
		t.Fatalf("decision = %#v; active index = %d", decision, store.Snapshot().Active[FamilyIPv6])
	}
	got := store.Snapshot().Rotation[FamilyIPv6]
	if got.FailedHops != 1 || !got.BackoffUntil.IsZero() {
		t.Fatalf("state after expired backoff = %#v", got)
	}
}
