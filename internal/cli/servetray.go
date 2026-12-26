package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	traymac "github.com/sudeatesoglu/pixmagpie/internal/adapters/tray"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
)

// trayPoll is how often the menu bar menu looks at the settings and at
// the device again, when nothing else has changed it.
var trayPoll = 2 * time.Second

// devicePoll is how often magpie serve asks the Pixoo for its status
// when no action has told it anything newer; a read, never a change.
var devicePoll = 30 * time.Second

// serveNote is what magpie serve has seen of the Pixoo: whether it
// answered the last time it was asked, and which action that was. It
// never holds an address or an action's input.
type serveNote struct {
	mu        sync.Mutex
	connected bool
	last      string
	at        time.Time
	changed   chan struct{} // gets a value whenever the note changes
}

func newServeNote() *serveNote { return &serveNote{changed: make(chan struct{}, 1)} }

// record notes how action name ended. Only an answer or a clear failure
// to reach the Pixoo changes whether it counts as connected; a wrong
// input or a refusal says nothing about that.
func (n *serveNote) record(name string, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	// "status" is also what the poll asks, so it would always be the
	// last action; it counts for the connection only.
	if _, known := registry.Get(name); known && name != "status" {
		n.last = name
	}
	switch errorKind(err) {
	case service.KindUnreachable, service.KindSetup:
		n.connected = false
	default:
		if err == nil {
			n.connected = true
		}
	}
	n.at = time.Now()
	select {
	case n.changed <- struct{}{}:
	default:
	}
}

func (n *serveNote) get() (connected bool, last string, at time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.connected, n.last, n.at
}

// startTray shows the menu bar item for as long as magpie serve runs
// and returns the function that removes it. It is always safe to call
// the result, and it does nothing when the item is off in the settings,
// there is no menu bar adapter or event loop, or the item cannot start:
// magpie serve then runs exactly as it does without a tray.
//
// The caller must call the result before the work inside deps.mainLoop
// returns, on every path: once the loop has ended, nothing can answer
// the main thread, and a menu change that is still in flight would
// wait for ever.
func startTray(ctx context.Context, d deps, logf func(string), paused *atomic.Bool, note *serveNote) (stop func()) {
	stop = func() {}
	if d.tray == nil {
		return stop
	}
	path, err := d.configPath()
	if err != nil {
		return stop // watchHotkeys says why settings cannot be found
	}
	// An unreadable file counts as on, like notifications: the icon is
	// how the person finds out something is wrong.
	if c, err := config.Load(path); err == nil && !c.TrayOn() {
		logf("tray: the menu bar icon is off ('magpie tray on' shows it)")
		return stop
	}
	t, stopTray, err := d.tray()
	if err != nil {
		// With no window server session there is no loop and Start says
		// ErrNoLoop; serve has already said why. Any other ErrNoLoop is
		// a mistake in the program and stays loud.
		noSession := errors.Is(err, traymac.ErrNoLoop) && d.noSession != nil && d.noSession()
		if !errors.Is(err, tray.ErrUnsupported) && !noSession {
			logf("tray: " + err.Error())
		}
		return stop
	}

	readSettings := func() (on bool, hks []config.Hotkey) {
		c, err := config.Load(path)
		if err != nil {
			return true, nil // unreadable: the notices stay as they were by default
		}
		return c.NotificationsOn(), c.Hotkeys
	}
	var dimFailed atomic.Bool
	m := &trayMenu{
		d: d, tray: t, logf: logf,
		exists: func(p string) bool { _, err := os.Stat(p); return err == nil },
		pause: func(b bool) {
			paused.Store(b)
			// The icon shows it: the menu is closed when the person
			// looks at the bar. A failure is said once and never stops
			// the pause. Like SetMenu this waits for the main thread,
			// which never takes trayMenu.mu (held here).
			if err := t.SetDimmed(b); err != nil && dimFailed.CompareAndSwap(false, true) {
				logf("tray: icon not dimmed: " + err.Error())
			}
			if b {
				logf("tray: hotkeys paused")
			} else {
				logf("tray: hotkeys resumed")
			}
		},
		setNotifications: func(on bool) {
			if err := saveNotifications(path, on); err != nil {
				logf("tray: notifications not saved: " + err.Error())
			}
		},
	}
	told := false // what the log last said; src runs under trayMenu.mu, one at a time
	src := func() trayState {
		on, hks := readSettings()
		connected, last, _ := note.get()
		if connected != told { // the probe is quiet, so say only a change
			told = connected
			if connected {
				logf("tray: Pixoo connected")
			} else {
				logf("tray: Pixoo not found")
			}
		}
		return trayState{Connected: connected, LastAction: last, Notifications: on, Paused: paused.Load(), Hotkeys: hks}
	}
	// A click runs on its own goroutine, never on the main thread, so
	// handleClick may take trayMenu.mu and wait for the main thread in
	// SetMenu (see the rule on trayMenu.mu).
	t.OnClick(func(id string) { m.handleClick(ctx, id) })
	m.sync(src)

	rctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var probes sync.WaitGroup
	go func() {
		defer close(done)
		defer probes.Wait()
		poll := time.NewTicker(trayPoll)
		defer poll.Stop()
		probe := time.NewTicker(devicePoll)
		defer probe.Stop()
		// The probe goes through the service like any client, so it waits
		// behind a running action instead of cutting in; the service
		// notes the answer itself.
		probeDevice := func() {
			defer probes.Done()
			if _, _, at := note.get(); !at.IsZero() && time.Since(at) < devicePoll {
				return // an action just told us more
			}
			_, _, _ = viaService(rctx, Streams{Out: io.Discard, Err: io.Discard}, d, "status", nil, runOpts{timeout: actionTimeout("status"), quiet: true})
		}
		probes.Add(1)
		go probeDevice() // the first answer; the menu starts at "not found"
		for {
			select {
			case <-rctx.Done():
				return
			case <-poll.C:
			case <-note.changed:
			case <-probe.C:
				probes.Add(1)
				go probeDevice()
			}
			m.sync(src)
		}
	}()
	return func() {
		cancel()
		<-done // no menu change is in flight after this
		if err := stopTray(); err != nil {
			logf("tray: " + err.Error())
		}
	}
}

// saveNotifications writes the notifications setting and nothing else:
// it reads the settings file, changes that one field and writes it
// back. A file that cannot be read is left alone.
func saveNotifications(path string, on bool) error {
	c, err := config.Load(path)
	if err != nil {
		return err
	}
	c.Notifications = &on
	return config.Save(path, c)
}
