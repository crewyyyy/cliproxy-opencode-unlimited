package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	normalRotationCooldown = 75 * time.Second
	relimitWindow          = 180 * time.Second
	huntRotationGap        = 12 * time.Second
	maxFailedCustomHops    = 3
	autoRotationBackoff    = 3 * time.Minute
)

type RotationState struct {
	LastHop      time.Time    `json:"last_hop,omitempty"`
	LastGoodHop  time.Time    `json:"last_good_hop,omitempty"`
	FailedHops   int          `json:"failed_hops,omitempty"`
	BackoffUntil time.Time    `json:"backoff_until,omitempty"`
	LastFamily   EgressFamily `json:"last_family,omitempty"`
}

type RotationDecision struct {
	Rotate      bool
	Retry       bool
	Stale       bool
	Wait        time.Duration
	PausedUntil time.Time
	Reason      string
}

type RotationManager struct {
	store PoolStore
	clock func() time.Time
}

func newRotationManager(store PoolStore, clock func() time.Time) *RotationManager {
	if clock == nil {
		clock = time.Now
	}
	return &RotationManager{store: store, clock: clock}
}

func isOpenCodeFreeLimit(status int, _ http.Header, body []byte) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	lower := strings.ToLower(string(body))
	for _, pattern := range []string{
		"quotaexceeded",
		"quota exceeded",
		"quota_exceeded",
		"freeusagelimit",
		"free usage limit",
		"free usage exceeded",
		"rate limit exceeded",
		"rate_limit_exceeded",
		"429 too many requests",
		"free-tier usage limit",
		"exceeded your current quota",
		"usage limit reached",
		"credits exhausted",
		"status=429",
		"status: 429",
		"status 429",
		"code=429",
		"resource_exhausted",
	} {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

func (m *RotationManager) rotateAfterQuota(family EgressFamily, failedProxyID string) (RotationDecision, error) {
	if m == nil || m.store == nil {
		return RotationDecision{Reason: "rotation manager unavailable"}, fmt.Errorf("rotation manager unavailable")
	}
	return m.store.RotateAfterQuota(family, failedProxyID, m.clock())
}

func (m *RotationManager) markSuccess(family EgressFamily, proxyID string) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("rotation manager unavailable")
	}
	return m.store.MarkSuccessfulUse(family, proxyID, m.clock())
}

func (m *RotationManager) markHop(family EgressFamily) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("rotation manager unavailable")
	}
	state := m.store.Snapshot().Rotation[family]
	state.LastHop = m.clock()
	state.LastFamily = family
	_, err := m.store.SetRotationState(family, state)
	return err
}

func (m *RotationManager) reset(family EgressFamily) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("rotation manager unavailable")
	}
	_, err := m.store.SetRotationState(family, RotationState{LastFamily: family})
	return err
}
