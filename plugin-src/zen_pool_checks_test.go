package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func readCheckedPool(t *testing.T, r *pluginRuntime) poolView {
	t.Helper()
	resp := callManagement(t, r, http.MethodGet, managementBase+"/pool", nil)
	if resp.StatusCode != 200 || strings.Contains(string(resp.Body), "privatepass") || strings.Contains(string(resp.Body), "secret failure") {
		t.Fatal("unsafe pool response")
	}
	var pool poolView
	if err := json.Unmarshal(resp.Body, &pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestDirectKeepsPoolWithoutBackgroundChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := healthRuntime(t, 2)
		r.settings.RouteMode = RouteDirect
		var calls atomic.Int32
		probe := func(context.Context, string, ProxyEntry, EgressFamily) (probeResult, error) {
			calls.Add(1)
			return probeResult{FamilyMatch: true}, nil
		}
		r.startHealth(probe)
		r.startPoolChecks(probe)
		defer r.stopHealth()
		time.Sleep(2 * probeInterval)
		synctest.Wait()
		status := buildStatusView(r)
		if calls.Load() != 0 || status.AutoSwap || status.ActiveProxy != "" || status.Health.State != "direct" {
			t.Fatal("Direct must not use, probe or rotate the saved pool")
		}
		if !r.requestPoolCheck() {
			t.Fatal("manual checks unavailable in Direct mode")
		}
		synctest.Wait()
		if calls.Load() != 2 || testActive(t, r).Mode != RouteDirect {
			t.Fatal("manual checks must preserve the pool and direct route")
		}
	})
}

func TestPoolCheckAll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := healthRuntime(t, 3)
		if _, err := r.pools.Add(FamilyIPv4, "192.0.2.10:1080", SchemeHTTP); err != nil {
			t.Fatal(err)
		}
		if _, err := r.pools.SelectFamily(FamilyIPv6); err != nil {
			t.Fatal(err)
		}
		active := testActive(t, r)
		var calls atomic.Int32
		r.startPoolChecks(func(ctx context.Context, _ string, entry ProxyEntry, f EgressFamily) (probeResult, error) {
			calls.Add(1)
			time.Sleep(time.Second)
			if entry.Host == "192.0.2.1" {
				return probeResult{}, errors.New("secret failure")
			}
			if entry.Host == "192.0.2.2" {
				return probeResult{ExitIP: "192.0.2.20", LatencyMS: 151}, nil
			}
			if f == FamilyIPv4 {
				return probeResult{}, errProbeResponse
			}
			return probeResult{ExitIP: "2001:db8::1", LatencyMS: 75, FamilyMatch: true}, nil
		})
		defer r.stopHealth()
		synctest.Wait()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if calls.Load() != 3 {
			t.Fatalf("want three automatic reserve checks, got %d", calls.Load())
		}
		for range 2 {
			res := callManagement(t, r, http.MethodPost, managementBase+"/pool/test", map[string]bool{"all": true})
			if res.StatusCode != http.StatusAccepted {
				t.Fatalf("status %d", res.StatusCode)
			}
		}
		if !readCheckedPool(t, r).Testing {
			t.Fatal("no in-progress indicator")
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		pool := readCheckedPool(t, r)
		entries := pool.Pools[FamilyIPv6].Entries
		if pool.Testing || calls.Load() != 7 {
			t.Fatalf("expected one run across both pools, checks=%d", calls.Load())
		}
		if entries[0].Probe.State != "unreachable" || entries[0].Probe.LatencyMS != nil || entries[1].Probe.State != "mismatch" || *entries[2].Probe.LatencyMS != 75 || entries[2].Probe.CheckedAt.IsZero() || pool.Pools[FamilyIPv4].Entries[0].Probe.State != "invalid" {
			t.Fatal("missing per-proxy results")
		}
		if active.key() != testActive(t, r).key() || r.healthView().Failures != 0 {
			t.Fatal("manual failure changed active route")
		}
		if _, _, err := r.pools.Rotate(FamilyIPv6); err != nil {
			t.Fatal(err)
		}
		if readCheckedPool(t, r).Pools[FamilyIPv6].Entries[0].Probe.State != "unreachable" {
			t.Fatal("rotation erased manual result")
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if calls.Load() != 10 {
			t.Fatal("reserve checks did not repeat")
		}
	})
}

func TestPoolProbeBoundedAndCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := healthRuntime(t, 3)
		if _, err := r.pools.Add(FamilyIPv6, "192.0.2.4:8000\n192.0.2.5:8000\n192.0.2.6:8000\n192.0.2.7:8000", SchemeHTTP); err != nil {
			t.Fatal(err)
		}
		var running atomic.Int32
		r.startPoolChecks(func(ctx context.Context, _ string, _ ProxyEntry, _ EgressFamily) (probeResult, error) {
			running.Add(1)
			defer running.Add(-1)
			<-ctx.Done()
			return probeResult{}, ctx.Err()
		})
		synctest.Wait()
		if n := running.Load(); n < 1 || n > 4 {
			t.Fatalf("unexpected probe concurrency %d", n)
		}
		r.stopHealth()
		if running.Load() != 0 {
			t.Fatal("orphaned reserve checks")
		}
	})
}

func TestPoolKeepsLatestProbeByID(t *testing.T) {
	r := healthRuntime(t, 2)
	a := testActive(t, r)
	r.checkHealth(context.Background(), func(context.Context, string, ProxyEntry, EgressFamily) (probeResult, error) {
		return probeResult{FamilyMatch: true, LatencyMS: 44, ExitIP: "2001:db8::44"}, nil
	})
	r.saveProbe(a.Proxy, time.Unix(1, 0), probeResult{}, errors.New("old"))
	if _, _, err := r.pools.Rotate(FamilyIPv6); err != nil {
		t.Fatal(err)
	}
	p := readCheckedPool(t, r).Pools[FamilyIPv6].Entries[0].Probe
	if p == nil || p.State != "healthy" || *p.LatencyMS != 44 || p.ExitIP != "2001:db8::44" {
		t.Fatal("active probe result overwritten or lost")
	}
	res := callManagement(t, r, http.MethodDelete, managementBase+"/pool", map[string]any{"family": FamilyIPv6, "id": a.Proxy.ID})
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	r.saveProbe(a.Proxy, time.Now(), probeResult{}, errors.New("late"))
	if _, ok := r.checks.results[a.Proxy.ID]; ok {
		t.Fatal("late response revived deleted probe")
	}
}
