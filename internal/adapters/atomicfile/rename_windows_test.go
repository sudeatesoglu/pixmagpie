//go:build windows

package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteFileGivesUpWithTheOriginalError(t *testing.T) {
	renameTries, renameDelay = 3, time.Millisecond
	t.Cleanup(func() { renameTries, renameDelay = 20, 20*time.Millisecond })

	path := filepath.Join(t.TempDir(), "service.json")
	if err := WriteFile(path, []byte("old")); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path) // held for the whole save
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	err = WriteFile(path, []byte("new"))
	if err == nil || !busy(err) {
		t.Fatalf("WriteFile = %v, want the in-use error from the first try", err)
	}
	_ = f.Close()
	if got, err := os.ReadFile(path); err != nil || string(got) != "old" {
		t.Fatalf("the old file should be untouched: %q, %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".atomic-*")); len(left) != 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}
