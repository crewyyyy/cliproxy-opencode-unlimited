package main

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestConcurrentQuotaFromSameProxyAdvancesPoolOnce(t *testing.T) {
	store, err := newPoolStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.201:1080:u:p\n192.0.2.202:1080:u:p\n192.0.2.203:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	failedID := store.Snapshot().Pools[FamilyIPv6][0].ID
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	rotation := newRotationManager(store, func() time.Time { return now })

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = rotation.rotateAfterQuota(FamilyIPv6, failedID)
		}()
	}
	wg.Wait()

	snapshot := store.Snapshot()
	if snapshot.Active[FamilyIPv6] != 1 {
		t.Fatalf("concurrent quota advanced active index to %d, want one advance", snapshot.Active[FamilyIPv6])
	}
	if snapshot.Rotation[FamilyIPv6].FailedHops != 1 {
		t.Fatalf("same failed proxy was counted %d times, want one", snapshot.Rotation[FamilyIPv6].FailedHops)
	}
}
