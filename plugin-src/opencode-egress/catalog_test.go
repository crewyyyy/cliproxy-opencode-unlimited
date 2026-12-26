package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestParseCatalogExposesOnlySupportedChatModels(t *testing.T) {
	body := []byte(`{"data":[
		{"id":"gpt-5.5","name":"GPT 5.5","type":"chat","description":"Coding model","limit":{"context":200000,"output":64000},"api":{"chat-completions":{"base_url":"https://opencode.ai/inference/openai/v1"}}},
		{"id":"reasoning-model","name":"Reasoning Model","type":"chat","api":{"responses":{"base_url":"https://opencode.ai/inference/openai/v1"}}},
		{"id":"text-embedding","name":"Embedding","type":"embedding","api":{"embeddings":{"base_url":"https://opencode.ai/inference/openai/v1"}}},
		{"id":"unsupported-chat","type":"chat","api":{}}
	]}`)
	got, err := parseCatalog(body, "opencode/")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if len(got.Models) != 1 {
		t.Fatalf("model count = %d, want only one chat-completions model", len(got.Models))
	}
	if got.Models[0].ID != "opencode/gpt-5.5" || got.Models[0].Name != "gpt-5.5" || got.Models[0].DisplayName != "GPT 5.5" {
		t.Fatalf("first model = %#v", got.Models[0])
	}
	if got.Models[0].ContextLength != 200000 || got.Models[0].MaxCompletionTokens != 64000 {
		t.Fatalf("model limits = %d/%d, want 200000/64000", got.Models[0].ContextLength, got.Models[0].MaxCompletionTokens)
	}
	if len(got.Models[0].SupportedGenerationMethods) != 1 || got.Models[0].SupportedGenerationMethods[0] != "chat-completions" {
		t.Fatalf("chat model methods = %#v", got.Models[0].SupportedGenerationMethods)
	}
}

func TestParseCatalogRejectsInvalidJSON(t *testing.T) {
	if _, err := parseCatalog([]byte(`{"data":[`), "opencode/"); err == nil {
		t.Fatal("invalid catalog JSON returned no error")
	}
}

func TestParseCatalogRejectsMissingOrNullData(t *testing.T) {
	for _, body := range []string{`{}`, `{"data":null}`} {
		if _, err := parseCatalog([]byte(body), "opencode/"); err == nil {
			t.Fatalf("catalog without a model array returned no error: %s", body)
		}
	}
}

func TestMergeCatalogResponseAddsOnlyMissingModelIDs(t *testing.T) {
	body := []byte(`{"object":"list","data":[{"id":"opencode/gpt-5.5","object":"model","owned_by":"opencode-egress"},{"id":"other/model","object":"model"}]}`)
	catalog := Catalog{Models: []pluginapi.ModelInfo{
		{ID: "opencode/gpt-5.5", Object: "model", OwnedBy: "opencode-egress"},
		{ID: "opencode/new-model", Object: "model", OwnedBy: "opencode-egress", DisplayName: "New Model"},
	}}
	merged, err := mergeCatalogResponse(body, catalog)
	if err != nil {
		t.Fatalf("merge model catalog: %v", err)
	}
	var got struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(merged, &got); err != nil {
		t.Fatalf("decode merged catalog: %v", err)
	}
	if len(got.Data) != 3 || got.Data[2].ID != "opencode/new-model" || got.Data[2].DisplayName != "New Model" {
		t.Fatalf("merged catalog = %s", merged)
	}
}

func TestResponseInterceptorOnlyChangesModelCatalogResponses(t *testing.T) {
	catalog := Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/gpt-5.5", Object: "model", OwnedBy: "opencode-egress"}}}
	ordinary := []byte(`{"choices":[{"message":{"content":"hello"}}]}`)
	resp := interceptResponse(pluginapi.ResponseInterceptRequest{Model: "opencode/gpt-5.5", StatusCode: http.StatusOK, Body: ordinary}, catalog)
	if len(resp.Body) != 0 {
		t.Fatalf("ordinary response unexpectedly changed: %s", resp.Body)
	}
	list := []byte(`{"object":"list","data":[]}`)
	gemini := interceptResponse(pluginapi.ResponseInterceptRequest{SourceFormat: "gemini", StatusCode: http.StatusOK, Body: list}, catalog)
	if len(gemini.Body) != 0 {
		t.Fatalf("Gemini model-list response unexpectedly changed: %s", gemini.Body)
	}
	resp = interceptResponse(pluginapi.ResponseInterceptRequest{SourceFormat: "openai", StatusCode: http.StatusOK, Body: list}, catalog)
	if len(resp.Body) == 0 {
		t.Fatal("OpenAI model-list response was not augmented")
	}
}
