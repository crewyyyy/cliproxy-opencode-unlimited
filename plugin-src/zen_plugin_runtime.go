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
	sessionIDs      *openCodeSessionStore
	rotation        *RotationManager
	host            HostCaller
	catalogPath     string
	openCodeBaseURL string
	clientFactory   openCodeClientFactory
	transportPool   *openCodeTransportPool
	routeMu         *sync.RWMutex
	poolError       string
	health          proxyHealth
	checks          poolChecks

	catalogMu sync.RWMutex
	catalog   Catalog
}

var currentRuntime atomic.Pointer[pluginRuntime]
var configureMu sync.Mutex

func configurePlugin(raw []byte) error {
	configureMu.Lock()
	defer configureMu.Unlock()
	settings, err := parsePluginSettings(raw)
	if err != nil {
		return err
	}
	previous := currentRuntime.Load()
	sameDataDir := previous != nil && filepath.Clean(previous.settings.DataDir) == filepath.Clean(settings.DataDir)
	statePath := filepath.Join(settings.DataDir, "state.json")
	legacyStatePath := filepath.Join(filepath.Dir(settings.DataDir), "opencode-egress", "state.json")
	poolError := ""
	if err := migrateLegacyState(legacyStatePath, statePath); err != nil {
		if settings.RouteMode != RouteDirect {
			return err
		}
		poolError = "Legacy proxy pool state is unavailable"
	}
	var store *poolStore
	if sameDataDir && previous.poolError == "" {
		store = previous.pools
	} else {
		store, err = newPoolStore(statePath)
		if err != nil {
			if settings.RouteMode != RouteDirect {
				return err
			}
			store = &poolStore{path: statePath, snapshot: emptyPoolSnapshot()}
			if ensureErr := store.ensureDirectory(); ensureErr != nil {
				return ensureErr
			}
			poolError = "Saved proxy pool state is unavailable"
		}
	}
	var routeMu *sync.RWMutex
	var sessionIDs *openCodeSessionStore
	var transportPool *openCodeTransportPool
	if previous != nil && filepath.Clean(previous.settings.DataDir) == filepath.Clean(settings.DataDir) {
		routeMu = previous.routeMu
		sessionIDs = previous.sessionIDs
		transportPool = previous.transportPool
	}
	if routeMu == nil {
		routeMu = &sync.RWMutex{}
	}
	if sessionIDs == nil {
		sessionIDs, err = newOpenCodeSessionStore(filepath.Join(settings.DataDir, "session-identities.json"))
		if err != nil {
			return err
		}
		sessionIDs.setRouteGate(routeMu)
	}
	if sameDataDir && previous.settings.RouteMode != settings.RouteMode {
		routeMu.Lock()
		if err := sessionIDs.InvalidateRouteBindings(); err != nil {
			routeMu.Unlock()
			return err
		}
		if previous.transportPool != nil {
			previous.transportPool.CloseIdleConnections()
		}
		routeMu.Unlock()
	}
	catalogPath := filepath.Join(settings.DataDir, "catalog.json")
	catalog, cacheErr := loadCatalogCache(catalogPath)
	if cacheErr != nil {
		catalog.Err = "Saved OpenCode model catalog is unavailable"
	}
	catalog = ensureFreeCatalogSeed(catalog, settings.ModelPrefix)
	if transportPool == nil {
		transportPool = newOpenCodeTransportPool(newOpenCodeHTTPClient)
	}
	runtime := &pluginRuntime{
		settings:        settings,
		poolError:       poolError,
		pools:           store,
		sessionIDs:      sessionIDs,
		routeMu:         routeMu,
		rotation:        newRotationManager(store, nil),
		host:            cHostCaller{},
		catalogPath:     catalogPath,
		openCodeBaseURL: defaultOpenCodeBaseURL,
		clientFactory:   transportPool.ClientFor,
		transportPool:   transportPool,
		catalog:         cloneCatalog(catalog),
	}
	if previous != nil && previous.transportPool != nil && previous.transportPool != transportPool {
		previous.transportPool.CloseIdleConnections()
	}
	if previous != nil {
		previous.stopHealth()
	}
	runtime.startHealth(probeProxy)
	runtime.startPoolChecks(probeProxy)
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
	configureMu.Lock()
	defer configureMu.Unlock()
	runtime := currentRuntime.Swap(nil)
	if runtime != nil {
		runtime.stopHealth()
	}
	if runtime != nil && runtime.transportPool != nil {
		runtime.transportPool.CloseIdleConnections()
	}
}

func (r *pluginRuntime) lockRouteChange() func() {
	if r == nil || r.routeMu == nil {
		return func() {}
	}
	r.routeMu.Lock()
	return r.routeMu.Unlock
}

func (r *pluginRuntime) invalidateEgressRoutes() error {
	if r == nil {
		return nil
	}
	if r.sessionIDs != nil {
		if err := r.sessionIDs.InvalidateRouteBindings(); err != nil {
			return err
		}
	}
	if r.transportPool != nil {
		r.transportPool.CloseIdleConnections()
	}
	return nil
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
	route, err := resolveOpenCodeRoute(r.settings, r.pools)
	if err != nil {
		return err
	}
	catalog, err := refreshCatalogWithRoute(ctx, defaultCatalogURL, route, r.settings.ModelPrefix, r.clientFactory)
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
