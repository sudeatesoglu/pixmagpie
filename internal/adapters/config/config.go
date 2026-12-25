// Package config reads and writes the user's settings file. The file
// lives in the operating system's config folder, never in the repo:
// it holds the device address, which is personal.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrInvalid means the settings file exists but cannot be read as
// settings (for example it was cut short or edited by hand).
var ErrInvalid = errors.New("the settings file is not valid")

// Config is everything pixmagpie remembers between runs.
type Config struct {
	// Device is the Pixoo's address: an IP or host name, with :port
	// when it is not the default.
	Device string `json:"device,omitempty"`
	// DeviceID is the identity that Pixoo reports, so magpie can follow
	// it to a new address without mistaking another Pixoo for it.
	DeviceID string `json:"device_id,omitempty"`
	// Hotkeys are the key combinations magpie serve listens for.
	Hotkeys []Hotkey `json:"hotkeys,omitempty"`
	// Notifications turns the notice after a hotkey action on or off;
	// unset means on.
	Notifications *bool `json:"notifications,omitempty"`
	// Tray shows the menu bar icon while magpie serve runs (macOS);
	// unset means on.
	Tray *bool `json:"tray,omitempty"`
}

// NotificationsOn reports whether notices are wanted: on unless the
// person turned them off.
func (c Config) NotificationsOn() bool { return c.Notifications == nil || *c.Notifications }

// TrayOn reports whether the menu bar icon is wanted: on unless the
// person turned it off.
func (c Config) TrayOn() bool { return c.Tray == nil || *c.Tray }

// Hotkey runs an action when its keys are pressed.
type Hotkey struct {
	Keys   string            `json:"keys"` // as hotkey.Parse reads it, such as "ctrl+alt+b"
	Action string            `json:"action"`
	Input  map[string]string `json:"input,omitempty"`
}

// DefaultPath is the settings file for this user, such as
// ~/Library/Application Support/pixmagpie/config.json on macOS or
// ~/.config/pixmagpie/config.json on Linux.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("finding the settings folder: %w", err)
	}
	return filepath.Join(dir, "pixmagpie", "config.json"), nil
}

// Load reads the settings at path. A missing file is not an error: it
// means nothing has been saved yet.
func Load(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("reading settings: %w", err)
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("%w: %s is not valid JSON (%v)", ErrInvalid, path, err)
	}
	return c, nil
}

// Save writes c to path, readable only by this user.
func Save(path string, c Config) error {
	return writeJSON(path, c)
}

// Service is how programs reach a running magpie serve: where it
// listens and the token every request must carry. The token stays the
// same across restarts, so clients keep working.
type Service struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
}

// ServicePath is the file next to the settings that holds Service.
func ServicePath() (string, error) {
	p, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "service.json"), nil
}

// LoadService reads the service file; a missing file gives an empty
// Service.
func LoadService(path string) (Service, error) {
	var s Service
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("reading the service file: %w", err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Service{}, fmt.Errorf("%w: %s is not valid JSON (%v)", ErrInvalid, path, err)
	}
	return s, nil
}

// SaveService writes s to path, readable only by this user.
func SaveService(path string, s Service) error {
	return writeJSON(path, s)
}

// writeJSON writes v to path, readable only by this user. It writes a
// temporary file first, flushes it to disk and then renames it, so a
// crash or power cut leaves either the old file or the new one.
func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating the settings folder: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after the rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("saving settings: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("saving settings: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("saving settings: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	if err := renameReplace(tmp.Name(), path); err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	return nil
}
