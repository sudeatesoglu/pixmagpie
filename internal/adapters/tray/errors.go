package tray

import "errors"

// ErrNoLoop means the menu bar item needs the event loop: run the
// work inside hotkey.Main.
var ErrNoLoop = errors.New("the menu bar item needs the event loop: run the work inside hotkey.Main")
