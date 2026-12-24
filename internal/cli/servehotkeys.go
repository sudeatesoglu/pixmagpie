package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

// hotkeyPoll is how often magpie serve looks for changed hotkeys.
var hotkeyPoll = 2 * time.Second

// watchHotkeys registers the saved hotkeys and follows changes to them
// until ctx ends, then unregisters them. A pressed hotkey sends its
// action to the service like any other client, so it waits its turn
// behind whatever the Pixoo is doing.
func watchHotkeys(ctx context.Context, d deps, logf func(string)) {
	path, err := d.configPath()
	if err != nil {
		logf("hotkeys: " + err.Error())
		return
	}
	var active []func() error
	unregisterAll := func() {
		for _, u := range active {
			if err := u(); err != nil {
				logf("hotkeys: " + err.Error())
			}
		}
		active = nil
	}
	defer unregisterAll()

	apply := func(hks []config.Hotkey) {
		unregisterAll()
		for _, h := range hks {
			combo, err := hotkey.Parse(h.Keys)
			if err != nil {
				logf("hotkey: " + err.Error())
				continue
			}
			if err := registry.Check(h.Action, actions.Input(maps.Clone(h.Input))); err != nil {
				logf(fmt.Sprintf("hotkey %s: %v", combo, err))
				continue
			}
			h := h
			u, err := d.hotkeys(combo, func() { go pressHotkey(ctx, d, h, logf) })
			if errors.Is(err, hotkey.ErrUnsupported) {
				logf(fmt.Sprintf("hotkeys: %v; %d saved, none active", err, len(hks)))
				return
			}
			if err != nil {
				// The error names the combination; the log line already does.
				if inner := errors.Unwrap(err); inner != nil {
					err = inner
				}
				logf(fmt.Sprintf("hotkey %s: %v", combo, err))
				continue
			}
			active = append(active, u)
			logf(fmt.Sprintf("hotkey %s: %s", combo, describeHotkey(h)))
		}
	}

	var last []byte
	check := func() {
		c, err := config.Load(path)
		if err != nil {
			fp := []byte("error: " + err.Error())
			if string(fp) != string(last) {
				logf("hotkeys: " + err.Error())
				last = fp
			}
			return
		}
		fp, _ := json.Marshal(c.Hotkeys)
		if string(fp) == string(last) {
			return
		}
		last = fp
		apply(c.Hotkeys)
	}
	check()
	t := time.NewTicker(hotkeyPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

// pressHotkey runs a hotkey's action through the service.
func pressHotkey(ctx context.Context, d deps, h config.Hotkey, logf func(string)) {
	lw := &lineWriter{line: func(l string) { logf("hotkey " + h.Keys + ": " + l) }}
	defer lw.flush()
	res, handled, err := viaService(ctx, Streams{Out: io.Discard, Err: lw}, d, h.Action,
		actions.Input(maps.Clone(h.Input)), runOpts{timeout: actionTimeout(h.Action)})
	if err == nil && !handled {
		err = errors.New("magpie serve did not answer its own hotkey")
	}
	if err != nil {
		logf(fmt.Sprintf("hotkey %s: %v", h.Keys, err))
		return
	}
	logf("hotkey " + h.Keys + ": " + res.Text)
}
