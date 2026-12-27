package main

import (
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestGeneratedSessionIDUsesOpenCodeDescendingTimestampPrefix(t *testing.T) {
	req := pluginapi.ExecutorRequest{Headers: http.Header{"x-claude-code-session-id": {"timestamp-fixture"}}}
	identity, err := makeOpenCodeRequestIdentity(req, "")
	if err != nil {
		t.Fatalf("make request identity: %v", err)
	}
	if len(identity.sessionID) != 30 || identity.sessionID[:4] != "ses_" {
		t.Fatalf("session ID shape = %q", identity.sessionID)
	}
	prefix, err := hex.DecodeString(identity.sessionID[4:16])
	if err != nil || len(prefix) != 6 {
		t.Fatalf("session timestamp prefix is not 6-byte hex: %q", identity.sessionID[4:16])
	}
	var encoded uint64
	for _, b := range prefix {
		encoded = encoded<<8 | uint64(b)
	}
	const mask48 = uint64(1<<48) - 1
	const mask36 = uint64(1<<36) - 1
	generatedMillis := (^encoded & mask48) >> 12
	nowMillis := uint64(time.Now().UnixMilli()) & mask36
	distance := (generatedMillis - nowMillis) & mask36
	if distance > mask36/2 {
		distance = (nowMillis - generatedMillis) & mask36
	}
	if distance > 10_000 {
		t.Fatalf("session ID prefix does not encode a recent OpenCode descending timestamp: distance=%dms", distance)
	}
}

func TestEphemeralSessionDoesNotPersistRouteBinding(t *testing.T) {
	pools, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatalf("new proxy pool: %v", err)
	}
	if _, err := pools.Add(FamilyIPv6, "192.0.2.21:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/session-identities.json")
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	identity, err := makeOpenCodeRequestIdentityWithStore(pluginapi.ExecutorRequest{}, "", sessions)
	if err != nil {
		t.Fatalf("make ephemeral identity: %v", err)
	}
	if identity.stableSession {
		t.Fatal("request without inbound session identity was marked stable")
	}
	if _, err := resolveSessionOpenCodeRoute(pluginSettings{RouteMode: RouteProxyPool}, pools, identity.sessionID, identity.stableSession, sessions); err != nil {
		t.Fatalf("resolve ephemeral route: %v", err)
	}
	if _, ok := sessions.RouteKey(identity.sessionID); ok {
		t.Fatal("ephemeral session created a persistent route binding")
	}
}

func TestSessionRouteBindingSurvivesPoolSelectionUntilInvalidated(t *testing.T) {
	pools, err := newPoolStore(t.TempDir() + "/pool.json")
	if err != nil {
		t.Fatalf("new proxy pool: %v", err)
	}
	if _, err := pools.Add(FamilyIPv6, "192.0.2.10:1080:u:p\n192.0.2.11:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy pool: %v", err)
	}
	sessionDir := t.TempDir()
	sessionPath := filepath.Join(sessionDir, "session-identities.json")
	sessions, err := newOpenCodeSessionStore(sessionPath)
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	stateInfo, err := os.Stat(sessionPath)
	if err != nil {
		t.Fatalf("stat session state file: %v", err)
	}
	if stateInfo.Mode().Perm() != 0o600 {
		t.Fatalf("session state file mode = %o, want 600", stateInfo.Mode().Perm())
	}
	dirInfo, err := os.Stat(sessionDir)
	if err != nil {
		t.Fatalf("stat session state directory: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("session state directory mode = %o, want 700", dirInfo.Mode().Perm())
	}
	settings := pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteProxyPool}
	request := pluginapi.ExecutorRequest{
		Model:   "opencode/test-model",
		Format:  "openai",
		Headers: http.Header{"x-claude-code-session-id": {"route-session-fixture"}},
		Payload: []byte(`{"model":"opencode/test-model","messages":[]}`),
	}
	var selected []string
	factory := func(route openCodeRoute) (*http.Client, error) {
		selected = append(selected, route.Proxy.ID)
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`)), Request: request}, nil
		})}, nil
	}
	call := func() {
		t.Helper()
		if _, err := executeWithSessionStore(context.Background(), request, pools, newRotationManager(pools, nil), settings, sessions, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: request.Model}}}, "http://opencode.test/v1", factory); err != nil {
			t.Fatalf("execute session request: %v", err)
		}
	}
	call()
	first := selected[len(selected)-1]
	if _, _, err := pools.Rotate(FamilyIPv6); err != nil {
		t.Fatalf("rotate pool fixture: %v", err)
	}
	sessions, err = newOpenCodeSessionStore(sessionPath)
	if err != nil {
		t.Fatalf("reopen session store: %v", err)
	}
	call()
	if selected[len(selected)-1] != first {
		t.Fatal("existing session changed proxy without route-binding invalidation")
	}
	if err := sessions.InvalidateRouteBindings(); err != nil {
		t.Fatalf("invalidate route bindings: %v", err)
	}
	call()
	if selected[len(selected)-1] == first {
		t.Fatal("invalidated session route stayed pinned to the old proxy")
	}
}
