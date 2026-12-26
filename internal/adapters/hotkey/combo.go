// Package hotkey registers system-wide key combinations. On macOS it
// uses Carbon's RegisterEventHotKey, which needs no permission; other
// systems are not supported yet.
//
// On macOS the system delivers hotkeys to the main thread, so a program
// that uses them runs its work inside Main, which keeps the main thread
// for the system's event loop.
package hotkey

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

var (
	// ErrUnsupported means hotkeys do not work on this system or build.
	ErrUnsupported = errors.New("hotkeys work on macOS only for now (and need a build with cgo)")
	// ErrTaken means another app already holds the combination.
	ErrTaken = errors.New("another app already uses this key combination")
	// ErrNoLoop means Register was called outside Main.
	ErrNoLoop = errors.New("hotkeys need the event loop: run the work inside hotkey.Main")
	// ErrNoSession means this process has no window server session (it
	// runs over ssh or as a background job), so AppKit cannot start. It
	// matches ErrUnsupported with errors.Is: hotkeys do not work here
	// either, so callers that handle that case handle this one.
	ErrNoSession error = noSessionError{}
)

type noSessionError struct{}

func (noSessionError) Error() string {
	return "there is no window server session here (ssh or a background job?), so hotkeys do not work"
}

func (noSessionError) Is(target error) bool { return target == ErrUnsupported }

// Mod is a set of modifier keys.
type Mod uint8

const (
	Ctrl Mod = 1 << iota
	Alt      // Option on a Mac keyboard
	Shift
	Cmd
)

// Combo is a key with its modifiers, such as ctrl+alt+b.
type Combo struct {
	Mods Mod
	Key  string // a name from the key table, such as "b", "f5" or "space"
}

var modNames = []struct {
	mod   Mod
	names []string
}{
	{Ctrl, []string{"ctrl", "control"}},
	{Alt, []string{"alt", "option", "opt"}},
	{Shift, []string{"shift"}},
	{Cmd, []string{"cmd", "command"}},
}

// keyAliases are other names people use for a key.
var keyAliases = map[string]string{"enter": "return", "esc": "escape", "backspace": "delete"}

// Parse reads a combination such as "ctrl+alt+b" or "cmd+shift+f5".
// Case and spaces do not matter. A key needs at least one modifier,
// so typing is never taken over, except F13 to F20, which no keyboard
// types with.
func Parse(s string) (Combo, error) {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(s, " ", "")), "+")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return Combo{}, fmt.Errorf("%q: give modifiers and a key, such as ctrl+alt+b", s)
	}
	var c Combo
	for _, p := range parts[:len(parts)-1] {
		m, ok := modByName(p)
		if !ok {
			return Combo{}, fmt.Errorf("%q: %q is not a modifier (use ctrl, alt, shift or cmd)", s, p)
		}
		if c.Mods&m != 0 {
			return Combo{}, fmt.Errorf("%q: %s twice", s, p)
		}
		c.Mods |= m
	}
	key := parts[len(parts)-1]
	if a, ok := keyAliases[key]; ok {
		key = a
	}
	if _, ok := macKeyCodes[key]; !ok {
		if _, isMod := modByName(key); isMod {
			return Combo{}, fmt.Errorf("%q: ends with a modifier; add a key, such as %s+b", s, key)
		}
		return Combo{}, fmt.Errorf("%q: %q is not a key magpie knows", s, key)
	}
	c.Key = key
	if c.Mods == 0 && !freeKey(key) {
		return Combo{}, fmt.Errorf("%q: add a modifier (ctrl, alt, shift or cmd), so the key still types", s)
	}
	if c.Mods == Shift && !isFKey(key) {
		return Combo{}, fmt.Errorf("%q: shift alone would take over capital letters, selecting text and the like; add ctrl, alt or cmd", s)
	}
	return c, nil
}

func modByName(name string) (Mod, bool) {
	for _, m := range modNames {
		if slices.Contains(m.names, name) {
			return m.mod, true
		}
	}
	return 0, false
}

// isFKey reports the function keys F1 to F20.
func isFKey(key string) bool {
	if _, ok := macKeyCodes[key]; !ok || len(key) < 2 || key[0] != 'f' {
		return false
	}
	n, err := strconv.Atoi(key[1:])
	return err == nil && n >= 1 && n <= 20
}

// freeKey reports keys that type nothing, F13 to F20.
func freeKey(key string) bool {
	switch key {
	case "f13", "f14", "f15", "f16", "f17", "f18", "f19", "f20":
		return true
	}
	return false
}

// String writes the combination the way Parse reads it, modifiers in a
// fixed order: ctrl+alt+shift+cmd+key.
func (c Combo) String() string {
	var b strings.Builder
	for _, m := range modNames {
		if c.Mods&m.mod != 0 {
			b.WriteString(m.names[0])
			b.WriteByte('+')
		}
	}
	b.WriteString(c.Key)
	return b.String()
}

// macKeyCodes are the virtual key codes of a US-layout Mac keyboard
// (kVK_* in Carbon's Events.h). A hotkey names a key's position, so on
// other layouts a letter may sit elsewhere.
var macKeyCodes = map[string]uint32{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9,
	"b": 11, "q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17,
	"1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "=": 24, "9": 25, "7": 26,
	"-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33, "i": 34, "p": 35,
	"l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44,
	"n": 45, "m": 46, ".": 47, "`": 50,
	"return": 36, "tab": 48, "space": 49, "delete": 51, "escape": 53,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100,
	"f9": 101, "f10": 109, "f11": 103, "f12": 111, "f13": 105, "f14": 107, "f15": 113,
	"f16": 106, "f17": 64, "f18": 79, "f19": 80, "f20": 90,
	"left": 123, "right": 124, "down": 125, "up": 126,
}

// carbonMods turns modifiers into Carbon's flags (cmdKey, shiftKey,
// optionKey, controlKey in Events.h).
func carbonMods(m Mod) uint32 {
	var f uint32
	if m&Cmd != 0 {
		f |= 0x100
	}
	if m&Shift != 0 {
		f |= 0x200
	}
	if m&Alt != 0 {
		f |= 0x800
	}
	if m&Ctrl != 0 {
		f |= 0x1000
	}
	return f
}
