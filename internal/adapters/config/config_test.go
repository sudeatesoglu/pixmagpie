package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadMissingIsEmpty(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "nope", "config.json"))
	if err != nil || c != (Config{}) {
		t.Fatalf("Load = %+v, %v", c, err)
	}
}

func TestSaveThenLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pixmagpie", "config.json")
	if err := Save(path, Config{Device: "pixoo.local"}); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, Config{Device: "192.0.2.7"}); err != nil { // overwrite
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || c.Device != "192.0.2.7" {
		t.Fatalf("Load = %+v, %v", c, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, %v; want 0600", info.Mode().Perm(), err)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestLoadBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{device"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("error = %v", err)
	}
}

func TestDefaultPath(t *testing.T) {
	p, err := DefaultPath()
	if err != nil {
		t.Skipf("no config folder here: %v", err)
	}
	if !strings.HasSuffix(p, filepath.Join("pixmagpie", "config.json")) {
		t.Fatalf("DefaultPath = %s", p)
	}
}
