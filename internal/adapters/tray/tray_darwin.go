//go:build darwin && cgo

package tray

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include "tray_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

// errStopped is what SetMenu says once the item has been removed.
var errStopped = errors.New("the menu bar item has been removed")

// There is one status item per process, so its state is the package's.
var (
	menuMu  sync.Mutex // one SetMenu, SetDimmed or stop at a time, start to finish
	mu      sync.Mutex // guards the rest; never held across a cgo call
	gen     uint64     // which item is running; a new Start makes a new one
	started bool
	onClick func(id string)
	handles = map[uint32]string{}
	last    uint32
)

// Start puts the icon in the menu bar. It must run inside hotkey.Main.
// The returned function removes the icon. The caller must call it, and
// stop calling SetMenu, before Main's work returns: once the loop has
// stopped nobody can answer a call to the main queue, and a SetMenu that
// races the loop's end can wait for ever. Looping() is checked first, but
// that cannot close the window completely.
func Start() (tray.Tray, func() error, error) {
	if !hotkey.Looping() {
		return nil, nil, ErrNoLoop
	}
	mu.Lock()
	if started {
		mu.Unlock()
		return nil, nil, errors.New("the menu bar item is already running")
	}
	started = true
	gen++
	mine := gen
	mu.Unlock()

	x1, x2 := icons()
	switch C.trayStart(unsafe.Pointer(&x1[0]), C.int(len(x1)), unsafe.Pointer(&x2[0]), C.int(len(x2))) {
	case 0:
	case 2:
		reset()
		return nil, nil, errors.New("the menu bar icon is not a valid image")
	default:
		reset()
		return nil, nil, errors.New("macOS already has a menu bar item for this program")
	}

	var once sync.Once
	stop := func() error {
		var err error
		once.Do(func() {
			menuMu.Lock() // let a SetMenu in flight finish first
			defer menuMu.Unlock()
			defer reset()
			if !hotkey.Looping() {
				// Nobody is left to run the call; the system removes
				// the item when the program ends.
				err = ErrNoLoop
				return
			}
			C.trayStop()
		})
		return err
	}
	return &item{gen: mine}, stop, nil
}

func reset() {
	mu.Lock()
	started, onClick, handles = false, nil, map[uint32]string{}
	mu.Unlock()
}

// item belongs to one Start: after stop, or a new Start, it does nothing.
type item struct{ gen uint64 }

func (it *item) OnClick(fn func(id string)) {
	mu.Lock()
	if started && gen == it.gen {
		onClick = fn
	}
	mu.Unlock()
}

func (it *item) SetMenu(m tray.Menu) error {
	menuMu.Lock()
	defer menuMu.Unlock()
	if !hotkey.Looping() {
		return ErrNoLoop // dispatch_sync would wait for ever
	}
	mu.Lock()
	if !started || gen != it.gen {
		mu.Unlock()
		return errStopped
	}
	data, fresh, err := encode(m, &last)
	if err != nil {
		mu.Unlock()
		return err
	}
	// Old handles stay valid until the swap is done, so a click that
	// races the rebuild still finds its item.
	old := handles
	merged := make(map[uint32]string, len(old)+len(fresh))
	for h, id := range old {
		merged[h] = id
	}
	for h, id := range fresh {
		merged[h] = id
	}
	handles = merged
	mu.Unlock()

	var p *C.char
	if len(data) > 0 {
		p = (*C.char)(unsafe.Pointer(&data[0]))
	}
	rc := C.trayMenu(p, C.int(len(data)))

	mu.Lock()
	handles = fresh
	mu.Unlock()
	if rc != 0 {
		return fmt.Errorf("the menu bar item could not take the menu (code %d)", int(rc))
	}
	return nil
}

// SetDimmed greys the icon out or draws it normally. Like SetMenu it
// waits for the main thread, so a caller must not hold a lock that
// anything on the main thread takes.
func (it *item) SetDimmed(on bool) error {
	menuMu.Lock()
	defer menuMu.Unlock()
	if !hotkey.Looping() {
		return ErrNoLoop // dispatch_sync would wait for ever
	}
	mu.Lock()
	live := started && gen == it.gen
	mu.Unlock()
	if !live {
		return errStopped
	}
	v := 0
	if on {
		v = 1
	}
	if rc := C.traySetDimmed(C.int(v)); rc != 0 {
		return fmt.Errorf("the menu bar item could not be dimmed (code %d)", int(rc))
	}
	return nil
}

//export magpieTrayClicked
func magpieTrayClicked(h C.uint32_t) {
	mu.Lock()
	id, ok := handles[uint32(h)]
	fn := onClick
	mu.Unlock()
	if ok && fn != nil {
		go fn(id) // never on the main thread
	}
}
