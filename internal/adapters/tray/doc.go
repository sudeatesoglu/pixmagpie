// Package tray is the macOS menu bar adapter for core/tray: an
// NSStatusItem with an NSMenu, drawn on the event loop that
// hotkey.Main keeps on the main thread. Everywhere else Start says
// tray.ErrUnsupported.
package tray
