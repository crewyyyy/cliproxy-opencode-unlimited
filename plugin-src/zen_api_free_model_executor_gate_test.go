package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDirectExecutorRejectsUnlistedFreeModel(t *testing.T) {
	store, err := newPoolStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatalf("new pool store: %v", err)
	}
	if _, err := store.Add(FamilyIPv6, "192.0.2.90:1080:u:p", SchemeHTTP); err != nil {
		t.Fatalf("add proxy: %v", err)
	}
	catalog := Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: "opencode/deepseek-v4.1-flash-free"}}}
	calls := 0
	factory := func(openCodeRoute) (*http.Client, error) {
		calls++
		return http.DefaultClient, nil
	}
	request := pluginapi.ExecutorRequest{Model: "opencode/paid-model", Format: "openai", Payload: []byte(`{"model":"opencode/paid-model"}`)}
	_, err = executeWithClientFactory(context.Background(), request, store, newRotationManager(store, nil), pluginSettings{ModelPrefix: "opencode/"}, catalog, "http://opencode.test/v1", factory)
	if err == nil {
		t.Fatal("unlisted model was executed")
	}
	if calls != 0 {
		t.Fatalf("executor contacted upstream for an unlisted model: %d calls", calls)
	}
}
