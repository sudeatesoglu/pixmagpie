package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/notify"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

// The IDs of the menu lines that are not a saved hotkey.
const (
	idBrightness    = "brightness:" // followed by the level
	idChannelClock  = "channel:clock"
	idHotkey        = "hotkey:" // followed by the combination
	idNotifications = "toggle:notifications"
	idPause         = "toggle:pause"
)

// brightnessLevels are the levels the menu offers.
var brightnessLevels = []int{25, 50, 100}

// trayState is what the menu shows.
type trayState struct {
	Connected     bool            // the Pixoo answered; never its address
	LastAction    string          // the name of the last action that ran, if any; never its input
	Notifications bool            // notices after actions are on
	Paused        bool            // hotkeys are paused
	Hotkeys       []config.Hotkey // the saved hotkeys
}

// buildMenu is the menu for st, top to bottom: the status line,
// brightness, the clock, the saved hotkeys, then the two switches.
// exists says whether a picture file is still there (a hotkey whose
// file is gone gets a line that cannot be clicked). There is no Quit.
func buildMenu(st trayState, exists func(path string) bool) tray.Menu {
	status := "Pixoo: not found"
	if st.Connected {
		status = "Pixoo: connected"
	}
	if st.LastAction != "" {
		status += ", last: " + st.LastAction
	}
	m := tray.Menu{
		{Title: status, Disabled: true},
		{Title: tray.Separator},
	}
	for _, n := range brightnessLevels {
		m = append(m, tray.Item{ID: fmt.Sprintf("%s%d", idBrightness, n), Title: fmt.Sprintf("Brightness %d", n)})
	}
	m = append(m, tray.Item{ID: idChannelClock, Title: "Clock"})

	hot := tray.Item{Title: "Hotkeys"}
	seen := map[string]bool{}
	for _, h := range st.Hotkeys {
		combo, err := hotkey.Parse(h.Keys)
		if err != nil {
			continue // the log already says why it does not work
		}
		if seen[combo.String()] {
			continue // magpie serve skips the later one too
		}
		seen[combo.String()] = true
		item := tray.Item{ID: idHotkey + combo.String(), Title: combo.String() + "  " + hotkeyMenuText(h)}
		if f := h.Input["file"]; f != "" && !exists(f) {
			item.ID = ""
			item.Disabled = true
			item.Title += " (file missing)"
		}
		hot.Children = append(hot.Children, item)
	}
	if len(hot.Children) == 0 {
		hot.Children = []tray.Item{{Title: "No hotkeys saved", Disabled: true}}
	}
	m = append(m, hot,
		tray.Item{Title: tray.Separator},
		tray.Item{ID: idNotifications, Title: "Notifications", Checked: st.Notifications},
		tray.Item{ID: idPause, Title: "Pause hotkeys", Checked: st.Paused},
	)
	return m
}

// hotkeyMenuText is a hotkey's action and settings as a menu line
// shows them: a picture by its file name only. No other action takes
// a path or an address; one that does must be reduced here too.
func hotkeyMenuText(h config.Hotkey) string {
	parts := []string{h.Action}
	for _, k := range slices.Sorted(maps.Keys(h.Input)) {
		v := h.Input[k]
		if k == "file" {
			v = notify.BaseName(v)
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, " ")
}

// trayMenu keeps the menu bar menu up to date and runs its clicks.
type trayMenu struct {
	d      deps
	tray   tray.Tray
	logf   func(string)
	exists func(path string) bool
	// pause and setNotifications apply a switch; the owner of the
	// hotkeys and the settings does the work.
	pause            func(bool)
	setNotifications func(bool)

	// mu is held from reading the state to drawing it, so two quick
	// clicks, or a click and a refresh, cannot undo each other.
	// The injected functions and SetMenu run with mu held, and may wait
	// for the main thread; so nothing that runs on the main thread may
	// ever take mu, or the two would wait for each other.
	mu    sync.Mutex
	st    trayState
	drawn bool // a menu has been drawn; the first sync always draws
}

// sync makes the menu say what src says now, and draws it only if
// something changed. src runs with mu held, so a click's change and a
// refresh's reading of the same switch cannot cross.
func (m *trayMenu) sync(src func() trayState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := src()
	if m.drawn && reflect.DeepEqual(st, m.st) {
		return
	}
	m.st = st
	m.drawn = true
	if err := m.tray.SetMenu(buildMenu(st, m.exists)); err != nil && m.logf != nil {
		m.logf("tray: " + err.Error())
	}
}

// show sets st as the state and puts its menu in the tray.
func (m *trayMenu) show(st trayState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st = st
	return m.tray.SetMenu(buildMenu(st, m.exists))
}

// toggle flips one switch, tells its owner and redraws the menu.
func (m *trayMenu) toggle(field func(*trayState) *bool, apply func(bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := field(&m.st)
	*f = !*f
	apply(*f)
	if err := m.tray.SetMenu(buildMenu(m.st, m.exists)); err != nil && m.logf != nil {
		m.logf("tray: " + err.Error())
	}
}

// handleClick runs what the menu line id stands for. An ID it does not
// know does nothing. It may take as long as an action takes, so the
// tray calls it on its own goroutine.
func (m *trayMenu) handleClick(ctx context.Context, id string) {
	m.mu.Lock()
	st := m.st
	m.mu.Unlock()

	switch {
	case id == idNotifications:
		m.toggle(func(s *trayState) *bool { return &s.Notifications }, m.setNotifications)
	case id == idPause:
		m.toggle(func(s *trayState) *bool { return &s.Paused }, m.pause)
	case id == idChannelClock:
		m.run(ctx, "tray", "channel", actions.Input{"name": "clock"}, nil)
	case strings.HasPrefix(id, idBrightness):
		level := strings.TrimPrefix(id, idBrightness)
		for _, n := range brightnessLevels {
			if level == fmt.Sprint(n) {
				m.run(ctx, "tray", "brightness", actions.Input{"level": level}, nil)
				return
			}
		}
	case strings.HasPrefix(id, idHotkey):
		for _, h := range st.Hotkeys {
			if c, err := hotkey.Parse(h.Keys); err == nil && idHotkey+c.String() == id {
				m.run(ctx, "tray hotkey "+c.String(), h.Action, actions.Input(maps.Clone(h.Input)), &h)
				return
			}
		}
	}
}

// run sends one action through the service and tells the person how it
// ended, like a hotkey does. h is the saved hotkey it came from, if any.
func (m *trayMenu) run(ctx context.Context, source, name string, in actions.Input, h *config.Hotkey) {
	var res actions.Result
	err := registry.Check(name, in)
	if err != nil {
		err = inputError(err)
	} else {
		var handled bool
		res, handled, err = viaService(ctx, Streams{Out: io.Discard, Err: io.Discard}, m.d, name, in, runOpts{timeout: actionTimeout(name)})
		if err == nil && !handled {
			err = errors.New("magpie serve did not answer its own menu")
		}
	}
	if err != nil {
		if m.logf != nil {
			m.logf(fmt.Sprintf("%s: %v", source, err))
		}
	} else {
		if m.logf != nil {
			m.logf(source + ": " + res.Text)
		}
		if h != nil {
			res.Text = shownText(*h, res)
		}
	}
	notifyResult(ctx, m.d, source, res, err, m.logf)
}
