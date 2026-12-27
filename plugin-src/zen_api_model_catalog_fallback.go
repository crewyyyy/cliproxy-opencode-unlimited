package main

import (
	"sort"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const deepSeekFreeModelID = "deepseek-v4.1-flash-free"

func normalizedModelPrefix(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = "opencode/"
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return prefix
}

func deepSeekFreeFallbackModel(prefix string) pluginapi.ModelInfo {
	prefix = normalizedModelPrefix(prefix)
	return pluginapi.ModelInfo{
		ID:                         prefix + deepSeekFreeModelID,
		Object:                     "model",
		OwnedBy:                    "opencode",
		Type:                       "chat",
		DisplayName:                "DeepSeek V4.1 Flash 1214 Free",
		Name:                       deepSeekFreeModelID,
		Description:                "DeepSeek V4.1 Flash 1214 Free",
		OutputTokenLimit:           32000,
		MaxCompletionTokens:        32000,
		SupportedGenerationMethods: []string{"chat-completions"},
		UserDefined:                false,
	}
}

func ensureFreeCatalogSeed(catalog Catalog, prefix string) Catalog {
	fallback := deepSeekFreeFallbackModel(prefix)
	if !catalog.FreeOnly {
		catalog = Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{fallback}}
	} else if !catalogContainsModel(catalog, fallback.ID) {
		catalog.Models = append(catalog.Models, fallback)
	}
	catalog.FreeOnly = true
	if catalog.UpdatedAt.IsZero() {
		catalog.UpdatedAt = time.Now().UTC()
	}
	sort.Slice(catalog.Models, func(i, j int) bool { return catalog.Models[i].ID < catalog.Models[j].ID })
	return catalog
}
