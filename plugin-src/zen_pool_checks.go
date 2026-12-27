package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

// A measurement belongs to a node, not to its current role in the pool.
// Published results are immutable; the pool lock protects the map and testing flag.
type entryProbe struct {
	State     string    `json:"state"`
	LatencyMS *int64    `json:"latency_ms,omitempty"`
	ExitIP    string    `json:"exit_ip,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
	started   time.Time
}

type poolChecks struct {
	results map[string]*entryProbe
	testing bool
	manual  chan struct{}
	cancel  context.CancelFunc
	done    chan struct{}
}

func (r *pluginRuntime) saveProbe(entry ProxyEntry, started time.Time, result probeResult, err error) {
	p := &entryProbe{started: started, CheckedAt: time.Now().UTC(), State: "healthy"}
	switch {
	case errors.Is(err, errProbeResponse):
		p.State = "invalid"
	case err != nil:
		p.State = "unreachable"
	default:
		if !result.FamilyMatch {
			p.State = "mismatch"
		}
		p.LatencyMS = &result.LatencyMS
		p.ExitIP = result.ExitIP
	}
	r.pools.mu.Lock()
	defer r.pools.mu.Unlock()
	if _, err := proxyByID(r.pools.snapshot, entry.EgressFamily, entry.ID); err != nil {
		return
	}
	if previous := r.checks.results[entry.ID]; previous != nil && previous.started.After(started) {
		return
	}
	if r.checks.results == nil {
		r.checks.results = make(map[string]*entryProbe)
	}
	r.checks.results[entry.ID] = p
}

// Run manual batches separately from the active health monitor. A slow reserve
// cannot delay failover, and its result never triggers a change of route.
func (r *pluginRuntime) startPoolChecks(probe probeFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &r.checks
	c.cancel = cancel
	c.manual = make(chan struct{}, 1)
	c.done = make(chan struct{})
	go func() {
		defer close(c.done)
		var scheduled <-chan time.Time
		if r.settings.RouteMode == RouteProxyPool {
			ticker := time.NewTicker(probeInterval)
			defer ticker.Stop()
			scheduled = ticker.C
			r.checkPool(ctx, probe, false)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-scheduled:
				r.checkPool(ctx, probe, false)
			case <-c.manual:
				r.checkPool(ctx, probe, true)
				r.pools.mu.Lock()
				c.testing = false
				r.pools.mu.Unlock()
			}
		}
	}()
}

func (r *pluginRuntime) requestPoolCheck() bool {
	r.pools.mu.Lock()
	defer r.pools.mu.Unlock()
	c := &r.checks
	if c.manual == nil || r.health.stopped {
		return false
	}
	if !c.testing {
		c.testing = true
		c.manual <- struct{}{}
	}
	return true
}

func (r *pluginRuntime) checkPool(ctx context.Context, probe probeFunc, all bool) {
	snapshot := r.pools.Snapshot()
	active, _ := activeProxy(snapshot, snapshot.ActiveFamily)
	jobs := make(chan ProxyEntry)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for entry := range jobs {
				if ctx.Err() != nil {
					return
				}
				started := time.Now()
				check, cancel := context.WithTimeout(ctx, probeTimeout)
				result, err := probe(check, probeURL, entry, entry.EgressFamily)
				cancel()
				if ctx.Err() == nil {
					r.saveProbe(entry, started, result, err)
				}
			}
		})
	}
	defer wg.Wait()
	defer close(jobs)
	for _, family := range []EgressFamily{FamilyIPv4, FamilyIPv6} {
		for _, entry := range snapshot.Pools[family] {
			if !all && entry.ID == active.ID {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case jobs <- entry:
			}
		}
	}
}
