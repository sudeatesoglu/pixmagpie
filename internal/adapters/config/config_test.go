package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingIsEmpty(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "nope", "config.json"))
	if err != nil || !reflect.DeepEqual(c, Config{}) {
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

func TestServiceFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pixmagpie", "service.json")
	if s, err := LoadService(path); err != nil || s != (Service{}) {
		t.Fatalf("missing file: %+v, %v", s, err)
	}
	want := Service{Addr: "127.0.0.1:47264", Token: "abc"}
	if err := SaveService(path, want); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadService(path); err != nil || got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("mode %v, %v", info.Mode(), err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadService(path); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestNotificationsSettingRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	c, err := Load(path)
	if err != nil || !c.NotificationsOn() {
		t.Fatalf("a missing file means on: %+v %v", c, err)
	}
	off := false
	if err := Save(path, Config{Device: "192.0.2.7", Notifications: &off}); err != nil {
		t.Fatal(err)
	}
	c, err = Load(path)
	if err != nil || c.NotificationsOn() || c.Device != "192.0.2.7" {
		t.Fatalf("off did not survive: %+v %v", c, err)
	}
	if err := Save(path, Config{}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "notifications") {
		t.Errorf("unset should not be written: %s", raw)
	}
}

func TestTraySettingDefaultsOnAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	c, err := Load(path)
	if err != nil || !c.TrayOn() {
		t.Fatalf("a missing file means the icon is on: %+v %v", c, err)
	}
	if !(Config{Notifications: new(bool)}).TrayOn() {
		t.Error("another setting turned the icon off")
	}
	off := false
	if err := Save(path, Config{Device: "pixoo.local", Tray: &off}); err != nil {
		t.Fatal(err)
	}
	c, err = Load(path)
	if err != nil || c.TrayOn() || c.Device != "pixoo.local" {
		t.Fatalf("off did not survive: %+v %v", c, err)
	}
	on := true
	if err := Save(path, Config{Tray: &on}); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(path); err != nil || !c.TrayOn() || c.Tray == nil {
		t.Fatalf("on did not survive: %+v %v", c, err)
	}
	if err := Save(path, Config{}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "tray") {
		t.Errorf("unset should not be written: %s", raw)
	}
}

// A program holding the file open (an editor, antivirus, our own
// reader) must not make a save fail; on Windows that used to be
// "Access is denied".
func TestSaveWhileAnotherHandleIsOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.json")
	if err := SaveService(path, Service{Token: "old"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	go func() {
		close(opened)
		time.Sleep(100 * time.Millisecond)
		_ = f.Close()
	}()
	<-opened // the handle is open before the save starts
	if err := SaveService(path, Service{Token: "new"}); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadService(path); err != nil || s.Token != "new" {
		t.Fatalf("LoadService = %+v, %v", s, err)
	}
}
