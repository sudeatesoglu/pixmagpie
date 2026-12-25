//go:build !darwin || !cgo

package tray

import "github.com/sudeatesoglu/pixmagpie/internal/core/tray"

// Start is not supported on this system or build.
func Start() (tray.Tray, func() error, error) { return nil, nil, tray.ErrUnsupported }
