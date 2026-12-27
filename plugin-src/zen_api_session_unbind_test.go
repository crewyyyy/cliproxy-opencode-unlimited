package main

import (
	"strings"
	"testing"
)

func TestUnbindFailedProxyKeepsOtherSessionBindings(t *testing.T) {
	store, err := newOpenCodeSessionStore(t.TempDir() + "/sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	first := "ses_" + strings.Repeat("A", 26)
	second := "ses_" + strings.Repeat("B", 26)
	firstRoute := "proxy:" + strings.Repeat("a", 24) + ":http"
	secondRoute := "proxy:" + strings.Repeat("b", 24) + ":http"
	if err := store.BindRoute(first, firstRoute); err != nil {
		t.Fatal(err)
	}
	if err := store.BindRoute(second, secondRoute); err != nil {
		t.Fatal(err)
	}
	if err := store.UnbindRoute(first, firstRoute); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.RouteKey(first); ok {
		t.Fatal("failed route still bound")
	}
	if route, ok := store.RouteKey(second); !ok || route != secondRoute {
		t.Fatalf("unrelated route binding lost: %q, %v", route, ok)
	}
	if err := store.UnbindRoute(second, firstRoute); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.RouteKey(second); !ok {
		t.Fatal("stale refusal cleared a different route")
	}
}
