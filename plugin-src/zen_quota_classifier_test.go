package main

import (
	"net/http"
	"testing"
)

func TestIsOpenCodeFreeLimitMatchesOnlyExplicitQuotaSignals(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{name: "429 without body", status: http.StatusTooManyRequests, want: false},
		{name: "free usage limit code", status: http.StatusBadRequest, body: `{"error":{"code":"FreeUsageLimitError"}}`, want: true},
		{name: "quota exceeded code", status: http.StatusBadRequest, body: `{"error":{"code":"quota_exceeded"}}`, want: true},
		{name: "explicit 429 message", status: http.StatusBadRequest, body: "429 too many requests", want: false},
		{name: "generic too many requests message", status: http.StatusBadRequest, body: "too many requests", want: false},
		{name: "generic rate-limit word", status: http.StatusServiceUnavailable, body: "ratelimit", want: false},
		{name: "invalid API key", status: http.StatusUnauthorized, body: `{"error":"invalid_api_key"}`, want: false},
		{name: "ordinary service error", status: http.StatusServiceUnavailable, body: "upstream unavailable", want: false},
		{name: "network failure", status: 0, body: "connection reset", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			detail, _ := gatewayDetail([]byte(tc.body))
			if got := isOpenCodeFreeLimit(tc.status, detail); got != tc.want {
				t.Fatalf("isOpenCodeFreeLimit(%d, %q) = %v, want %v", tc.status, tc.body, got, tc.want)
			}
		})
	}
}
