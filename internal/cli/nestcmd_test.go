package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest/nesttest"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
)

func nestWorld(t *testing.T) (*world, *nesttest.Fake) {
	t.Helper()
	w := newWorld(t)
	f := &nesttest.Fake{}
	w.nest = f
	return w, f
}

func TestNestListEmpty(t *testing.T) {
	w, _ := nestWorld(t)
	code, out, errOut := w.run("nest", "list")
	if code != exitcode.OK || !strings.Contains(out, "The nest is empty.") || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestNestListShowsItemsAndTotalSize(t *testing.T) {
	w, f := nestWorld(t)
	ctx := context.Background()
	kept := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	_ = f.Add(ctx, nest.Item{GalleryID: 4242, Name: "Night owl", Author: "Pip", Kept: kept}, make([]byte, 1536))
	_ = f.Add(ctx, nest.Item{GalleryID: 7, Name: "Red\x1b[2Jfox\u202Eevil", Author: "Zed", Kept: kept.Add(time.Hour)}, make([]byte, 512))
	code, out, errOut := w.run("nest", "list")
	if code != exitcode.OK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	for _, want := range []string{"Night owl", "Pip", "4242", "2026-12-01 10:00", "Zed", "2 kept, 2.0 KB on disk."} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.ContainsAny(out, "\x1b\u202E") {
		t.Errorf("a control character reached the terminal:\n%q", out)
	}
	if strings.Index(out, "Night owl") > strings.Index(out, "Red") {
		t.Errorf("the oldest should come first:\n%s", out)
	}
}

func TestNestRemove(t *testing.T) {
	w, f := nestWorld(t)
	ctx := context.Background()
	_ = f.Add(ctx, nest.Item{GalleryID: 9, Name: "x"}, []byte("x"))
	code, out, _ := w.run("nest", "remove", "9")
	if code != exitcode.OK || !strings.Contains(out, "Removed artwork 9") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if items, _ := f.List(ctx); len(items) != 0 {
		t.Fatalf("still there: %+v", items)
	}
}

func TestNestRemoveErrors(t *testing.T) {
	w, _ := nestWorld(t)
	tests := []struct {
		args []string
		code exitcode.Code
		msg  string
	}{
		{[]string{"nest", "remove", "5"}, exitcode.Failed, "not in the nest"},
		{[]string{"nest", "remove", "abc"}, exitcode.Usage, "not a gallery id"},
		{[]string{"nest", "remove", "0"}, exitcode.Usage, "not a gallery id"},
		{[]string{"nest", "remove"}, exitcode.Usage, "magpie help"},
	}
	for _, tt := range tests {
		code, _, errOut := w.run(tt.args...)
		if code != tt.code || !strings.Contains(errOut, tt.msg) {
			t.Errorf("%v: code=%d err=%q; want %d with %q", tt.args, code, errOut, tt.code, tt.msg)
		}
	}
}

func TestNestDamagedIsReportedNotHidden(t *testing.T) {
	w, f := nestWorld(t)
	f.Err = nest.ErrInvalid
	code, _, errOut := w.run("nest", "list")
	if code != exitcode.Failed || !strings.Contains(errOut, "damaged") || !strings.Contains(errOut, "left it as it is") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestNestUnavailable(t *testing.T) {
	w := newWorld(t) // no nest
	code, _, errOut := w.run("nest", "list")
	if code != exitcode.Failed || errOut == "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}
