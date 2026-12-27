package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const maxCatalogCacheBytes = 8 << 20

type catalogCacheFile struct {
	Models    []pluginapi.ModelInfo `json:"models"`
	UpdatedAt time.Time             `json:"updated_at"`
	FreeOnly  bool                  `json:"free_only"`
}

func saveCatalogCache(path string, catalog Catalog) error {
	if !catalog.FreeOnly {
		return fmt.Errorf("catalog is not marked free-only")
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("catalog cache path is required")
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create catalog cache directory")
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return fmt.Errorf("secure catalog cache directory")
	}
	data, err := json.Marshal(catalogCacheFile{Models: catalog.Models, UpdatedAt: catalog.UpdatedAt, FreeOnly: true})
	if err != nil {
		return fmt.Errorf("encode catalog cache")
	}
	if len(data) > maxCatalogCacheBytes {
		return fmt.Errorf("catalog cache is too large")
	}
	temporary, err := os.CreateTemp(directory, ".opencode-catalog-*")
	if err != nil {
		return fmt.Errorf("create temporary catalog cache")
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("secure temporary catalog cache")
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write catalog cache")
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("sync catalog cache")
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close catalog cache")
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace catalog cache")
	}
	return nil
}

func loadCatalogCache(path string) (Catalog, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return Catalog{}, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Catalog{}, nil
	}
	if err != nil {
		return Catalog{}, fmt.Errorf("inspect catalog cache")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxCatalogCacheBytes {
		return Catalog{}, fmt.Errorf("catalog cache is not a valid regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Catalog{}, fmt.Errorf("read catalog cache")
	}
	var cached catalogCacheFile
	if err := json.Unmarshal(data, &cached); err != nil {
		return Catalog{}, fmt.Errorf("decode catalog cache")
	}
	if !cached.FreeOnly {
		return Catalog{}, fmt.Errorf("catalog cache is not free-only validated")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return Catalog{}, fmt.Errorf("secure catalog cache")
	}
	return Catalog{Models: append([]pluginapi.ModelInfo(nil), cached.Models...), UpdatedAt: cached.UpdatedAt, FreeOnly: true}, nil
}
