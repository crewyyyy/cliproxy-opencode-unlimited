package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestHealthSlowExhaustedPool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := healthRuntime(t, 3)
		if _, err := r.pools.Add(FamilyIPv6, "192.0.2.4:8000\n192.0.2.5:8000\n192.0.2.6:8000\n192.0.2.7:8000\n192.0.2.8:8000", SchemeHTTP); err != nil {
			t.Fatal(err)
		}
		checks := 0
		r.startHealth(func(ctx context.Context, _ string, _ ProxyEntry, _ EgressFamily) (probeResult, error) {
			checks++
			<-ctx.Done()
			return probeResult{}, ctx.Err()
		})
		defer r.stopHealth()
		time.Sleep(42 * time.Second)
		synctest.Wait()
		if checks != 8 || r.healthView().State != "unreachable" {
			t.Fatalf("slow pass should stop after 8 checks, got %d: %s", checks, r.healthView().State)
		}
	})
}

func TestHealthRecoveredAlternate(t *testing.T) {
	r := healthRuntime(t, 1)
	a := testActive(t, r)
	for i := 0; i < 11; i++ {
		r.recordHealth(a, requestFailed, 0)
	}
	if _, err := r.pools.Add(FamilyIPv6, "192.0.2.9:8000", SchemeHTTP); err != nil {
		t.Fatal(err)
	}
	r.recordHealth(a, pingOK, 10)
	r.recordHealth(a, requestFailed, 0)
	if testActive(t, r).key() == a.key() {
		t.Fatal("failover disarmed after 11th failure without alternate")
	}
}

func TestHealthStaleSuccess(t *testing.T) {
	r := healthRuntime(t, 2)
	r.rotation.observe = r.recordHealth
	a := testActive(t, r)
	for i := 0; i < 2; i++ {
		if _, _, err := r.pools.Rotate(FamilyIPv6); err != nil {
			t.Fatal(err)
		}
	}
	before := RotationState{FailedHops: 2, LastFamily: FamilyIPv6, BackoffUntil: time.Now().Add(time.Minute)}
	if _, err := r.pools.SetRotationState(FamilyIPv6, before); err != nil {
		t.Fatal(err)
	}
	r.rotation.completed(a)
	if r.pools.Snapshot().Rotation[FamilyIPv6] != before {
		t.Fatal("stale completion changed current backoff")
	}
}

func TestHealthProbeReservesFallbackTime(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		first, err := ln.Accept()
		if err != nil {
			return
		}
		defer first.Close()
		second, err := ln.Accept()
		if err != nil {
			return
		}
		defer second.Close()
		buf := make([]byte, 4096)
		if _, err = second.Read(buf); err != nil {
			return
		}
		_, _ = io.WriteString(second, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n{\"ip\":\"2001:db8::1\"}")
		second.Close()
		<-done
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	entry := ProxyEntry{Host: "127.0.0.1", Port: uint16(ln.Addr().(*net.TCPAddr).Port), Scheme: SchemeAuto, EgressFamily: FamilyIPv6}
	got, err := probeProxy(ctx, "http://ip-check.test/ip", entry, FamilyIPv6)
	if err != nil || !got.FamilyMatch {
		t.Fatalf("HTTP fallback lost after silent SOCKS probe: %v", err)
	}
}

func healthRuntime(t *testing.T, count int) *pluginRuntime {
	t.Helper()
	r := newManagementTestRuntime(t)
	r.routeMu = &sync.RWMutex{}
	if count > 0 {
		entries := []string{"192.0.2.1:8000:proxyuser:privatepass", "192.0.2.2:8000", "192.0.2.3:8000"}
		if _, err := r.pools.Add(FamilyIPv6, strings.Join(entries[:count], "\n"), SchemeAuto); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func testActive(t *testing.T, r *pluginRuntime) openCodeRoute {
	t.Helper()
	route, err := resolveOpenCodeRoute(r.settings, r.pools)
	if err != nil {
		t.Fatal(err)
	}
	return route
}

func TestHealthThreshold(t *testing.T) {
	r := healthRuntime(t, 2)
	a := testActive(t, r)
	for i := 0; i < 10; i++ {
		r.recordHealth(a, requestFailed, 0)
	}
	r.recordHealth(a, pingOK, 52)
	h := buildStatusView(r).Health
	if h.Failures != 10 || h.State != "degraded" || h.LatencyMS == nil || *h.LatencyMS != 52 || testActive(t, r).key() != a.key() {
		t.Fatalf("before threshold: %+v", h)
	}
	r.recordHealth(a, requestOK, 0)
	if r.healthView().Failures != 0 {
		t.Fatal("success did not reset failures")
	}
	for i := 0; i < 11; i++ {
		r.recordHealth(a, requestFailed, 0)
	}
	h = r.healthView()
	if h.State != "checking" || h.Failures != 0 || h.LatencyMS != nil || h.LastSwitch == nil || h.LastSwitch.Reason != "errors" || a.key() == testActive(t, r).key() {
		t.Fatalf("failover: %+v", h)
	}
	body := callManagement(t, r, http.MethodGet, managementBase+"/status", nil).Body
	var status statusView
	if json.Unmarshal(body, &status) != nil || status.Health.LastSwitch == nil || strings.Contains(string(body), "privatepass") || strings.Contains(string(body), "proxyuser") {
		t.Fatal("unsafe or missing health status")
	}
}

func TestHealthProbe(t *testing.T) {
	r := healthRuntime(t, 2)
	a := testActive(t, r)
	r.recordHealth(a, pingInvalid, 0)
	if r.healthView().State != "degraded" || testActive(t, r).key() != a.key() {
		t.Fatal("test service error is not a missed ping")
	}
	r.checkHealth(context.Background(), func(ctx context.Context, _ string, _ ProxyEntry, _ EgressFamily) (probeResult, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second {
			t.Fatal("missing total timeout")
		}
		return probeResult{}, context.DeadlineExceeded
	})
	b := testActive(t, r)
	if b.key() == a.key() || r.healthView().LastSwitch.Reason != "ping" {
		t.Fatal("first timeout should change route")
	}
	r.recordHealth(b, pingMissed, 0)
	if r.healthView().State != "unreachable" || testActive(t, r).key() != b.key() {
		t.Fatal("exhausted pool looped")
	}
	r.recordHealth(b, pingOK, 8)
	if r.healthView().State != "healthy" {
		t.Fatal("did not recover")
	}
	single := healthRuntime(t, 1)
	single.recordHealth(testActive(t, single), pingMissed, 0)
	if single.healthView().State != "unreachable" || single.healthView().LastSwitch != nil {
		t.Fatal("fake rotation")
	}
	empty := healthRuntime(t, 0)
	if empty.healthView().State != "empty" {
		t.Fatal("empty route")
	}
	empty.settings.RouteMode = RouteDirect
	if empty.healthView().State != "direct" {
		t.Fatal("direct route")
	}
}

func TestHealthStaleAndConcurrent(t *testing.T) {
	r := healthRuntime(t, 3)
	a := testActive(t, r)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r.recordHealth(a, pingMissed, 0) }()
	}
	wg.Wait()
	if r.pools.Snapshot().Active[FamilyIPv6] != 1 {
		t.Fatal("expected exactly one change")
	}
	for i := 0; i < 2; i++ {
		if _, _, err := r.pools.Rotate(FamilyIPv6); err != nil {
			t.Fatal(err)
		}
	}
	r.recordHealth(a, pingMissed, 0)
	r.recordHealth(a, requestFailed, 0)
	if testActive(t, r).key() != a.key() || r.healthView().Failures != 0 || r.healthView().State != "checking" {
		t.Fatal("stale A → B → A result applied")
	}
}

func TestHealthSwitchPreservesOtherBindingsAndCooldown(t *testing.T) {
	r := healthRuntime(t, 2)
	a := testActive(t, r)
	var err error
	r.sessionIDs, err = newOpenCodeSessionStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ seed, key string }{{"affected", a.key()}, {"other", "direct"}} {
		id, err := r.sessionIDs.GetOrCreate(item.seed)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.sessionIDs.BindRoute(id, item.key); err != nil {
			t.Fatal(err)
		}
	}
	before := RotationState{FailedHops: 2, LastFamily: FamilyIPv6, BackoffUntil: time.Now().Add(time.Minute)}
	if _, err := r.pools.SetRotationState(FamilyIPv6, before); err != nil {
		t.Fatal(err)
	}
	r.recordHealth(a, pingMissed, 0)
	affected, _ := r.sessionIDs.GetOrCreate("affected")
	other, _ := r.sessionIDs.GetOrCreate("other")
	if _, ok := r.sessionIDs.RouteKey(affected); ok {
		t.Fatal("failed route still bound")
	}
	if key, ok := r.sessionIDs.RouteKey(other); !ok || key != "direct" {
		t.Fatal("other binding lost")
	}
	if got := r.pools.Snapshot().Rotation[FamilyIPv6]; got != before {
		t.Fatal("quota state changed")
	}
	reloaded, err := newPoolStore(r.pools.path)
	if err != nil || reloaded.Snapshot().Active[FamilyIPv6] != 1 {
		t.Fatal("switch not persisted")
	}
}

func TestHealthPersistenceFailure(t *testing.T) {
	r := healthRuntime(t, 2)
	a := testActive(t, r)
	r.pools.path = t.TempDir()
	r.recordHealth(a, pingMissed, 0)
	if testActive(t, r).key() != a.key() || r.healthView().LastSwitch != nil || r.healthView().Reason != "save_failed" {
		t.Fatal("failed save published a switch")
	}
}

func TestHealthExecutor(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "plain"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			r := healthRuntime(t, 2)
			r.rotation.observe = r.recordHealth
			req := pluginapi.ExecutorRequest{Stream: stream, Format: "openai", Model: "opencode/test-model", Payload: []byte(`{"model":"opencode/test-model","messages":[{"role":"user","content":"test"}]}`)}
			catalog := Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: req.Model}}}
			run := func(result string) {
				t.Helper()
				factory := func(route openCodeRoute) (*http.Client, error) {
					return &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						status := http.StatusOK
						data := `{"id":"ok"}`
						if stream {
							data = "data: [DONE]\n\n"
						}
						switch result {
						case "broken":
							return nil, &openCodeProxySetupError{err: errors.New("tunnel")}
						case "cancel":
							return nil, context.Canceled
						case "limit":
							status = 429
							data = `{"error":"rate limited"}`
						case "refused":
							status = 403
						case "truncated":
							return &http.Response{StatusCode: 200, Body: io.NopCloser(io.MultiReader(strings.NewReader(data), errReaderForHealth{}))}, nil
						}
						return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data))}, nil
					})}, nil
				}
				var err error
				if stream {
					var s *openCodeStream
					s, err = executeStreamWithClientFactory(context.Background(), req, r.pools, r.rotation, r.settings, catalog, "http://example.test/v1", factory)
					if err == nil {
						for chunk := range s.Chunks {
							if chunk.Err != nil {
								err = chunk.Err
							}
						}
					}
				} else {
					_, err = executeWithClientFactory(context.Background(), req, r.pools, r.rotation, r.settings, catalog, "http://example.test/v1", factory)
				}
				if (err == nil) != (result == "ok") {
					t.Fatalf("%s: %v", result, err)
				}
			}
			run("broken")
			run("cancel")
			run("refused")
			run("limit")
			if h := r.healthView(); h.Failures != 1 {
				t.Fatalf("want one failed proxy request, got %+v", h)
			}
			run("truncated")
			if r.healthView().Failures != 2 {
				t.Fatal("broken transport was not counted")
			}
			run("ok")
			if r.healthView().Failures != 0 || r.healthView().State != "healthy" {
				t.Fatal("success did not restore route health")
			}
		})
	}
}

type errReaderForHealth struct{}

func (errReaderForHealth) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestHealthLifecycle(t *testing.T) {
	r := healthRuntime(t, 2)
	started := make(chan struct{})
	finished := make(chan struct{})
	r.startHealth(func(ctx context.Context, _ string, _ ProxyEntry, _ EgressFamily) (probeResult, error) {
		close(started)
		<-ctx.Done()
		close(finished)
		return probeResult{}, errors.New("stopped")
	})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("probe not started")
	}
	r.stopHealth()
	select {
	case <-finished:
	default:
		t.Fatal("orphaned probe")
	}
	r.recordHealth(testActive(t, r), pingMissed, 0)
	if r.healthView().LastSwitch != nil {
		t.Fatal("retired runtime changed route")
	}
}
