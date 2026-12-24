package osascript

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/core/notify"
)

type call struct {
	name string
	args []string
}

func fake(calls *[]call, out []byte, err error) Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			panic("the runner got a context without a deadline")
		}
		*calls = append(*calls, call{name, args})
		return out, err
	}
}

// scriptArgs is what comes before the "--": the constant script.
func scriptArgs() []string {
	var out []string
	for _, l := range Script {
		out = append(out, "-e", l)
	}
	return out
}

func notice(t *testing.T, m notify.Message) call {
	t.Helper()
	var calls []call
	if err := (Notifier{Run: fake(&calls, nil, nil)}).Notify(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("%d calls, want 1", len(calls))
	}
	return calls[0]
}

func TestNotifyRunsAConstantScriptWithTheTextsAfterDashDash(t *testing.T) {
	c := notice(t, notify.Message{Title: "magpie", Body: "Brightness set to 40."})
	if c.name != "/usr/bin/osascript" {
		t.Errorf("name = %q", c.name)
	}
	want := append(scriptArgs(), "--", "Brightness set to 40.", "magpie")
	if !slices.Equal(c.args, want) {
		t.Errorf("args = %q, want %q", c.args, want)
	}
}

func TestNotifyPutsDashDashRightBeforeTheTexts(t *testing.T) {
	for _, body := range []string{"-e foo -x", "-", "--", "--help", "", "kuş ğ ı İ 🐦"} {
		c := notice(t, notify.Message{Body: body})
		n := len(c.args)
		if n < 3 || c.args[n-3] != "--" || c.args[n-2] != body || c.args[n-1] != "magpie" {
			t.Errorf("body %q: args %q", body, c.args)
		}
		if i := slices.Index(c.args, "--"); i != n-3 {
			t.Errorf("body %q: the first -- is at %d, want %d", body, i, n-3)
		}
	}
}

func TestNotifyKeepsHostileTextOutOfTheScript(t *testing.T) {
	body := `"; do shell script "touch /tmp/x" --` + "\n" + `\" & quit`
	c := notice(t, notify.Message{Title: `a" b`, Body: body})
	if !slices.Equal(c.args[:len(c.args)-3], scriptArgs()) {
		t.Errorf("the script changed: %q", c.args)
	}
	for _, a := range c.args[:len(c.args)-3] {
		if strings.Contains(a, "shell script") || strings.Contains(a, `a" b`) {
			t.Errorf("text reached the script: %q", a)
		}
	}
	// One line, quotes untouched: they are only data after the "--".
	if got := c.args[len(c.args)-2]; got != `"; do shell script "touch /tmp/x" -- \" & quit` {
		t.Errorf("body = %q", got)
	}
}

func TestNotifyCleansTheText(t *testing.T) {
	c := notice(t, notify.Message{Body: "Pixoo at 192.0.2.7 is off"})
	if got := c.args[len(c.args)-2:]; !slices.Equal(got, []string{"Pixoo at <address> is off", "magpie"}) {
		t.Errorf("texts = %q", got)
	}
}

func TestNotifyReturnsTheRunnersError(t *testing.T) {
	var calls []call
	boom := errors.New("exit status 1")
	n := Notifier{Run: fake(&calls, []byte("not allowed\n"), boom)}
	err := n.Notify(context.Background(), notify.Message{Body: "x"})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("err = %v", err)
	}
}

func TestNotifyStopsWithItsContext(t *testing.T) {
	n := Notifier{Run: func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := n.Notify(ctx, notify.Message{Body: "x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestChildEnvKeepsOnlyWhatOsascriptNeeds(t *testing.T) {
	got := ChildEnv([]string{
		"PATH=/usr/bin", "HOME=/Users/me", "LANG=tr_TR.UTF-8", "LC_ALL=C", "LC_CTYPE=UTF-8",
		"MAGPIE_TOKEN=secret", "AWS_SECRET_ACCESS_KEY=x", "LANGUAGE=x", "PATHEXT=x", "SHELL=/bin/zsh", "novalue",
		"__CF_USER_TEXT_ENCODING=0x1F5:0x8000000:0x0",
	})
	want := []string{"PATH=/usr/bin", "HOME=/Users/me", "LANG=tr_TR.UTF-8", "LC_ALL=C", "LC_CTYPE=UTF-8"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
