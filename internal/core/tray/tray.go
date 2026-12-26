// Package tray is the port for the menu bar icon and its menu on macOS.
// The adapter that draws it lives outside core; tests give a fake.
package tray

import "errors"

// Separator is the Title of an Item that draws a dividing line.
const Separator = "-"

// Item is one line of a menu.
type Item struct {
	ID       string // what OnClick gets; empty for a separator or a line that cannot be clicked
	Title    string // Separator is Item{Title: "-"}
	Disabled bool
	Checked  bool
	Children []Item // a submenu
}

// Menu is the lines of the menu, top to bottom. The first one is
// usually a disabled status line, so the port needs no SetStatus.
type Menu []Item

// Tray is the menu bar icon.
type Tray interface {
	// SetMenu replaces the menu. It is safe from any goroutine; the
	// adapter rebuilds the menu on its own thread.
	SetMenu(Menu) error
	// SetDimmed greys the icon out while on is true, to show that the
	// service is holding back (for example, hotkeys are paused), and
	// draws it normally again when on is false. It is safe from any
	// goroutine, like SetMenu.
	SetDimmed(on bool) error
	// OnClick sets the function that gets the ID of a clicked line.
	// fn runs on a goroutine, never on the main thread, so it may
	// take as long as an action needs.
	OnClick(fn func(id string))
}

// ErrUnsupported means this system has no menu bar adapter.
var ErrUnsupported = errors.New("the menu bar is not supported on this system")
