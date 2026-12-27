package main

import (
	"errors"
	"testing"
)

func TestDecodeHostCallbackErrorPreservesHTTPStatus(t *testing.T) {
	raw := []byte(`{"ok":false,"error":{"code":"upstream_error","message":"free usage limit","retryable":true,"http_status":429}}`)
	_, err := decodeHostCallbackEnvelope("host.model.execute", raw)
	var hostErr *HostCallbackError
	if !errors.As(err, &hostErr) {
		t.Fatalf("error type = %T, want HostCallbackError", err)
	}
	if hostErr.HTTPStatus != 429 || hostErr.Code != "upstream_error" || !hostErr.Retryable {
		t.Fatalf("decoded host error = %#v", hostErr)
	}
}

func TestDecodeHostCallbackEnvelopeReturnsResult(t *testing.T) {
	raw := []byte(`{"ok":true,"result":{"status_code":200}}`)
	result, err := decodeHostCallbackEnvelope("host.model.execute", raw)
	if err != nil {
		t.Fatalf("decode successful host callback: %v", err)
	}
	if string(result) != `{"status_code":200}` {
		t.Fatalf("host result = %s", result)
	}
}
