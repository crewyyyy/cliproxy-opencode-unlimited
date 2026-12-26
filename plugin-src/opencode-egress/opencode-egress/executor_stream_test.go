package main

import (
	"bufio"
	"io"
	"strings"
	"testing"
)

func TestReadOpenCodeSSEEventReturnsEOFAtEnd(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader("data: [DONE]\n\n"))
	if _, err := readOpenCodeSSEEvent(reader); err != nil {
		t.Fatalf("read final event: %v", err)
	}
	if event, err := readOpenCodeSSEEvent(reader); err != io.EOF || len(event) != 0 {
		t.Fatalf("read after final event = %q, %v; want empty EOF", event, err)
	}
}

type zeroThenReader struct {
	inner io.Reader
	zero  bool
}

func (r *zeroThenReader) Read(buffer []byte) (int, error) {
	if !r.zero {
		r.zero = true
		return 0, nil
	}
	return r.inner.Read(buffer)
}

func TestOpenCodeStreamPreludeContinuesAfterEmptyRead(t *testing.T) {
	reader := bufio.NewReader(&zeroThenReader{inner: strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")})
	prelude, quota, err := readOpenCodeStreamPrelude(reader)
	if err != nil {
		t.Fatalf("read stream prelude: %v", err)
	}
	if quota || !hasSSEData(prelude) {
		t.Fatalf("prelude classification = quota %v, payload %q", quota, prelude)
	}
}

func TestOpenCodeStreamPreludeRecognizesSplitQuotaEventBeforePayload(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader("data: {\"error\":{\"message\":\"free usage limit reached\"}}\n\n"))
	prelude, quota, err := readOpenCodeStreamPrelude(reader)
	if err != nil {
		t.Fatalf("read stream prelude: %v", err)
	}
	if !quota || !hasSSEData(prelude) {
		t.Fatalf("quota prelude was not detected: %q", prelude)
	}
}

func TestOpenCodeStreamPreludeDoesNotTreatOrdinaryErrorAsQuota(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader("data: {\"error\":{\"message\":\"invalid request\"}}\n\n"))
	prelude, quota, err := readOpenCodeStreamPrelude(reader)
	if err != nil {
		t.Fatalf("read stream prelude: %v", err)
	}
	if quota || !hasSSEData(prelude) {
		t.Fatalf("ordinary error was misclassified: quota=%v payload=%q", quota, prelude)
	}
}
