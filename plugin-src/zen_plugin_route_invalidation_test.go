package main

import (
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestManagementProxyRotationWaitsForRouteResolutionLock(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.12:1080:u:p\n192.0.2.13:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	routeMu := &sync.RWMutex{}
	runtime.routeMu = routeMu
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/session-identities.json")
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	sessions.setRouteGate(routeMu)
	runtime.sessionIDs = sessions
	first, err := resolveOpenCodeRoute(pluginSettings{RouteMode: RouteProxyPool}, runtime.pools)
	if err != nil {
		t.Fatalf("resolve first route: %v", err)
	}
	sessionID, err := sessions.GetOrCreate("locked-route-session")
	if err != nil {
		t.Fatalf("get session ID: %v", err)
	}
	if err := sessions.BindRoute(sessionID, first.key()); err != nil {
		t.Fatalf("bind route: %v", err)
	}
	body, err := json.Marshal(map[string]any{"family": FamilyIPv6})
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(managementRequest{Method: http.MethodPost, Path: managementBase + "/pool/rotate", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	routeMu.RLock()
	finished := make(chan pluginapi.ManagementResponse, 1)
	go func() {
		response, _ := handleManagementRequest(request, runtime)
		finished <- response
	}()
	select {
	case response := <-finished:
		routeMu.RUnlock()
		t.Fatalf("management mutation crossed route resolution lock with status %d", response.StatusCode)
	case <-time.After(25 * time.Millisecond):
	}
	routeMu.RUnlock()
	select {
	case response := <-finished:
		if response.StatusCode != http.StatusOK {
			t.Fatalf("rotate route returned %d", response.StatusCode)
		}
	case <-time.After(time.Second):
		t.Fatal("management rotation remained blocked after route lock release")
	}
	selected, err := resolveSessionOpenCodeRoute(pluginSettings{RouteMode: RouteProxyPool}, runtime.pools, sessionID, true, sessions)
	if err != nil {
		t.Fatalf("resolve route after rotation: %v", err)
	}
	if selected.key() == first.key() {
		t.Fatal("session route remained pinned to the previous proxy after rotation")
	}
}

func TestManagementProxyRotationDoesNotCommitWhenRouteInvalidationFails(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	before, err := runtime.pools.Add(FamilyIPv6, "192.0.2.14:1080:u:p\n192.0.2.15:1080:u:p", SchemeHTTP)
	if err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/session-identities.json")
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	runtime.sessionIDs = sessions
	if _, err := sessions.GetOrCreate("failure-fixture"); err != nil {
		t.Fatalf("create session identity: %v", err)
	}
	blockedPath := t.TempDir() + "/blocked-state"
	if err := os.Mkdir(blockedPath, 0o700); err != nil {
		t.Fatalf("create blocked persistence path: %v", err)
	}
	sessions.path = blockedPath
	response := callManagement(t, runtime, http.MethodPost, managementBase+"/pool/rotate", map[string]any{"family": FamilyIPv6})
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("rotate with failed route invalidation returned %d", response.StatusCode)
	}
	after := runtime.pools.Snapshot()
	if before.Active[FamilyIPv6] != after.Active[FamilyIPv6] {
		t.Fatal("proxy route changed despite failed session-route invalidation")
	}
}

func TestManagementProxyRotationInvalidatesSessionRouteBindings(t *testing.T) {
	runtime := newManagementTestRuntime(t)
	if _, err := runtime.pools.Add(FamilyIPv6, "192.0.2.10:1080:u:p\n192.0.2.11:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/session-identities.json")
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	runtime.sessionIDs = sessions
	sessionID, err := sessions.GetOrCreate("route-invalidation-session")
	if err != nil {
		t.Fatalf("get session ID: %v", err)
	}
	snapshot := runtime.pools.Snapshot()
	active, err := activeProxy(snapshot, FamilyIPv6)
	if err != nil {
		t.Fatalf("resolve active proxy: %v", err)
	}
	if err := sessions.BindRoute(sessionID, (openCodeRoute{Mode: RouteProxyPool, Proxy: active}).key()); err != nil {
		t.Fatalf("bind session route: %v", err)
	}
	response := callManagement(t, runtime, http.MethodPost, managementBase+"/pool/rotate", map[string]any{"family": FamilyIPv6})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("rotate route returned %d", response.StatusCode)
	}
	if _, ok := sessions.RouteKey(sessionID); ok {
		t.Fatal("manual proxy rotation left the previous session route binding active")
	}
}
