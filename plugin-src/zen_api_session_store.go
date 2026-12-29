package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const openCodeSessionStoreVersion = 1

type persistedOpenCodeSessionStore struct {
	Version  int               `json:"version"`
	Sessions map[string]string `json:"sessions"`
	Routes   map[string]string `json:"routes"`
}

type openCodeSessionStore struct {
	mu                sync.Mutex
	routeMu           *sync.RWMutex
	path              string
	sessions          map[string]string
	routes            map[string]string
	contextGeneration map[string]uint64
}

func (s *openCodeSessionStore) setRouteGate(routeMu *sync.RWMutex) {
	if s != nil {
		s.routeMu = routeMu
	}
}

func (s *openCodeSessionStore) ContextGeneration(sessionID string) uint64 {
	if s == nil || !validOpenCodeSessionID(sessionID) {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.contextGeneration[sessionIDKey(sessionID)]
}

func (s *openCodeSessionStore) AdvanceContextGeneration(sessionID string) uint64 {
	if s == nil || !validOpenCodeSessionID(sessionID) {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionIDKey(sessionID)
	if s.contextGeneration[key] < ^uint64(0) {
		s.contextGeneration[key]++
	}
	return s.contextGeneration[key]
}

func newOpenCodeSessionStore(path string) (*openCodeSessionStore, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("session identity state path is required")
	}
	store := &openCodeSessionStore{path: path, sessions: make(map[string]string), routes: make(map[string]string), contextGeneration: make(map[string]uint64)}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *openCodeSessionStore) load() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create session identity state directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("secure session identity state directory")
	}
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s.persistLocked()
	}
	if err != nil {
		return fmt.Errorf("inspect session identity state")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("session identity state must be a regular file")
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return fmt.Errorf("read session identity state")
	}
	var disk persistedOpenCodeSessionStore
	if err := json.Unmarshal(data, &disk); err != nil || disk.Version != openCodeSessionStoreVersion {
		return fmt.Errorf("decode session identity state")
	}
	if disk.Sessions == nil {
		disk.Sessions = make(map[string]string)
	}
	if disk.Routes == nil {
		disk.Routes = make(map[string]string)
	}
	for key, sessionID := range disk.Sessions {
		if !validSessionStoreKey(key) || !validOpenCodeSessionID(sessionID) {
			return fmt.Errorf("session identity state contains an invalid entry")
		}
	}
	for key, routeKey := range disk.Routes {
		if !validSessionStoreKey(key) || !validSessionRouteKey(routeKey) {
			return fmt.Errorf("session identity state contains an invalid route binding")
		}
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		return fmt.Errorf("secure session identity state file")
	}
	s.sessions = disk.Sessions
	s.routes = disk.Routes
	return nil
}

func (s *openCodeSessionStore) GetOrCreate(seed string) (string, error) {
	seed = strings.TrimSpace(seed)
	if seed == "" {
		return generateOpenCodeSessionID()
	}
	key := sessionSeedKey(seed)
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.sessions[key]; ok {
		return id, nil
	}
	id, err := generateOpenCodeSessionID()
	if err != nil {
		return "", err
	}
	s.sessions[key] = id
	if err := s.persistLocked(); err != nil {
		delete(s.sessions, key)
		return "", err
	}
	return id, nil
}

func (s *openCodeSessionStore) RouteKey(sessionID string) (string, bool) {
	if s == nil || !validOpenCodeSessionID(sessionID) {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	route, ok := s.routes[sessionIDKey(sessionID)]
	return route, ok
}

func (s *openCodeSessionStore) BindRoute(sessionID, routeKey string) error {
	if s == nil || !validOpenCodeSessionID(sessionID) || !validSessionRouteKey(routeKey) {
		return fmt.Errorf("invalid session route binding")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionIDKey(sessionID)
	previous, existed := s.routes[key]
	s.routes[key] = routeKey
	if err := s.persistLocked(); err != nil {
		if existed {
			s.routes[key] = previous
		} else {
			delete(s.routes, key)
		}
		return err
	}
	return nil
}

// UnbindRoute releases only a session still pinned to the refused exit.
// A concurrent route change must not erase the session's newer binding.
func (s *openCodeSessionStore) UnbindRoute(sessionID, expectedRoute string) error {
	if s == nil || !validOpenCodeSessionID(sessionID) || !validSessionRouteKey(expectedRoute) {
		return fmt.Errorf("invalid session route binding")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionIDKey(sessionID)
	if s.routes[key] != expectedRoute {
		return nil
	}
	delete(s.routes, key)
	if err := s.persistLocked(); err != nil {
		s.routes[key] = expectedRoute
		return err
	}
	return nil
}

func resolveSessionOpenCodeRoute(settings pluginSettings, pools *poolStore, sessionID string, stableSession bool, sessions *openCodeSessionStore) (openCodeRoute, error) {
	if sessions != nil && sessions.routeMu != nil {
		sessions.routeMu.RLock()
		defer sessions.routeMu.RUnlock()
	}
	selected, err := resolveOpenCodeRoute(settings, pools)
	if err != nil || selected.Mode == RouteDirect || sessions == nil || !stableSession || !validOpenCodeSessionID(sessionID) {
		return selected, err
	}
	if key, ok := sessions.RouteKey(sessionID); ok {
		if selected.Mode == RouteDirect && key == "direct" {
			return selected, nil
		}
		if selected.Mode == RouteProxyPool {
			snapshot := pools.Snapshot()
			for _, family := range []EgressFamily{FamilyIPv4, FamilyIPv6} {
				for _, entry := range snapshot.Pools[family] {
					candidate := openCodeRoute{Mode: RouteProxyPool, Proxy: entry, generation: snapshot.generation}
					if candidate.key() == key {
						return candidate, nil
					}
				}
			}
		}
	}
	if err := sessions.BindRoute(sessionID, selected.key()); err != nil {
		return openCodeRoute{}, err
	}
	return selected, nil
}

// Only conversations using the failed route should pick a new exit.
func (s *openCodeSessionStore) unbindFailedRoute(route string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var removed []string
	for key, bound := range s.routes {
		if bound == route {
			removed = append(removed, key)
			delete(s.routes, key)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	if err := s.persistLocked(); err != nil {
		for _, key := range removed {
			s.routes[key] = route
		}
		return err
	}
	return nil
}

func (s *openCodeSessionStore) InvalidateRouteBindings() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.routes
	s.routes = make(map[string]string)
	if err := s.persistLocked(); err != nil {
		s.routes = previous
		return err
	}
	return nil
}

func (s *openCodeSessionStore) persistLocked() error {
	data, err := json.Marshal(persistedOpenCodeSessionStore{Version: openCodeSessionStoreVersion, Sessions: s.sessions, Routes: s.routes})
	if err != nil {
		return fmt.Errorf("encode session identity state")
	}
	dir := filepath.Dir(s.path)
	file, err := os.CreateTemp(dir, ".session-identities-*.tmp")
	if err != nil {
		return fmt.Errorf("create session identity state temporary file")
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("secure session identity state temporary file")
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return fmt.Errorf("write session identity state")
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("sync session identity state")
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close session identity state")
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		return fmt.Errorf("replace session identity state")
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		return fmt.Errorf("secure session identity state file")
	}
	return nil
}

func sessionSeedKey(seed string) string {
	digest := sha256.Sum256([]byte("opencode-session-seed:" + seed))
	return hex.EncodeToString(digest[:])
}

func sessionIDKey(sessionID string) string {
	digest := sha256.Sum256([]byte("opencode-session-id:" + sessionID))
	return hex.EncodeToString(digest[:])
}

func validSessionStoreKey(key string) bool {
	if len(key) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

func validSessionRouteKey(route string) bool {
	if route == "direct" {
		return true
	}
	parts := strings.Split(route, ":")
	if len(parts) != 3 || parts[0] != "proxy" || len(parts[1]) != 24 {
		return false
	}
	if _, err := hex.DecodeString(parts[1]); err != nil {
		return false
	}
	return parts[2] == string(SchemeAuto) || parts[2] == string(SchemeHTTP) || parts[2] == string(SchemeSOCKS5)
}

var openCodeSessionIDClock = struct {
	sync.Mutex
	lastTimestamp int64
	counter       uint64
}{}

func generateOpenCodeSessionID() (string, error) {
	timestamp := time.Now().UnixMilli()
	openCodeSessionIDClock.Lock()
	if timestamp != openCodeSessionIDClock.lastTimestamp {
		openCodeSessionIDClock.lastTimestamp = timestamp
		openCodeSessionIDClock.counter = 0
	}
	openCodeSessionIDClock.counter++
	counter := openCodeSessionIDClock.counter
	openCodeSessionIDClock.Unlock()
	entropy := make([]byte, 14)
	if _, err := rand.Read(entropy); err != nil {
		return "", fmt.Errorf("generate OpenCode session ID")
	}
	return encodeOpenCodeSessionID(timestamp, counter, entropy), nil
}

func encodeOpenCodeSessionID(timestampMillis int64, counter uint64, entropy []byte) string {
	var id [30]byte
	copy(id[:4], "ses_")
	value := ^(uint64(timestampMillis)*0x1000 + counter)
	for index := 0; index < 6; index++ {
		shift := uint(40 - index*8)
		id[4+index*2] = "0123456789abcdef"[(value>>shift>>4)&0x0f]
		id[5+index*2] = "0123456789abcdef"[(value>>shift)&0x0f]
	}
	for index := 0; index < 14; index++ {
		id[16+index] = openCodeIDAlphabet[int(entropy[index])%len(openCodeIDAlphabet)]
	}
	return string(id[:])
}
