package main

import "testing"

func TestRemovingActiveLastProxySelectsValidRemainingEntry(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.5:1080:u:p\n192.0.2.6:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	if _, _, err := store.Rotate(FamilyIPv6); err != nil {
		t.Fatalf("select last proxy: %v", err)
	}
	activeID := store.Snapshot().Pools[FamilyIPv6][1].ID
	remainingID := store.Snapshot().Pools[FamilyIPv6][0].ID
	if _, err := store.Remove(FamilyIPv6, activeID); err != nil {
		t.Fatalf("remove active proxy: %v", err)
	}
	snapshot := store.Snapshot()
	if snapshot.Active[FamilyIPv6] < 0 || snapshot.Active[FamilyIPv6] >= len(snapshot.Pools[FamilyIPv6]) {
		t.Fatalf("active index %d outside remaining pool", snapshot.Active[FamilyIPv6])
	}
	if snapshot.Pools[FamilyIPv6][snapshot.Active[FamilyIPv6]].ID != remainingID {
		t.Fatal("removing the active proxy did not select the remaining entry")
	}
}

func TestRemovingBeforeActiveProxyPreservesActiveProxy(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.1:1080:u:p\n192.0.2.2:1080:u:p\n192.0.2.3:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	if _, _, err := store.Rotate(FamilyIPv6); err != nil {
		t.Fatalf("select second proxy: %v", err)
	}
	if _, _, err := store.Rotate(FamilyIPv6); err != nil {
		t.Fatalf("select third proxy: %v", err)
	}
	active := store.Snapshot().Pools[FamilyIPv6][store.Snapshot().Active[FamilyIPv6]].ID
	first := store.Snapshot().Pools[FamilyIPv6][0].ID
	if _, err := store.Remove(FamilyIPv6, first); err != nil {
		t.Fatalf("remove first proxy: %v", err)
	}
	snapshot := store.Snapshot()
	if snapshot.Pools[FamilyIPv6][snapshot.Active[FamilyIPv6]].ID != active {
		t.Fatalf("active proxy changed after deleting before it: active_index=%d entries=%#v", snapshot.Active[FamilyIPv6], snapshot.Pools[FamilyIPv6])
	}
}
