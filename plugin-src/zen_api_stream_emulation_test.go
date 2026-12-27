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
	prelude, err := readOpenCodeStreamPrelude(reader, nil)
	if err != nil || !strings.Contains(string(prelude), `"content":"ok"`) {
		t.Fatalf("read stream prelude: %q, %v", prelude, err)
	}
}

func TestOpenCodeStreamPreludeRejectsOnlyExplicitErrors(t *testing.T) {
	for _, tc := range []struct {
		event  string
		status int
	}{
		{"data: {\"error\":\ndata: {\"message\":\"free usage limit reached\"}}\n\n", 429},
		{"data: {\"error\":{\"message\":\"invalid request\"}}\n\n", 502},
		{"data: {\"error\":null,\"choices\":[{\"delta\":{\"content\":\"FreeUsageLimitError\"}}]}\n\n", 0},
	} {
		prelude, err := readOpenCodeStreamPrelude(bufio.NewReader(strings.NewReader(tc.event)), nil)
		if tc.status == 0 {
			if err != nil || string(prelude) != tc.event {
				t.Fatal("normal content misclassified as a rejection")
			}
			continue
		}
		rejection, ok := err.(*openCodeExecutionError)
		if !ok || rejection.StatusCode() != tc.status || len(prelude) != 0 {
			t.Fatalf("expected sanitized status %d and no forwarded error, got %v", tc.status, err)
		}
	}
}
