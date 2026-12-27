package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveOpenCodeRequestDuplicateNoPathIsNoOp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "duplicate.json")
	if err := saveOpenCodeRequestDuplicate("", []byte(`{"model":"fixture"}`)); err != nil {
		t.Fatalf("disabled request duplicate capture: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected duplicate file state: %v", err)
	}
}

func TestSaveOpenCodeRequestDuplicateWritesPrivateFixture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode-request.json")
	body := []byte(`{"model":"deepseek-v4.1-flash-free","stream":true,"stream_options":{"include_usage":true}}`)
	if err := saveOpenCodeRequestDuplicate(path, body); err != nil {
		t.Fatalf("save request duplicate: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read request duplicate: %v", err)
	}
	if string(got) != string(body) {
		t.Fatalf("request duplicate = %s, want %s", got, body)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat request duplicate: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("request duplicate mode = %o, want 600", info.Mode().Perm())
	}
}
