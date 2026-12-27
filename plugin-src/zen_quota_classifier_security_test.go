package main

import (
	"net/http"
	"testing"
)

func TestAuthErrorsNeverBecomeQuotaSignalsFromBodyMarkers(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		detail, _ := gatewayDetail([]byte(`{"error":"quota_exceeded"}`))
		if isOpenCodeFreeLimit(status, detail) {
			t.Fatalf("HTTP %d with quota marker was classified as free-limit", status)
		}
	}
}
