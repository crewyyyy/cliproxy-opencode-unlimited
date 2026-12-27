package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestOpenCodeIdentityUsesClaudeCodeSessionHeader(t *testing.T) {
	req := pluginapi.ExecutorRequest{Headers: http.Header{"x-claude-code-session-id": []string{"claude-session-fixture"}}}
	store, err := newOpenCodeSessionStore(t.TempDir() + "/session-identities.json")
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	first, err := makeOpenCodeRequestIdentityWithStore(req, "", store)
	if err != nil {
		t.Fatalf("first identity: %v", err)
	}
	second, err := makeOpenCodeRequestIdentityWithStore(req, "", store)
	if err != nil {
		t.Fatalf("second identity: %v", err)
	}
	if first.sessionID != second.sessionID {
		t.Fatal("Claude Code session header did not produce a stable OpenCode session ID")
	}
	if len(first.sessionID) != 30 || !strings.HasPrefix(first.sessionID, "ses_") {
		t.Fatalf("session ID shape = %q", first.sessionID)
	}
}

func TestChildSessionUsesParentIDForParentAndDefaultAffinity(t *testing.T) {
	store, err := newOpenCodeSessionStore(t.TempDir() + "/sessions.json")
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	parentRequest := pluginapi.ExecutorRequest{Headers: http.Header{"x-claude-code-session-id": {"parent-seed"}}}
	parent, err := makeOpenCodeRequestIdentityWithStore(parentRequest, "", store)
	if err != nil {
		t.Fatalf("make parent identity: %v", err)
	}
	childRequest := pluginapi.ExecutorRequest{Headers: http.Header{"x-parent-session-id": {"parent-seed"}}}
	child, err := makeOpenCodeRequestIdentityWithStore(childRequest, "", store)
	if err != nil {
		t.Fatalf("make child identity: %v", err)
	}
	if child.parentSessionID != parent.sessionID || child.affinity != parent.sessionID {
		t.Fatalf("child parent/affinity = %q/%q, want parent session %q", child.parentSessionID, child.affinity, parent.sessionID)
	}
}

func TestOpenCodeIdentityDropsInvalidParentHeader(t *testing.T) {
	request := pluginapi.ExecutorRequest{Headers: http.Header{"x-opencode-parent-session-id": {"not-a-session"}}}
	identity, err := makeOpenCodeRequestIdentity(request, "")
	if err != nil {
		t.Fatalf("make identity: %v", err)
	}
	if identity.parentSessionID != "" {
		t.Fatalf("invalid parent session ID was forwarded: %q", identity.parentSessionID)
	}
}

func TestOpenCodeIdentityUsesConfiguredProjectIDWhenClientHasNoProject(t *testing.T) {
	req := pluginapi.ExecutorRequest{Headers: http.Header{"x-claude-code-session-id": []string{"claude-session-fixture"}}}
	const projectID = "0123456789abcdef0123456789abcdef01234567"
	identity, err := makeOpenCodeRequestIdentity(req, projectID)
	if err != nil {
		t.Fatalf("make identity: %v", err)
	}
	if identity.projectID != projectID {
		t.Fatal("configured project ID was not used")
	}
}

func TestOpenCodeIdentityUsesStableHostSessionMetadata(t *testing.T) {
	req := pluginapi.ExecutorRequest{
		Headers: http.Header{"x-session-affinity": []string{"host-affinity"}},
		Metadata: map[string]any{
			"session_id":        "host-session-123",
			"parent_session_id": "host-parent-456",
			"project_id":        "project-42",
		},
	}
	store, err := newOpenCodeSessionStore(t.TempDir() + "/session-identities.json")
	if err != nil {
		t.Fatalf("new session store: %v", err)
	}
	first, err := makeOpenCodeRequestIdentityWithStore(req, "", store)
	if err != nil {
		t.Fatalf("first identity: %v", err)
	}
	second, err := makeOpenCodeRequestIdentityWithStore(req, "", store)
	if err != nil {
		t.Fatalf("second identity: %v", err)
	}
	if first.sessionID != second.sessionID || first.parentSessionID != second.parentSessionID || first.projectID != second.projectID || first.affinity != "host-affinity" {
		t.Fatalf("identity is not stable or metadata was ignored: first=%#v second=%#v", first, second)
	}
	if first.sessionID == "" || first.parentSessionID == "" {
		t.Fatalf("session metadata did not produce OpenCode IDs: %#v", first)
	}
	if len(first.sessionID) != 30 || len(first.parentSessionID) != 30 {
		t.Fatalf("OpenCode session IDs do not match the observed native shape")
	}
	for _, id := range []string{first.sessionID, first.parentSessionID} {
		for _, char := range id[4:] {
			if !strings.ContainsRune("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", char) {
				t.Fatal("OpenCode session ID contains a non-native character")
			}
		}
	}
}
