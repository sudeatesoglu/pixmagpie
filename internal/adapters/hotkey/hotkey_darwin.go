//go:build darwin && cgo

package hotkey

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework Carbon
#include <stdint.h>
#import <Cocoa/Cocoa.h>
#import <Carbon/Carbon.h>
#import <ApplicationServices/ApplicationServices.h>

extern void magpieHotkeyPressed(uint32_t id);

static OSStatus pressed(EventHandlerCallRef next, EventRef event, void *data) {
	EventHotKeyID k;
	if (GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID, NULL, sizeof(k), NULL, &k) == noErr) {
		magpieHotkeyPressed(k.id);
	}
	return noErr;
}

// hasGUISession says whether this process belongs to a login (window
// server) session. Without one, [NSApplication sharedApplication] may
// abort the process rather than return an error (reported, not checked
// here), so Main asks first. Over ssh or in a system daemon the
// dictionary is expected to be NULL (also not checked here).
static int hasGUISession(void) {
	CFDictionaryRef d = CGSessionCopyCurrentDictionary();
	if (d) { CFRelease(d); return 1; }
	return 0;
}

// runLoop runs the application's event loop on the main thread, as a
// background app: no Dock icon, no menu bar of its own. Accessory
// (not Prohibited) because a menu bar item needs it.
static void runLoop(void) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
		EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
		InstallApplicationEventHandler(&pressed, 1, &spec, NULL, NULL);
		[NSApp run];
	}
}

// stopLoop makes [NSApp run] return. stop: takes effect after the next
// event, so it posts one.
static void stopLoop(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp stop:nil];
		NSEvent *e = [NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint
			modifierFlags:0 timestamp:0 windowNumber:0 context:nil subtype:0 data1:0 data2:0];
		[NSApp postEvent:e atStart:YES];
	});
}

// registerKey registers a hotkey on the main thread. Exclusive: if
// another app holds the combination, it fails with eventHotKeyExistsErr.
static OSStatus registerKey(uint32_t code, uint32_t mods, uint32_t id, EventHotKeyRef *ref) {
	__block OSStatus s;
	void (^work)(void) = ^{
		EventHotKeyID hid = {.signature = 'mgpi', .id = id};
		s = RegisterEventHotKey(code, mods, hid, GetApplicationEventTarget(), kEventHotKeyExclusive, ref);
	};
	// dispatch_sync from the main thread to its own queue would wait
	// for itself for ever.
	if ([NSThread isMainThread]) { work(); } else { dispatch_sync(dispatch_get_main_queue(), work); }
	return s;
}

static int onMainThread(void) { return [NSThread isMainThread]; }

static OSStatus unregisterKey(EventHotKeyRef ref) {
	__block OSStatus s;
	void (^work)(void) = ^{ s = UnregisterEventHotKey(ref); };
	if ([NSThread isMainThread]) { work(); } else { dispatch_sync(dispatch_get_main_queue(), work); }
	return s;
}
*/
import "C"

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
)

func init() {
	// The main goroutine stays on the main thread, so Main can give it
	// to the system's event loop.
	runtime.LockOSThread()
}

var (
	looping   atomic.Bool
	noSession atomic.Bool // Main found no window server session
	mu        sync.Mutex
	nextID    uint32
	actions   = map[uint32]func(){}
)

// Main runs work in its own goroutine and keeps the calling goroutine,
// which must be the program's main goroutine, for the event loop that
// delivers hotkeys. It returns when work returns.
func Main(work func()) {
	if C.onMainThread() == 0 {
		panic("hotkey.Main must be called from the program's main goroutine")
	}
	if !guiSession() {
		// No AppKit here: run the work in place, as on a system with no
		// event loop. Register says ErrNoSession.
		noSession.Store(true)
		work()
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer C.stopLoop()
		work()
	}()
	looping.Store(true)
	C.runLoop()
	looping.Store(false)
	<-done
}

// guiSession reports whether the process has a window server session.
func guiSession() bool { return C.hasGUISession() != 0 }

// NoSession reports that Main found no window server session, so there
// is no event loop and hotkeys and the menu bar item cannot work.
func NoSession() bool { return noSession.Load() }

// Looping reports whether Main's event loop is running. Adapters that
// draw on the main thread (the menu bar item) need it.
func Looping() bool { return looping.Load() }

// Register calls fn each time the combination is pressed, until the
// returned function unregisters it. fn runs on the main thread: it
// should hand work to a goroutine and return.
func Register(c Combo, fn func()) (func() error, error) {
	if noSession.Load() {
		return nil, ErrNoSession
	}
	if !looping.Load() {
		return nil, ErrNoLoop
	}
	code, ok := macKeyCodes[c.Key]
	if !ok {
		return nil, fmt.Errorf("unknown key %q", c.Key)
	}
	mu.Lock()
	nextID++
	id := nextID
	actions[id] = fn
	mu.Unlock()

	var ref C.EventHotKeyRef
	if s := C.registerKey(C.uint32_t(code), C.uint32_t(carbonMods(c.Mods)), C.uint32_t(id), &ref); s != C.noErr {
		mu.Lock()
		delete(actions, id)
		mu.Unlock()
		if s == C.eventHotKeyExistsErr {
			return nil, ErrTaken
		}
		return nil, fmt.Errorf("macOS refused the hotkey (error %d)", int(s))
	}
	var once sync.Once
	return func() error {
		var err error
		once.Do(func() {
			mu.Lock()
			delete(actions, id)
			mu.Unlock()
			if !looping.Load() {
				// The loop has stopped, so there is nobody to run the
				// call, and the system dropped the key with it.
				err = ErrNoLoop
				return
			}
			if s := C.unregisterKey(ref); s != C.noErr {
				err = fmt.Errorf("%s: macOS could not remove the hotkey (error %d)", c, int(s))
			}
		})
		return err
	}, nil
}

//export magpieHotkeyPressed
func magpieHotkeyPressed(id C.uint32_t) {
	mu.Lock()
	fn := actions[uint32(id)]
	mu.Unlock()
	if fn != nil {
		fn()
	}
}
