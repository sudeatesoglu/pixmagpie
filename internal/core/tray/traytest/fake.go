// Package traytest has an in-memory tray.Tray for tests of code that
// builds a menu or reacts to a click, so those tests need no menu bar.
package traytest

import (
	"sync"

	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

// Fake records the menus it is given and clicks on demand. It is safe
// for use from several goroutines.
type Fake struct {
	// Err, if set, is returned by SetMenu, which then records nothing.
	Err error
	// DimErr, if set, is returned by SetDimmed, which then records nothing.
	DimErr error

	mu    sync.Mutex
	menus []tray.Menu
	dims  []bool
	fn    func(string)
}

// SetMenu records a copy of m.
func (f *Fake) SetMenu(m tray.Menu) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	f.menus = append(f.menus, clone(m))
	return nil
}

// SetDimmed records on.
func (f *Fake) SetDimmed(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.DimErr != nil {
		return f.DimErr
	}
	f.dims = append(f.dims, on)
	return nil
}

// Dims returns every value SetDimmed took, oldest first.
func (f *Fake) Dims() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.dims...)
}

// OnClick keeps fn for Click.
func (f *Fake) OnClick(fn func(id string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fn = fn
}

// Menus returns every menu set so far, oldest first.
func (f *Fake) Menus() []tray.Menu {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tray.Menu(nil), f.menus...)
}

// Last returns the latest menu, or nil if none was set.
func (f *Fake) Last() tray.Menu {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.menus) == 0 {
		return nil
	}
	return f.menus[len(f.menus)-1]
}

// Click calls the OnClick function with id, on the caller's goroutine,
// and reports whether there was one.
func (f *Fake) Click(id string) bool {
	f.mu.Lock()
	fn := f.fn
	f.mu.Unlock()
	if fn == nil {
		return false
	}
	fn(id)
	return true
}

func clone(m tray.Menu) tray.Menu {
	if m == nil {
		return nil
	}
	out := make(tray.Menu, len(m))
	for i, it := range m {
		out[i] = it
		if it.Children != nil {
			out[i].Children = clone(tray.Menu(it.Children))
		}
	}
	return out
}
