package main

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestStaticModelsPublishesCatalogUnderPluginProvider(t *testing.T) {
	catalog := Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/gpt-5.5", Object: "model", OwnedBy: "opencode"}}, FreeOnly: true}
	got, err := staticModels(pluginapi.StaticModelRequest{}, catalog)
	if err != nil {
		t.Fatalf("static models: %v", err)
	}
	if got.Provider != pluginID || len(got.Models) != 1 || got.Models[0].ID != "opencode/gpt-5.5" {
		t.Fatalf("static model response = %#v", got)
	}
}

func TestModelsForAuthDoesNotInventPluginCredentials(t *testing.T) {
	got, err := modelsForAuth(pluginapi.AuthModelRequest{})
	if err != nil {
		t.Fatalf("models for auth: %v", err)
	}
	if got.Provider != pluginID || len(got.Models) != 0 {
		t.Fatalf("per-auth model response = %#v, want empty plugin catalog", got)
	}
}
