package main

import (
	"context"
	"errors"
	"io"
	"net"
	"time"
)

const (
	probeURL       = "https://api64.ipify.org?format=json"
	probeInterval  = 30 * time.Second
	probeTimeout   = 5 * time.Second
	maxProxyErrors = 10
)

var errProbeResponse = errors.New("exit check returned an unexpected response")

// Preserve the distinction across the sanitized executor error boundary.
var errTransportFailed = errors.New("OpenCode request failed")
var errStreamTransport = errors.New("OpenCode stream could not be read")

func transportFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var setup *openCodeProxySetupError
	var network *net.OpError
	return errors.Is(err, errTransportFailed) || errors.Is(err, errStreamTransport) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &setup) || errors.As(err, &network)
}

func (m *RotationManager) observeFailure(ctx context.Context, route openCodeRoute, err error) {
	if m != nil && m.observe != nil && ctx.Err() == nil && transportFailure(err) {
		m.observe(route, requestFailed, 0)
	}
}

func (m *RotationManager) completed(route openCodeRoute) {
	if m != nil && m.observe != nil {
		m.observe(route, requestOK, 0)
		return
	}
	_ = m.markSuccess(route.Proxy.EgressFamily, route.Proxy.ID)
}

type healthEvent int

const (
	requestOK healthEvent = iota
	requestFailed
	pingOK
	pingMissed
	pingInvalid
	pingMismatch
)

type switchNotice struct {
	At     time.Time `json:"at"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Reason string    `json:"reason"`
}

type healthView struct {
	State       string        `json:"state"`
	ProxyID     string        `json:"proxy_id,omitempty"`
	Failures    int           `json:"consecutive_errors"`
	Checked     *time.Time    `json:"checked_at,omitempty"`
	LastSuccess *time.Time    `json:"last_success,omitempty"`
	LatencyMS   *int64        `json:"latency_ms,omitempty"`
	Reason      string        `json:"reason,omitempty"`
	LastSwitch  *switchNotice `json:"last_switch,omitempty"`
}

// The pool lock guards the snapshot and health together. No network calls under it.
type proxyHealth struct {
	generation uint64
	view       healthView
	failed     map[string]bool
	stopped    bool
	cancel     context.CancelFunc
	done       chan struct{}
}

type probeFunc func(context.Context, string, ProxyEntry, EgressFamily) (probeResult, error)

func (r *pluginRuntime) healthView() healthView {
	r.pools.mu.RLock()
	defer r.pools.mu.RUnlock()
	return r.healthLocked()
}

func (r *pluginRuntime) healthLocked() healthView {
	if r.settings.RouteMode != RouteProxyPool {
		return healthView{State: "direct"}
	}
	snap := r.pools.snapshot
	entry, err := activeProxy(snap, snap.ActiveFamily)
	if err != nil {
		return healthView{State: "empty"}
	}
	h := &r.health
	if h.generation != snap.generation || h.view.ProxyID != entry.ID {
		return healthView{State: "checking", ProxyID: entry.ID, LastSwitch: h.view.LastSwitch}
	}
	return h.view
}

func (r *pluginRuntime) startHealth(probe probeFunc) {
	if r.settings.RouteMode != RouteProxyPool {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	changed := make(chan struct{}, 1)
	r.pools.mu.Lock()
	r.pools.changed = changed
	r.health.cancel = cancel
	r.health.done = make(chan struct{})
	r.pools.mu.Unlock()
	r.rotation.observe = r.recordHealth
	go func() {
		defer close(r.health.done)
		ticker := time.NewTicker(probeInterval)
		defer ticker.Stop()
		for {
			r.checkHealth(ctx, probe)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.pools.mu.Lock()
				r.health.failed = nil
				r.pools.mu.Unlock()
			case <-changed:
				// A long failover pass must not forget earlier failures mid-pass.
				ticker.Reset(probeInterval)
			}
		}
	}()
}

func (r *pluginRuntime) stopHealth() {
	if r.checks.cancel != nil {
		r.checks.cancel()
	}
	if r.health.cancel != nil {
		r.health.cancel()
	}
	if r.pools == nil {
		return
	}
	r.pools.mu.Lock()
	r.health.stopped = true
	r.pools.changed = nil
	r.pools.mu.Unlock()
	if r.health.done != nil {
		<-r.health.done
	}
	if r.checks.done != nil {
		<-r.checks.done
	}
}

func (r *pluginRuntime) checkHealth(parent context.Context, probe probeFunc) {
	route, err := resolveOpenCodeRoute(r.settings, r.pools)
	if err != nil || route.Mode != RouteProxyPool || parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, probeTimeout)
	defer cancel()
	started := time.Now()
	result, err := probe(ctx, probeURL, route.Proxy, route.Proxy.EgressFamily)
	if parent.Err() != nil {
		return
	}
	if err == nil {
		err = ctx.Err()
	}
	r.saveProbe(route.Proxy, started, result, err)
	event := pingOK
	switch {
	case errors.Is(err, errProbeResponse):
		event = pingInvalid
	case err != nil || ctx.Err() != nil:
		event = pingMissed
	case !result.FamilyMatch:
		event = pingMismatch
	}
	r.recordHealth(route, event, result.LatencyMS)
}

func (r *pluginRuntime) recordHealth(route openCodeRoute, event healthEvent, ms int64) {
	if route.Mode != RouteProxyPool || r.settings.RouteMode != RouteProxyPool {
		return
	}
	// Same lock order as manual route changes: route gate, pool, session bindings.
	defer r.lockRouteChange()()
	s := r.pools
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &r.health
	snap := s.snapshot
	if h.stopped || route.generation != snap.generation || route.Proxy.EgressFamily != snap.ActiveFamily {
		return
	}
	v := r.healthLocked()
	if v.ProxyID == "" || v.ProxyID != route.Proxy.ID {
		return
	}
	now := time.Now().UTC()
	h.generation = snap.generation
	if event >= pingOK {
		v.Checked = &now
		v.LatencyMS = nil
	}
	switch event {
	case requestOK:
		// Update both records under the generation guard; old completions must not reset backoff.
		_ = s.markSuccessfulUseLocked(snap.ActiveFamily, route.Proxy.ID, r.rotation.clock())
		v.Failures = 0
		v.LastSuccess = &now
		if v.Reason != "probe_response" && v.Reason != "family_mismatch" {
			v.State = "healthy"
			v.Reason = ""
		}
	case requestFailed:
		v.Failures++
		if v.State != "unreachable" {
			v.State = "degraded"
			v.Reason = "errors"
		}
	case pingOK:
		v.LastSuccess = &now
		v.LatencyMS = &ms
		v.State = "healthy"
		v.Reason = ""
		if v.Failures > 0 {
			v.State = "degraded"
			v.Reason = "errors"
		}
	case pingMissed:
		v.Reason = "ping"
	case pingMismatch:
		v.LatencyMS = &ms
		v.State = "degraded"
		v.Reason = "family_mismatch"
	case pingInvalid:
		v.State = "degraded"
		v.Reason = "probe_response"
	}
	h.view = v
	// Keep the threshold armed if there was no usable alternate at failure 11.
	if event != pingMissed && (event != requestFailed || v.Failures <= maxProxyErrors) {
		return
	}
	h.view.State = "unreachable"
	if h.failed == nil {
		h.failed = make(map[string]bool)
	}
	h.failed[route.Proxy.ID] = true
	family := snap.ActiveFamily
	entries := snap.Pools[family]
	for offset := 1; offset < len(entries); offset++ {
		index := (snap.Active[family] + offset) % len(entries)
		candidate := entries[index]
		if h.failed[candidate.ID] {
			continue
		}
		next := clonePoolSnapshot(snap)
		next.Active[family] = index
		// Unbinding first is safe on save failure: the old selection remains authoritative.
		if r.sessionIDs.unbindFailedRoute(route.key()) != nil || s.persist(next) != nil {
			h.view.Reason = "save_failed"
			return
		}
		s.publishLocked(next)
		reason := "errors"
		if event == pingMissed {
			reason = "ping"
		}
		h.view.LastSwitch = &switchNotice{At: now, From: safeProxyLabel(route.Proxy), To: safeProxyLabel(candidate), Reason: reason}
		return
	}
}
