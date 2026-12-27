package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRotateAfterQuotaUsesExpectedCooldown(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		lastHopAge  time.Duration
		lastGoodAge time.Duration
		wantWait    time.Duration
	}{
		{name: "normal cooldown", lastHopAge: 20 * time.Second, lastGoodAge: 4 * time.Minute, wantWait: 55 * time.Second},
		{name: "recent relimit hunt gap", lastHopAge: 5 * time.Second, lastGoodAge: 5 * time.Second, wantWait: 7 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
			if err != nil {
				t.Fatalf("new pool store: %v", err)
			}
			if _, err := store.Add(FamilyIPv6, "192.0.2.40:1080:u:p\n192.0.2.41:1080:u:p", SchemeHTTP); err != nil {
				t.Fatalf("add proxies: %v", err)
			}
			state := RotationState{LastHop: now.Add(-tc.lastHopAge), LastGoodHop: now.Add(-tc.lastGoodAge), LastFamily: FamilyIPv6}
			if _, err := store.SetRotationState(FamilyIPv6, state); err != nil {
				t.Fatalf("seed rotation state: %v", err)
			}
			failedID := store.Snapshot().Pools[FamilyIPv6][0].ID
			manager := newRotationManager(store, func() time.Time { return now })
			decision, err := manager.rotateAfterQuota(FamilyIPv6, failedID)
			if err != nil {
				t.Fatalf("rotate after quota: %v", err)
			}
			if decision.Wait != tc.wantWait || decision.Rotate || store.Snapshot().Active[FamilyIPv6] != 0 {
				t.Fatalf("rotation decision/state = %#v/%#v, want wait %s and no advance", decision, store.Snapshot(), tc.wantWait)
			}
		})
	}
}

func TestRotateAfterQuotaPersistsPauseAfterThirdFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.50:1080:u:p\n192.0.2.51:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxies: %v", err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	state := RotationState{LastHop: now.Add(-100 * time.Second), LastGoodHop: now.Add(-4 * time.Minute), FailedHops: 2, LastFamily: FamilyIPv6}
	if _, err := store.SetRotationState(FamilyIPv6, state); err != nil {
		t.Fatalf("seed rotation state: %v", err)
	}
	failedID := store.Snapshot().Pools[FamilyIPv6][0].ID
	manager := newRotationManager(store, func() time.Time { return now })
	decision, err := manager.rotateAfterQuota(FamilyIPv6, failedID)
	if err != nil {
		t.Fatalf("rotate after quota: %v", err)
	}
	if !decision.PausedUntil.Equal(now.Add(3*time.Minute)) || store.Snapshot().Active[FamilyIPv6] != 0 {
		t.Fatalf("third quota decision/state = %#v/%#v", decision, store.Snapshot())
	}
	reloaded, err := newPoolStore(path)
	if err != nil {
		t.Fatalf("reload pool store: %v", err)
	}
	persisted := reloaded.Snapshot().Rotation[FamilyIPv6]
	if persisted.FailedHops != 3 || !persisted.BackoffUntil.Equal(now.Add(3*time.Minute)) {
		t.Fatalf("persisted rotation state = %#v", persisted)
	}
}

func TestRotationManagerSuccessAndManualResetPersist(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.60:1080:u:p\n192.0.2.61:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxies: %v", err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	manager := newRotationManager(store, func() time.Time { return now })
	proxyID := store.Snapshot().Pools[FamilyIPv6][0].ID
	if _, err := store.SetRotationState(FamilyIPv6, RotationState{FailedHops: 2, BackoffUntil: now.Add(time.Minute), LastFamily: FamilyIPv6}); err != nil {
		t.Fatalf("seed rotation state: %v", err)
	}
	if err := manager.markSuccess(FamilyIPv6, proxyID); err != nil {
		t.Fatalf("mark successful use: %v", err)
	}
	state := store.Snapshot().Rotation[FamilyIPv6]
	if state.FailedHops != 0 || !state.BackoffUntil.IsZero() || !state.LastGoodHop.Equal(now) {
		t.Fatalf("rotation state after success = %#v", state)
	}
	if err := manager.reset(FamilyIPv6); err != nil {
		t.Fatalf("reset rotation: %v", err)
	}
	state = store.Snapshot().Rotation[FamilyIPv6]
	if state.FailedHops != 0 || !state.BackoffUntil.IsZero() || !state.LastGoodHop.IsZero() {
		t.Fatalf("rotation state after manual reset = %#v", state)
	}
}
