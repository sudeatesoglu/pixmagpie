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
	env  []string
	name string
	args []string
}

func fake(calls *[]call, out []byte, err error) Runner {
	return func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			panic("the runner got a context without a deadline")
		}
		*calls = append(*calls, call{env, name, args})
		return out, err
	}
}

func TestNotifyRunsAConstantScriptWithTextInEnvironment(t *testing.T) {
	var calls []call
	n := Notifier{Run: fake(&calls, nil, nil)}
	if err := n.Notify(context.Background(), notify.Message{Title: "magpie", Body: "Brightness set to 40."}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("%d calls, want 1", len(calls))
	}
	c := calls[0]
	if c.name != "/usr/bin/osascript" {
		t.Errorf("name = %q", c.name)
	}
	if want := []string{"-e", Script}; !slices.Equal(c.args, want) {
		t.Errorf("args = %q, want %q", c.args, want)
	}
	for _, want := range []string{"MAGPIE_TITLE=magpie", "MAGPIE_BODY=Brightness set to 40."} {
		if !slices.Contains(c.env, want) {
			t.Errorf("env %q lacks %q", c.env, want)
		}
	}
}

func TestNotifyKeepsHostileTextOutOfTheScript(t *testing.T) {
	var calls []call
	n := Notifier{Run: fake(&calls, nil, nil)}
	body := `"; do shell script "touch /tmp/x" --` + "\n" + `\" & quit`
	if err := n.Notify(context.Background(), notify.Message{Title: `a" b`, Body: body}); err != nil {
		t.Fatal(err)
	}
	c := calls[0]
	for _, a := range c.args {
		if strings.Contains(a, "shell script") || strings.Contains(a, `a" b`) {
			t.Errorf("text reached the arguments: %q", a)
		}
	}
	// One line, quotes untouched: they are only data in the environment.
	if want := `MAGPIE_BODY="; do shell script "touch /tmp/x" -- \" & quit`; !slices.Contains(c.env, want) {
		t.Errorf("env %q lacks %q", c.env, want)
	}
}

func TestNotifyCleansTheText(t *testing.T) {
	var calls []call
	n := Notifier{Run: fake(&calls, nil, nil)}
	_ = n.Notify(context.Background(), notify.Message{Body: "Pixoo at 192.0.2.7 is off"})
	for _, want := range []string{"MAGPIE_TITLE=magpie", "MAGPIE_BODY=Pixoo at <address> is off"} {
		if !slices.Contains(calls[0].env, want) {
			t.Errorf("env %q lacks %q", calls[0].env, want)
		}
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
	n := Notifier{Run: func(ctx context.Context, _ []string, _ string, _ ...string) ([]byte, error) {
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
		"PATH=/usr/bin", "HOME=/Users/me", "LANG=tr_TR.UTF-8", "LC_ALL=C", "LC_CTYPE=UTF-8", "__CF_USER_TEXT_ENCODING=0x1F5:0x8000000:0x0",
		"MAGPIE_TOKEN=secret", "AWS_SECRET_ACCESS_KEY=x", "LANGUAGE=x", "PATHEXT=x", "SHELL=/bin/zsh", "novalue",
	})
	want := []string{"PATH=/usr/bin", "HOME=/Users/me", "LANG=tr_TR.UTF-8", "LC_ALL=C", "LC_CTYPE=UTF-8", "__CF_USER_TEXT_ENCODING=0x1F5:0x8000000:0x0"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
