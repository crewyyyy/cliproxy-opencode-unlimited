package main

import (
	"net/http"
	"testing"
	"time"
)

func TestManagementManualRotateAdvancesNodeAndClearsBackoff(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.150:1080:u:p\n192.0.2.151:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	if _, err := runtime.pools.SetRotationState(FamilyIPv6, RotationState{FailedHops: 3, BackoffUntil: now.Add(3 * time.Minute), LastFamily: FamilyIPv6}); err != nil {
		t.Fatalf("set backoff state: %v", err)
	}
	response := callManagement(t, runtime, http.MethodPost, "/v0/management/plugins/cliproxy-opencode-unlimited/pool/rotate", map[string]any{"family": "ipv6"})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("manual rotate status = %d, want 200", response.StatusCode)
	}
	snapshot := runtime.pools.Snapshot()
	state := snapshot.Rotation[FamilyIPv6]
	if snapshot.Active[FamilyIPv6] != 1 || state.FailedHops != 0 || !state.BackoffUntil.IsZero() || state.LastHop.IsZero() {
		t.Fatalf("manual rotation state = %#v / %#v", snapshot, state)
	}
}
