package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type Catalog struct {
	Models    []pluginapi.ModelInfo `json:"models"`
	UpdatedAt time.Time             `json:"updated_at"`
	FreeOnly  bool                  `json:"free_only"`
	Err       string                `json:"err,omitempty"`
}

type openCodeCatalogResponse struct {
	Data []struct {
		ID          string                     `json:"id"`
		Object      string                     `json:"object"`
		Created     int64                      `json:"created"`
		OwnedBy     string                     `json:"owned_by"`
		Name        string                     `json:"name"`
		Type        string                     `json:"type"`
		Description string                     `json:"description"`
		Limit       openCodeModelLimit         `json:"limit"`
		Cost        openCodeModelCost          `json:"cost"`
		API         map[string]json.RawMessage `json:"api"`
	} `json:"data"`
}

type openCodeModelLimit struct {
	Context int64 `json:"context"`
	Output  int64 `json:"output"`
}

type openCodeModelCost struct {
	Text struct {
		Input  openCodeModelPrice `json:"input"`
		Output openCodeModelPrice `json:"output"`
	} `json:"text"`
}

type openCodeModelPrice struct {
	Price *float64 `json:"price"`
}

func isKnownFreeModel(cost openCodeModelCost) bool {
	input := cost.Text.Input.Price
	output := cost.Text.Output.Price
	return input != nil && output != nil && *input == 0 && *output == 0
}

func parseCatalog(body []byte, prefix string) (Catalog, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return Catalog{}, fmt.Errorf("decode OpenCode model catalog")
	}
	data, ok := envelope["data"]
	if !ok || strings.TrimSpace(string(data)) == "null" {
		return Catalog{}, fmt.Errorf("OpenCode model catalog has no data array")
	}
	var response openCodeCatalogResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return Catalog{}, fmt.Errorf("decode OpenCode model catalog")
	}
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = "opencode/"
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	models := make([]pluginapi.ModelInfo, 0, len(response.Data))
	for _, model := range response.Data {
		id := strings.TrimSpace(model.ID)
		if id == "" || !strings.EqualFold(strings.TrimSpace(model.Type), "chat") || !isKnownFreeModel(model.Cost) {
			continue
		}
		methods := make([]string, 0, 1)
		if _, ok := model.API["chat-completions"]; ok || model.API["chat_completions"] != nil {
			methods = append(methods, "chat-completions")
		}
		if len(methods) == 0 {
			continue
		}
		name := id
		if strings.TrimSpace(model.Name) != "" {
			name = strings.TrimSpace(model.Name)
		}
		displayName := name
		if !strings.HasPrefix(id, prefix) {
			id = prefix + id
		}
		models = append(models, pluginapi.ModelInfo{
			ID:                         id,
			Object:                     "model",
			Created:                    model.Created,
			OwnedBy:                    "opencode",
			Type:                       "chat",
			DisplayName:                displayName,
			Name:                       strings.TrimPrefix(id, prefix),
			Description:                model.Description,
			InputTokenLimit:            model.Limit.Context,
			OutputTokenLimit:           model.Limit.Output,
			ContextLength:              model.Limit.Context,
			MaxCompletionTokens:        model.Limit.Output,
			SupportedGenerationMethods: methods,
			UserDefined:                false,
		})
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return Catalog{Models: models, UpdatedAt: time.Now().UTC(), FreeOnly: true}, nil
}

type modelListEntry struct {
	ID                  string `json:"id"`
	Object              string `json:"object"`
	Created             int64  `json:"created,omitempty"`
	OwnedBy             string `json:"owned_by"`
	Name                string `json:"name,omitempty"`
	Description         string `json:"description,omitempty"`
	Type                string `json:"type,omitempty"`
	ContextLength       int64  `json:"context_length,omitempty"`
	MaxCompletionTokens int64  `json:"max_completion_tokens,omitempty"`
}

func mergeCatalogResponse(body []byte, catalog Catalog) ([]byte, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf("decode model-list response")
	}
	listKey := "data"
	listRaw, ok := document[listKey]
	if !ok {
		listKey = "models"
		listRaw, ok = document[listKey]
	}
	if !ok {
		return nil, fmt.Errorf("model-list response has no model array")
	}
	var existing []json.RawMessage
	if err := json.Unmarshal(listRaw, &existing); err != nil {
		return nil, fmt.Errorf("decode model-list entries")
	}
	seen := make(map[string]struct{}, len(existing)+len(catalog.Models))
	for _, item := range existing {
		var entry struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(item, &entry); err != nil {
			continue
		}
		if entry.ID != "" {
			seen[entry.ID] = struct{}{}
		}
	}
	for _, model := range catalog.Models {
		if _, ok := seen[model.ID]; ok {
			continue
		}
		item, err := json.Marshal(modelListEntry{
			ID:                  model.ID,
			Object:              "model",
			Created:             model.Created,
			OwnedBy:             model.OwnedBy,
			Name:                model.DisplayName,
			Description:         model.Description,
			Type:                model.Type,
			ContextLength:       model.ContextLength,
			MaxCompletionTokens: model.MaxCompletionTokens,
		})
		if err != nil {
			return nil, fmt.Errorf("encode model-list entry")
		}
		existing = append(existing, item)
		seen[model.ID] = struct{}{}
	}
	updated, err := json.Marshal(existing)
	if err != nil {
		return nil, fmt.Errorf("encode model-list entries")
	}
	document[listKey] = updated
	merged, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode model-list response")
	}
	return merged, nil
}

func interceptResponse(req pluginapi.ResponseInterceptRequest, catalog Catalog) pluginapi.ResponseInterceptResponse {
	if !catalog.FreeOnly || !isOpenAIModelListSourceFormat(req.SourceFormat) || req.StatusCode < 200 || req.StatusCode >= 300 || req.Stream || req.Model != "" || req.RequestedModel != "" || len(req.Body) == 0 || len(catalog.Models) == 0 {
		return pluginapi.ResponseInterceptResponse{}
	}
	merged, err := mergeCatalogResponse(req.Body, catalog)
	if err != nil {
		return pluginapi.ResponseInterceptResponse{}
	}
	return pluginapi.ResponseInterceptResponse{Body: merged}
}

func isOpenAIModelListSourceFormat(sourceFormat string) bool {
	switch strings.ToLower(strings.TrimSpace(sourceFormat)) {
	case "openai", "openai-responses", "openai-chat-completions", "openai_chat_completions", "chat-completions", "chat_completions":
		return true
	default:
		return false
	}
}

func staticModels(_ pluginapi.StaticModelRequest, catalog Catalog) (pluginapi.ModelResponse, error) {
	if !catalog.FreeOnly {
		return pluginapi.ModelResponse{Provider: pluginID}, nil
	}
	return pluginapi.ModelResponse{Provider: pluginID, Models: append([]pluginapi.ModelInfo(nil), catalog.Models...)}, nil
}

func modelsForAuth(_ pluginapi.AuthModelRequest) (pluginapi.ModelResponse, error) {
	return pluginapi.ModelResponse{Provider: pluginID}, nil
}
