package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type pluginRuntime struct {
	settings        pluginSettings
	pools           *poolStore
	rotation        *RotationManager
	host            HostCaller
	catalogPath     string
	openCodeBaseURL string
	clientFactory   openCodeClientFactory

	catalogMu sync.RWMutex
	catalog   Catalog
}

var currentRuntime atomic.Pointer[pluginRuntime]

func configurePlugin(raw []byte) error {
	settings, err := parsePluginSettings(raw)
	if err != nil {
		return err
	}
	store, err := newPoolStore(filepath.Join(settings.DataDir, "state.json"))
	if err != nil {
		return err
	}
	catalogPath := filepath.Join(settings.DataDir, "catalog.json")
	catalog, cacheErr := loadCatalogCache(catalogPath)
	if cacheErr != nil {
		catalog.Err = "Saved OpenCode model catalog is unavailable"
	}
	runtime := &pluginRuntime{
		settings:        settings,
		pools:           store,
		rotation:        newRotationManager(store, nil),
		host:            cHostCaller{},
		catalogPath:     catalogPath,
		openCodeBaseURL: defaultOpenCodeBaseURL,
		clientFactory:   newProxyHTTPClient,
		catalog:         cloneCatalog(catalog),
	}
	currentRuntime.Store(runtime)
	return nil
}

func getCurrentRuntime() (*pluginRuntime, error) {
	runtime := currentRuntime.Load()
	if runtime == nil {
		return nil, fmt.Errorf("OpenCode egress plugin is not configured")
	}
	return runtime, nil
}

func shutdownPlugin() {
	currentRuntime.Store(nil)
}

func (r *pluginRuntime) currentCatalog() Catalog {
	if r == nil {
		return Catalog{}
	}
	r.catalogMu.RLock()
	defer r.catalogMu.RUnlock()
	return cloneCatalog(r.catalog)
}

func (r *pluginRuntime) replaceCatalog(catalog Catalog) {
	if r == nil {
		return
	}
	r.catalogMu.Lock()
	r.catalog = cloneCatalog(catalog)
	r.catalogMu.Unlock()
}

func cloneCatalog(catalog Catalog) Catalog {
	catalog.Models = append([]pluginapi.ModelInfo(nil), catalog.Models...)
	return catalog
}

func (r *pluginRuntime) refreshCatalog(ctx context.Context) error {
	if r == nil || r.pools == nil {
		return fmt.Errorf("OpenCode egress plugin is not configured")
	}
	snapshot := r.pools.Snapshot()
	entry, err := activeProxy(snapshot, snapshot.ActiveFamily)
	if err != nil {
		return err
	}
	catalog, err := refreshCatalog(ctx, defaultCatalogURL, entry, r.settings.ModelPrefix, r.pools.OpenCodeAPIKey())
	if err != nil {
		r.catalogMu.Lock()
		r.catalog.Err = "OpenCode model catalog refresh failed"
		r.catalogMu.Unlock()
		return err
	}
	if err := saveCatalogCache(r.catalogPath, catalog); err != nil {
		r.catalogMu.Lock()
		r.catalog.Err = "OpenCode model catalog cache could not be saved"
		r.catalogMu.Unlock()
		return err
	}
	r.replaceCatalog(catalog)
	return nil
}
