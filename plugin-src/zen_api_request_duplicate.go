package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func captureOpenCodeRequestDuplicate(body []byte) error {
	return saveOpenCodeRequestDuplicate(os.Getenv("OPENCODE_REQUEST_DUPLICATE_PATH"), body)
}

func saveOpenCodeRequestDuplicate(path string, body []byte) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create request duplicate directory")
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".opencode-request-*.tmp")
	if err != nil {
		return fmt.Errorf("create request duplicate temporary file")
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("secure request duplicate temporary file")
	}
	if _, err := temporary.Write(body); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write request duplicate")
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("sync request duplicate")
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close request duplicate")
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace request duplicate")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("secure request duplicate")
	}
	return nil
}
