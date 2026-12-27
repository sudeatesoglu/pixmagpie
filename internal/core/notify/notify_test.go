package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
)

func TestNopShowsNothing(t *testing.T) {
	var n Notifier = Nop{}
	if err := n.Notify(context.Background(), Message{Title: "t", Body: "b"}); err != nil {
		t.Fatal(err)
	}
}

func TestDescribe(t *testing.T) {
	addr := errors.New("dial tcp 192.0.2.7:80: no route")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"unreachable", fmt.Errorf("%w: %w", device.ErrUnreachable, addr), "The Pixoo did not answer."},
		{"gave up", &retry.GaveUp{Tries: 3, Elapsed: time.Second, Err: fmt.Errorf("%w: %w", device.ErrUnreachable, addr)}, "The Pixoo did not answer after 3 tries."},
		{"gave up once", &retry.GaveUp{Tries: 1, Err: device.ErrUnreachable}, "The Pixoo did not answer."},
		{"refused", &device.Error{Command: "Channel/SetIndex", Code: 1, Message: "x"}, "The Pixoo refused the command."},
		{"too large", fmt.Errorf("a.png: %w", converter.ErrTooLarge), "That picture cannot be shown."},
		{"canceled", context.Canceled, "Stopped before it finished."},
		{"deadline", context.DeadlineExceeded, "It took too long."},
		{"other", addr, "Something went wrong; see the magpie log."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Describe(tc.err)
			if got != tc.want {
				t.Errorf("Describe = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "192.0.2.7") {
				t.Errorf("the notice holds an address: %q", got)
			}
		})
	}
}

func TestClean(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "Brightness set to 40.", "Brightness set to 40."},
		{"quotes stay", `He said "hi" \ done`, `He said "hi" \ done`},
		{"newlines and tabs", "a\n\tb\r\nc", "a b c"},
		{"control characters", "a\x00b\x1b[31mc", "a b [31mc"},
		{"address", "Pixoo at 192.0.2.7:80 is off", "Pixoo at <address> is off"},
		{"non-ASCII", "Resim gösterildi ğ ş é", "Resim gösterildi ğ ş é"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Clean(tc.in); got != tc.want {
				t.Errorf("Clean(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCleanCutsLongTextByRunes(t *testing.T) {
	got := Clean(strings.Repeat("ğ", 500))
	if r := []rune(got); len(r) != MaxRunes || r[len(r)-1] != '…' {
		t.Errorf("got %d runes, last %q", len(r), r[len(r)-1])
	}
}

func TestBaseName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"cat.png", "cat.png"},
		{"/Users/sam/Pictures/cat.png", "cat.png"},
		{"~/Pictures/cat.png", "cat.png"},
		{`C:\Users\sam\Pictures\cat.png`, "cat.png"},
		{`\\server\share\dir\cat.gif`, "cat.gif"},
		{"/Users/sam/Pictures/", "Pictures"},
		{`C:\Users\sam\`, "sam"},
		{"/", ""},
		{"", ""},
	}
	for _, tc := range tests {
		if got := BaseName(tc.in); got != tc.want {
			t.Errorf("BaseName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

type recorder struct{ got []Message }

func (r *recorder) Notify(_ context.Context, m Message) error { r.got = append(r.got, m); return nil }

func TestDedupShowsTheSameNoticeOncePerWindow(t *testing.T) {
	now := time.Unix(1000, 0)
	r := &recorder{}
	d := NewDedup(r, 3*time.Second, func() time.Time { return now })
	a, b := Message{Title: "magpie", Body: "a"}, Message{Title: "magpie", Body: "b"}
	ctx := context.Background()
	_ = d.Notify(ctx, a)
	now = now.Add(2 * time.Second)
	_ = d.Notify(ctx, a) // too soon
	_ = d.Notify(ctx, b) // another text
	now = now.Add(2 * time.Second)
	_ = d.Notify(ctx, a) // 4 s since the first
	if len(r.got) != 3 || r.got[0] != a || r.got[1] != b || r.got[2] != a {
		t.Fatalf("shown: %+v", r.got)
	}
}
