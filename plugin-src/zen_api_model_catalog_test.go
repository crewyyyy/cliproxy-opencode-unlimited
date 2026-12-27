package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestParseCatalogIncludesOnlyKnownFreeChatModels(t *testing.T) {
	body := []byte(`{"data":[
		{"id":"deepseek-v4.1-flash-free","name":"DeepSeek V4.1 Flash 1214 Free","type":"chat","cost":{"text":{"input":{"price":0},"output":{"price":0}}},"api":{"chat-completions":{}}},
		{"id":"paid-model","name":"Paid Model","type":"chat","cost":{"text":{"input":{"price":0.01},"output":{"price":0.02}}},"api":{"chat-completions":{}}},
		{"id":"unknown-price-model","name":"Unknown Price","type":"chat","api":{"chat-completions":{}}},
		{"id":"responses-only-free","name":"Responses Only","type":"chat","cost":{"text":{"input":{"price":0},"output":{"price":0}}},"api":{"responses":{}}}
	]}`)
	got, err := parseCatalog(body, "opencode/")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if len(got.Models) != 1 || got.Models[0].ID != "opencode/deepseek-v4.1-flash-free" {
		t.Fatalf("free model catalog = %#v, want only opencode/deepseek-v4.1-flash-free", got.Models)
	}
}

func TestParseCatalogKeepsDeepSeekV4FlashFree(t *testing.T) {
	body := []byte(`{"data":[
		{"id":"deepseek-v4.1-flash-free","name":"DeepSeek V4.1 Flash 1214 Free","type":"chat","cost":{"text":{"input":{"price":0},"output":{"price":0}}},"api":{"chat-completions":{}}},
		{"id":"other-model","name":"Other Model","type":"chat","cost":{"text":{"input":{"price":0},"output":{"price":0.01}}},"api":{"chat-completions":{}}}
	]}`)
	got, err := parseCatalog(body, "opencode/")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if len(got.Models) != 1 || got.Models[0].ID != "opencode/deepseek-v4.1-flash-free" || got.Models[0].DisplayName != "DeepSeek V4.1 Flash 1214 Free" {
		t.Fatalf("DeepSeek model = %#v, want free 1214 model only", got.Models)
	}
}

func TestParseCatalogExposesOnlySupportedFreeChatModels(t *testing.T) {
	body := []byte(`{"data":[
		{"id":"free-chat","name":"Free Chat","type":"chat","description":"Coding model","limit":{"context":200000,"output":64000},"cost":{"text":{"input":{"price":0},"output":{"price":0}}},"api":{"chat-completions":{"base_url":"https://opencode.ai/inference/openai/v1"}}},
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
	if got.Models[0].ID != "opencode/free-chat" || got.Models[0].Name != "free-chat" || got.Models[0].DisplayName != "Free Chat" {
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
	body := []byte(`{"object":"list","data":[{"id":"opencode/free-chat","object":"model","owned_by":"cliproxy-opencode-unlimited"},{"id":"other/model","object":"model"}]}`)
	catalog := Catalog{Models: []pluginapi.ModelInfo{
		{ID: "opencode/free-chat", Object: "model", OwnedBy: "cliproxy-opencode-unlimited"},
		{ID: "opencode/new-model", Object: "model", OwnedBy: "cliproxy-opencode-unlimited", DisplayName: "New Model"},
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
	catalog := Catalog{Models: []pluginapi.ModelInfo{{ID: "opencode/free-chat", Object: "model", OwnedBy: "cliproxy-opencode-unlimited"}}, FreeOnly: true}
	ordinary := []byte(`{"choices":[{"message":{"content":"hello"}}]}`)
	resp := interceptResponse(pluginapi.ResponseInterceptRequest{Model: "opencode/free-chat", StatusCode: http.StatusOK, Body: ordinary}, catalog)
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
