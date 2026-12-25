//go:build windows

package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveGivesUpWithTheOriginalError(t *testing.T) {
	renameTries, renameDelay = 3, time.Millisecond
	t.Cleanup(func() { renameTries, renameDelay = 20, 20*time.Millisecond })

	path := filepath.Join(t.TempDir(), "service.json")
	if err := SaveService(path, Service{Token: "old"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path) // held for the whole save
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	err = SaveService(path, Service{Token: "new"})
	if err == nil || !busy(err) {
		t.Fatalf("SaveService = %v, want the in-use error from the first try", err)
	}
	_ = f.Close()
	if s, err := LoadService(path); err != nil || s.Token != "old" {
		t.Fatalf("the old file should be untouched: %+v, %v", s, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".config-*")); len(left) != 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}
