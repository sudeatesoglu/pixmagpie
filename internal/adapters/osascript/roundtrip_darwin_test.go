//go:build darwin

package osascript

import (
	"context"
	"os"
	"testing"
	"time"
)

// The real osascript, with the same command line a notice uses but a
// script that returns the first argument instead of showing it, so
// nothing appears on the screen. It checks that texts arrive byte for
// byte (the environment would have garbled them, as MacRoman).
func TestRealOsascriptReturnsTheTextsUnchanged(t *testing.T) {
	if _, err := os.Stat(Path); err != nil {
		t.Skip("no " + Path)
	}
	script := []string{"on run argv", "return item 1 of argv", "end run"}
	for _, text := range []string{
		`kuş ğ ı İ 🐦 "q" \b`,
		"-e foo -x",
		"-",
		`"; do shell script "false" --`,
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		out, err := Exec(ctx, Path, args(script, text, "title")...)
		cancel()
		if err != nil {
			t.Fatalf("%q: %v (%s)", text, err, out)
		}
		// osascript ends what it prints with one newline.
		if got := string(out); got != text+"\n" {
			t.Errorf("sent %q, got back %q", text, got)
		}
	}
}
