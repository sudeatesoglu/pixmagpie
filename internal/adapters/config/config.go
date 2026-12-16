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

// Config is everything pixmagpie remembers between runs.
type Config struct {
	// Device is the Pixoo's address: an IP or host name, with :port
	// when it is not the default.
	Device string `json:"device,omitempty"`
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
		return c, fmt.Errorf("settings file %s is not valid JSON: %w", path, err)
	}
	return c, nil
}

// Save writes c to path, readable only by this user. It writes a
// temporary file first and then renames it, so a crash halfway never
// leaves a broken settings file.
func Save(path string, c Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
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
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	return nil
}
