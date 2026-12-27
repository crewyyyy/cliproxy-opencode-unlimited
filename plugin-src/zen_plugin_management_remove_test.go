package main

import (
	"net/http"
	"testing"
)

func TestManagementDeleteRemovesPoolEntryWithoutRestart(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.160:1080:u:p\n192.0.2.161:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	entries := runtime.pools.Snapshot().Pools[FamilyIPv6]
	response := callManagement(t, runtime, http.MethodDelete, "/v0/management/plugins/cliproxy-opencode-unlimited/pool", map[string]any{"family": "ipv6", "id": entries[0].ID})
	if response.StatusCode != http.StatusOK || len(runtime.pools.Snapshot().Pools[FamilyIPv6]) != 1 {
		t.Fatalf("delete response/state = %d/%d", response.StatusCode, len(runtime.pools.Snapshot().Pools[FamilyIPv6]))
	}
}
