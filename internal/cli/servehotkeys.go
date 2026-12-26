package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

// maxHotkeys is how many saved hotkeys magpie serve uses.
const maxHotkeys = 64

// hotkeyPoll is how often magpie serve looks for changed hotkeys.
var hotkeyPoll = 2 * time.Second

// hotkeyRetry is how often magpie serve tries again for a combination
// another app held when it was registered.
var hotkeyRetry = 30 * time.Second

// watchHotkeys registers the saved hotkeys and follows changes to them
// until ctx ends, then unregisters them. A pressed hotkey sends its
// action to the service like any other client, so it waits its turn
// behind whatever the Pixoo is doing. While paused (which may be nil,
// meaning never) is set the keys stay registered but a press does
// nothing: the loop is not torn down, so resuming is instant and no
// other app can take the combination in between.
func watchHotkeys(ctx context.Context, d deps, logf func(string), paused *atomic.Bool) {
	path, err := d.configPath()
	if err != nil {
		logf("hotkeys: " + err.Error())
		return
	}
	var active []func() error
	told := map[string]bool{} // taken combinations the person has been told about
	// taken holds what another app kept from us, by combination, for the
	// retry; apply starts it afresh at every change of the settings.
	type heldBack struct {
		h     config.Hotkey
		combo hotkey.Combo
	}
	taken := map[string]heldBack{}
	unregisterAll := func() {
		for _, u := range active {
			if err := u(); err != nil {
				logf("hotkeys: " + err.Error())
			}
		}
		active = nil
	}
	defer unregisterAll()

	// registerOne registers one hotkey. A press sends its action to the
	// service, unless the keys are paused.
	registerOne := func(h config.Hotkey, combo hotkey.Combo) (func() error, error) {
		var running atomic.Bool
		return d.hotkeys(combo, func() {
			if paused != nil && paused.Load() {
				logf(fmt.Sprintf("hotkey %s: paused, press ignored", combo))
				return
			}
			// A held or mashed key must not queue the action again
			// and again: a press while it still runs is dropped.
			if !running.CompareAndSwap(false, true) {
				logf(fmt.Sprintf("hotkey %s: busy, press ignored", combo))
				return
			}
			go func() {
				defer running.Store(false)
				pressHotkey(ctx, d, h, combo, logf)
			}()
		})
	}

	apply := func(hks []config.Hotkey) {
		unregisterAll()
		clear(taken)
		// A combination that left the settings is forgotten, so adding
		// it back is told again. "Left" means removed from the settings,
		// not cut off by maxHotkeys; and a notice that is not shown
		// because notifications are off still counts as told.
		inSettings := map[string]bool{}
		for _, h := range hks {
			if c, err := hotkey.Parse(h.Keys); err == nil {
				inSettings[c.String()] = true
			}
		}
		for k := range told {
			if !inSettings[k] {
				delete(told, k)
			}
		}
		if len(hks) > maxHotkeys {
			logf(fmt.Sprintf("hotkeys: %d saved; only the first %d are used, the rest are ignored", len(hks), maxHotkeys))
			hks = hks[:maxHotkeys]
		}
		seen := map[string]string{} // combination -> the entry that has it
		for _, h := range hks {
			combo, err := hotkey.Parse(h.Keys)
			if err != nil {
				logf("hotkey: " + err.Error())
				continue
			}
			if other, ok := seen[combo.String()]; ok {
				logf(fmt.Sprintf("hotkey %s: same keys as %s, skipped", combo, other))
				continue
			}
			seen[combo.String()] = h.Keys
			if err := registry.Check(h.Action, actions.Input(maps.Clone(h.Input))); err != nil {
				logf(fmt.Sprintf("hotkey %s: %v", combo, err))
				continue
			}
			// magpie serve does not run in the person's folder, so a
			// picture needs its full path (magpie hotkey set saves one).
			if f := h.Input["file"]; f != "" && !filepath.IsAbs(f) {
				logf(fmt.Sprintf("hotkey %s: the picture path %q is not a full path; set the hotkey again", combo, filepath.Base(f)))
				continue
			}
			u, err := registerOne(h, combo)
			if errors.Is(err, hotkey.ErrTaken) {
				taken[combo.String()] = heldBack{h, combo}
				// Said once, not at every change of the settings.
				if !told[combo.String()] {
					told[combo.String()] = true
					// In its own goroutine: osascript may take seconds, and
					// registering the other hotkeys must not wait for it.
					go notifyText(ctx, d, "hotkey "+combo.String(), combo.String()+" is used by another app, so it does not work.", logf)
				}
			} else {
				delete(told, combo.String())
			}
			if errors.Is(err, hotkey.ErrUnsupported) {
				logf(fmt.Sprintf("hotkeys: %v; %d saved, none active", err, len(hks)))
				return
			}
			if err != nil {
				logf(fmt.Sprintf("hotkey %s: %v", combo, err))
				continue
			}
			active = append(active, u)
			logf(fmt.Sprintf("hotkey %s: %s", combo, describeHotkey(h)))
		}
	}

	// retry tries again for the combinations another app held. It
	// registers only those, so the keys that work are never let go, and it
	// leaves the settings fingerprint alone.
	retry := func() {
		for _, k := range slices.Sorted(maps.Keys(taken)) {
			t := taken[k]
			u, err := registerOne(t.h, t.combo)
			if errors.Is(err, hotkey.ErrTaken) {
				continue // still theirs; the person was told once already
			}
			delete(taken, k) // ours now, or refused: not tried again
			if err != nil {
				logf(fmt.Sprintf("hotkey %s: %v", t.combo, err))
				continue
			}
			delete(told, k)
			active = append(active, u)
			logf(fmt.Sprintf("hotkey %s: no longer used by another app; %s", t.combo, describeHotkey(t.h)))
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
	rt := time.NewTicker(hotkeyRetry)
	defer rt.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		case <-rt.C:
			retry()
		}
	}
}

// pressHotkey runs a hotkey's action through the service.
func pressHotkey(ctx context.Context, d deps, h config.Hotkey, combo hotkey.Combo, logf func(string)) {
	lw := &lineWriter{line: func(l string) { logf("hotkey " + combo.String() + ": " + l) }}
	defer lw.flush()
	res, handled, err := viaService(ctx, Streams{Out: io.Discard, Err: lw}, d, h.Action,
		actions.Input(maps.Clone(h.Input)), runOpts{timeout: actionTimeout(h.Action)})
	if err == nil && !handled {
		err = errors.New("magpie serve did not answer its own hotkey")
	}
	if err != nil {
		logf(fmt.Sprintf("hotkey %s: %v", combo, err))
	} else {
		logf("hotkey " + combo.String() + ": " + res.Text)
		res.Text = shownText(h, res)
	}
	notifyResult(ctx, d, "hotkey "+combo.String(), res, err, logf)
}
