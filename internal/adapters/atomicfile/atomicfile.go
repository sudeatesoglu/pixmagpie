// Package atomicfile writes a file so that a crash or power cut leaves
// either the old file or the new one, never half of it. Settings and the
// service file use it, and the nest will.
package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteFile writes data to path, readable only by this user: the folder
// is created with mode 0700 and the file has mode 0600. It writes a
// temporary file in the same folder first, flushes it to disk and then
// renames it over path. Windows keeps a file in use by another program
// from being replaced; the rename is tried again for a short while (see
// renameReplace). No temporary file is left behind, even on an error.
func WriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating the folder: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".atomic-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after the rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return renameReplace(tmp.Name(), path)
}
