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

// ErrNoLoop means Start was called outside hotkey.Main: the menu bar
// item needs the event loop, which Main keeps on the main thread.
var ErrNoLoop = errors.New("the menu bar item needs the event loop: run the work inside hotkey.Main")

// errStopped is what SetMenu says once the item has been removed.
var errStopped = errors.New("the menu bar item has been removed")

// There is one status item per process, so its state is the package's.
var (
	mu      sync.Mutex
	started bool
	onClick func(id string)
	handles = map[uint32]string{}
	last    uint32
)

// Start puts the icon in the menu bar. It must run inside hotkey.Main.
// The returned function removes the icon; call it before Main's work
// returns, because the loop that draws the icon stops with it.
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
	return &item{}, stop, nil
}

func reset() {
	mu.Lock()
	started, onClick, handles = false, nil, map[uint32]string{}
	mu.Unlock()
}

type item struct{}

func (*item) OnClick(fn func(id string)) {
	mu.Lock()
	onClick = fn
	mu.Unlock()
}

func (*item) SetMenu(m tray.Menu) error {
	mu.Lock()
	if !started {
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
	if started {
		handles = fresh
	}
	mu.Unlock()
	if rc != 0 {
		return fmt.Errorf("the menu bar item could not take the menu (code %d)", int(rc))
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
