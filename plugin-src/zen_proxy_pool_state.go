package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type PoolSnapshot struct {
	generation   uint64                         // In-memory route version, including A → B → A changes.
	ActiveFamily EgressFamily                   `json:"active_family"`
	Pools        map[EgressFamily][]ProxyEntry  `json:"pools"`
	Active       map[EgressFamily]int           `json:"active"`
	Rotation     map[EgressFamily]RotationState `json:"rotation"`
}

type PoolStore interface {
	Snapshot() PoolSnapshot
	Add(EgressFamily, string, ProxyScheme) (PoolSnapshot, error)
	Remove(EgressFamily, string) (PoolSnapshot, error)
	SelectFamily(EgressFamily) (PoolSnapshot, error)
	Rotate(EgressFamily) (ProxyEntry, PoolSnapshot, error)
	RotateAfterQuota(EgressFamily, string, time.Time) (RotationDecision, error)
	MarkSuccessfulUse(EgressFamily, string, time.Time) error
	SetRotationState(EgressFamily, RotationState) (PoolSnapshot, error)
}

type persistedState struct {
	ActiveFamily EgressFamily                      `json:"active_family"`
	Pools        map[EgressFamily][]persistedProxy `json:"pools"`
	Active       map[EgressFamily]int              `json:"active"`
	Rotation     map[EgressFamily]RotationState    `json:"rotation"`
}

type persistedProxy struct {
	ID           string       `json:"id"`
	Host         string       `json:"host"`
	Port         uint16       `json:"port"`
	Username     string       `json:"username,omitempty"`
	Password     string       `json:"password,omitempty"`
	Scheme       ProxyScheme  `json:"scheme"`
	EgressFamily EgressFamily `json:"egress_family"`
}

type poolStore struct {
	mu       sync.RWMutex
	path     string
	snapshot PoolSnapshot
	changed  chan struct{}
}

// Called with mu held after persistence. Quota bookkeeping is not a route change.
func (s *poolStore) publishLocked(next PoolSnapshot) {
	old, _ := activeProxy(s.snapshot, s.snapshot.ActiveFamily)
	current, _ := activeProxy(next, next.ActiveFamily)
	if old.ID != current.ID || s.snapshot.ActiveFamily != next.ActiveFamily {
		next.generation++
		select {
		case s.changed <- struct{}{}:
		default:
		}
	}
	s.snapshot = next
}

func newPoolStore(path string) (*poolStore, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("state path is required")
	}
	store := &poolStore{path: path, snapshot: emptyPoolSnapshot()}
	if err := store.ensureDirectory(); err != nil {
		return nil, err
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

func migrateLegacyState(oldPath, newPath string) error {
	oldPath = strings.TrimSpace(oldPath)
	newPath = strings.TrimSpace(newPath)
	if oldPath == "" || newPath == "" {
		return fmt.Errorf("legacy and new state paths are required")
	}
	if filepath.Clean(oldPath) == filepath.Clean(newPath) {
		return nil
	}
	if info, err := os.Lstat(newPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("new plugin state must be a regular file")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect new plugin state")
	}
	info, err := os.Lstat(oldPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect legacy plugin state")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("legacy plugin state must be a regular file")
	}
	oldStore, err := newPoolStore(oldPath)
	if err != nil {
		return err
	}
	snapshot := oldStore.Snapshot()
	if err := oldStore.persist(snapshot); err != nil {
		return fmt.Errorf("sanitize legacy plugin state")
	}
	newStore := &poolStore{path: newPath, snapshot: emptyPoolSnapshot()}
	if err := newStore.persist(snapshot); err != nil {
		return fmt.Errorf("migrate legacy plugin state")
	}
	newStore.snapshot = clonePoolSnapshot(snapshot)
	return nil
}

func emptyPoolSnapshot() PoolSnapshot {
	return PoolSnapshot{
		ActiveFamily: FamilyIPv6,
		Pools: map[EgressFamily][]ProxyEntry{
			FamilyIPv4: {},
			FamilyIPv6: {},
		},
		Active: map[EgressFamily]int{
			FamilyIPv4: 0,
			FamilyIPv6: 0,
		},
		Rotation: map[EgressFamily]RotationState{
			FamilyIPv4: {LastFamily: FamilyIPv4},
			FamilyIPv6: {LastFamily: FamilyIPv6},
		},
	}
}

func (s *poolStore) ensureDirectory() error {
	dir := filepath.Dir(s.path)
	if dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create plugin state directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("secure plugin state directory")
	}
	return nil
}

func (s *poolStore) load() error {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s.persist(s.snapshot)
	}
	if err != nil {
		return fmt.Errorf("inspect plugin state")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("plugin state must be a regular file")
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return fmt.Errorf("read plugin state")
	}
	var disk persistedState
	if err := json.Unmarshal(data, &disk); err != nil {
		return fmt.Errorf("decode plugin state")
	}
	loaded, err := snapshotFromPersisted(disk)
	if err != nil {
		return err
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		return fmt.Errorf("secure plugin state file")
	}
	s.snapshot = loaded
	return nil
}

func snapshotFromPersisted(disk persistedState) (PoolSnapshot, error) {
	if disk.ActiveFamily != FamilyIPv4 && disk.ActiveFamily != FamilyIPv6 {
		return PoolSnapshot{}, fmt.Errorf("plugin state has invalid active family")
	}
	out := emptyPoolSnapshot()
	out.ActiveFamily = disk.ActiveFamily
	for family, entries := range disk.Pools {
		if family != FamilyIPv4 && family != FamilyIPv6 {
			return PoolSnapshot{}, fmt.Errorf("plugin state has invalid pool family")
		}
		seen := make(map[string]struct{}, len(entries))
		for _, stored := range entries {
			entry := ProxyEntry{
				ID:           stored.ID,
				Host:         stored.Host,
				Port:         stored.Port,
				Username:     stored.Username,
				Password:     stored.Password,
				Scheme:       stored.Scheme,
				EgressFamily: stored.EgressFamily,
			}
			if entry.ID == "" || entry.Host == "" || entry.Port == 0 || entry.EgressFamily != family || !validProxyScheme(entry.Scheme) {
				return PoolSnapshot{}, fmt.Errorf("plugin state contains an invalid proxy entry")
			}
			key := proxyEntryKey(entry)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out.Pools[family] = append(out.Pools[family], entry)
		}
	}
	for _, family := range []EgressFamily{FamilyIPv4, FamilyIPv6} {
		if index, ok := disk.Active[family]; ok {
			if len(out.Pools[family]) == 0 {
				out.Active[family] = 0
			} else {
				out.Active[family] = ((index % len(out.Pools[family])) + len(out.Pools[family])) % len(out.Pools[family])
			}
		}
		if state, ok := disk.Rotation[family]; ok {
			if state.FailedHops < 0 || state.FailedHops > maxFailedCustomHops || (state.LastFamily != "" && state.LastFamily != family) {
				return PoolSnapshot{}, fmt.Errorf("plugin state contains invalid rotation state")
			}
			state.LastFamily = family
			out.Rotation[family] = state
		}
	}
	return out, nil
}

func (s *poolStore) Snapshot() PoolSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clonePoolSnapshot(s.snapshot)
}

func (s *poolStore) Add(family EgressFamily, raw string, scheme ProxyScheme) (PoolSnapshot, error) {
	entries, err := parseProxyEntries(raw, family, scheme)
	if err != nil {
		return PoolSnapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clonePoolSnapshot(s.snapshot)
	next.ActiveFamily = family
	seen := make(map[string]struct{}, len(next.Pools[family])+len(entries))
	for _, existing := range next.Pools[family] {
		seen[proxyEntryKey(existing)] = struct{}{}
	}
	added := false
	for _, entry := range entries {
		key := proxyEntryKey(entry)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		next.Pools[family] = append(next.Pools[family], entry)
		added = true
	}
	if added {
		state := next.Rotation[family]
		state.FailedHops = 0
		state.BackoffUntil = time.Time{}
		state.LastFamily = family
		next.Rotation[family] = state
	}
	if len(next.Pools[family]) == 0 {
		return PoolSnapshot{}, fmt.Errorf("proxy pool is empty")
	}
	if err := s.persist(next); err != nil {
		return PoolSnapshot{}, err
	}
	s.publishLocked(next)
	return clonePoolSnapshot(next), nil
}

func (s *poolStore) Remove(family EgressFamily, id string) (PoolSnapshot, error) {
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return PoolSnapshot{}, fmt.Errorf("invalid egress family")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clonePoolSnapshot(s.snapshot)
	entries := next.Pools[family]
	activeID := ""
	if activeIndex := next.Active[family]; activeIndex >= 0 && activeIndex < len(entries) {
		activeID = entries[activeIndex].ID
	}
	index := -1
	for i := range entries {
		if entries[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return PoolSnapshot{}, fmt.Errorf("proxy entry not found")
	}
	next.Pools[family] = append(entries[:index], entries[index+1:]...)
	if len(next.Pools[family]) == 0 {
		next.Active[family] = 0
	} else if activeID != "" {
		found := false
		for i, entry := range next.Pools[family] {
			if entry.ID == activeID {
				next.Active[family] = i
				found = true
				break
			}
		}
		if !found {
			next.Active[family] = min(index, len(next.Pools[family])-1)
		}
	} else if next.Active[family] >= len(next.Pools[family]) {
		next.Active[family] = len(next.Pools[family]) - 1
	} else if next.Active[family] > index {
		next.Active[family]--
	}
	if err := s.persist(next); err != nil {
		return PoolSnapshot{}, err
	}
	s.publishLocked(next)
	return clonePoolSnapshot(next), nil
}

func (s *poolStore) SelectFamily(family EgressFamily) (PoolSnapshot, error) {
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return PoolSnapshot{}, fmt.Errorf("invalid egress family")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clonePoolSnapshot(s.snapshot)
	if len(next.Pools[family]) == 0 {
		return PoolSnapshot{}, fmt.Errorf("selected proxy pool is empty")
	}
	next.ActiveFamily = family
	if err := s.persist(next); err != nil {
		return PoolSnapshot{}, err
	}
	s.publishLocked(next)
	return clonePoolSnapshot(next), nil
}

func (s *poolStore) RotateAfterQuota(family EgressFamily, failedProxyID string, now time.Time) (RotationDecision, error) {
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return RotationDecision{}, fmt.Errorf("invalid egress family")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := s.snapshot.Pools[family]
	if len(entries) <= 1 {
		return RotationDecision{Reason: "no alternate proxy is available"}, nil
	}
	index := s.snapshot.Active[family]
	if index < 0 || index >= len(entries) {
		return RotationDecision{}, fmt.Errorf("selected proxy index is invalid")
	}
	if failedProxyID == "" || entries[index].ID != failedProxyID {
		return RotationDecision{Retry: true, Stale: true, Reason: "proxy already changed by another request"}, nil
	}

	state := s.snapshot.Rotation[family]
	if !state.BackoffUntil.IsZero() {
		if now.Before(state.BackoffUntil) {
			return RotationDecision{PausedUntil: state.BackoffUntil, Reason: "automatic rotation is paused"}, nil
		}
		state.BackoffUntil = time.Time{}
		state.FailedHops = 0
	}
	cooldown := normalRotationCooldown
	if !state.LastGoodHop.IsZero() {
		age := now.Sub(state.LastGoodHop)
		if age >= 0 && age <= relimitWindow {
			cooldown = huntRotationGap
		}
	}
	if !state.LastHop.IsZero() {
		age := now.Sub(state.LastHop)
		if age >= 0 && age < cooldown {
			return RotationDecision{Wait: cooldown - age, Reason: "proxy rotation cooldown"}, nil
		}
	}

	state.FailedHops++
	state.LastFamily = family
	next := clonePoolSnapshot(s.snapshot)
	if state.FailedHops >= maxFailedCustomHops {
		state.BackoffUntil = now.Add(autoRotationBackoff)
		next.Rotation[family] = state
		if err := s.persist(next); err != nil {
			return RotationDecision{}, err
		}
		s.publishLocked(next)
		return RotationDecision{PausedUntil: state.BackoffUntil, Reason: "three custom proxy hops hit the free limit"}, nil
	}
	state.LastHop = now
	next.Active[family] = (index + 1) % len(entries)
	next.Rotation[family] = state
	if err := s.persist(next); err != nil {
		return RotationDecision{}, err
	}
	s.publishLocked(next)
	return RotationDecision{Rotate: true, Retry: true, Reason: "rotate to the next proxy"}, nil
}

func (s *poolStore) MarkSuccessfulUse(family EgressFamily, proxyID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.markSuccessfulUseLocked(family, proxyID, now)
}

func (s *poolStore) markSuccessfulUseLocked(family EgressFamily, proxyID string, now time.Time) error {
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return fmt.Errorf("invalid egress family")
	}
	entries := s.snapshot.Pools[family]
	index := s.snapshot.Active[family]
	if index < 0 || index >= len(entries) || entries[index].ID != proxyID {
		return nil
	}
	next := clonePoolSnapshot(s.snapshot)
	state := next.Rotation[family]
	state.LastGoodHop = now
	state.FailedHops = 0
	state.BackoffUntil = time.Time{}
	state.LastFamily = family
	next.Rotation[family] = state
	if err := s.persist(next); err != nil {
		return err
	}
	s.publishLocked(next)
	return nil
}

func (s *poolStore) SetRotationState(family EgressFamily, state RotationState) (PoolSnapshot, error) {
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return PoolSnapshot{}, fmt.Errorf("invalid egress family")
	}
	if state.FailedHops < 0 || state.FailedHops > maxFailedCustomHops {
		return PoolSnapshot{}, fmt.Errorf("invalid rotation state")
	}
	state.LastFamily = family
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clonePoolSnapshot(s.snapshot)
	next.Rotation[family] = state
	if err := s.persist(next); err != nil {
		return PoolSnapshot{}, err
	}
	s.publishLocked(next)
	return clonePoolSnapshot(next), nil
}

func (s *poolStore) Rotate(family EgressFamily) (ProxyEntry, PoolSnapshot, error) {
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return ProxyEntry{}, PoolSnapshot{}, fmt.Errorf("invalid egress family")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clonePoolSnapshot(s.snapshot)
	entries := next.Pools[family]
	if len(entries) == 0 {
		return ProxyEntry{}, PoolSnapshot{}, fmt.Errorf("selected proxy pool is empty")
	}
	if len(entries) > 1 {
		next.Active[family] = (next.Active[family] + 1) % len(entries)
	}
	if err := s.persist(next); err != nil {
		return ProxyEntry{}, PoolSnapshot{}, err
	}
	s.publishLocked(next)
	return next.Pools[family][next.Active[family]], clonePoolSnapshot(next), nil
}

func (s *poolStore) persist(snapshot PoolSnapshot) error {
	disk := persistedState{
		ActiveFamily: snapshot.ActiveFamily,
		Pools:        make(map[EgressFamily][]persistedProxy, 2),
		Active:       make(map[EgressFamily]int, 2),
		Rotation:     make(map[EgressFamily]RotationState, 2),
	}
	for _, family := range []EgressFamily{FamilyIPv4, FamilyIPv6} {
		disk.Active[family] = snapshot.Active[family]
		disk.Rotation[family] = snapshot.Rotation[family]
		for _, entry := range snapshot.Pools[family] {
			disk.Pools[family] = append(disk.Pools[family], persistedProxy{
				ID:           entry.ID,
				Host:         entry.Host,
				Port:         entry.Port,
				Username:     entry.Username,
				Password:     entry.Password,
				Scheme:       entry.Scheme,
				EgressFamily: entry.EgressFamily,
			})
		}
	}
	data, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return fmt.Errorf("encode plugin state")
	}
	if err := s.ensureDirectory(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".cliproxy-opencode-unlimited-state-*")
	if err != nil {
		return fmt.Errorf("create temporary plugin state")
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("secure temporary plugin state")
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write plugin state")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync plugin state")
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close plugin state")
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace plugin state")
	}
	return nil
}

func clonePoolSnapshot(in PoolSnapshot) PoolSnapshot {
	out := PoolSnapshot{
		generation:   in.generation,
		ActiveFamily: in.ActiveFamily,
		Pools:        make(map[EgressFamily][]ProxyEntry, len(in.Pools)),
		Active:       make(map[EgressFamily]int, len(in.Active)),
		Rotation:     make(map[EgressFamily]RotationState, len(in.Rotation)),
	}
	for family, entries := range in.Pools {
		out.Pools[family] = append([]ProxyEntry(nil), entries...)
	}
	for family, index := range in.Active {
		out.Active[family] = index
	}
	for family, state := range in.Rotation {
		out.Rotation[family] = state
	}
	return out
}
