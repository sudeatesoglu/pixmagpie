package actions

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud"
	"github.com/sudeatesoglu/pixmagpie/internal/core/cloud/cloudtest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/feed"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest/nesttest"
)

// The compile-time checks: the real player is a Feed, and a cloud
// Gallery is Files. If either changes shape, this file stops compiling.
var (
	_ Feed  = (*feed.Player)(nil)
	_ Files = cloud.Gallery(nil)
	_ Files = (*cloudtest.Fake)(nil)
)

// fakeFeed is a Feed that plays a list, one artwork per Next.
type fakeFeed struct {
	list    []cloud.Artwork
	pos     int // index of the current artwork; -1 before the first
	pinned  bool
	err     error
	pinCall []bool
}

func newFakeFeed(list ...cloud.Artwork) *fakeFeed { return &fakeFeed{list: list, pos: -1} }

func (f *fakeFeed) Current() (cloud.Artwork, bool) {
	if f.pos < 0 {
		return cloud.Artwork{}, false
	}
	return f.list[f.pos], true
}

func (f *fakeFeed) Next(context.Context) error {
	if f.err != nil {
		return f.err
	}
	if f.pos+1 < len(f.list) {
		f.pos++
	}
	return nil
}

func (f *fakeFeed) Back(context.Context) error {
	if f.err != nil {
		return f.err
	}
	if f.pos <= 0 {
		return feed.ErrNoHistory
	}
	f.pos--
	return nil
}

func (f *fakeFeed) Pin(_ context.Context, on bool) error {
	if f.err != nil {
		return f.err
	}
	f.pinned = on
	f.pinCall = append(f.pinCall, on)
	return nil
}

func (f *fakeFeed) Status() feed.Status { return feed.Status{Pinned: f.pinned, Playing: f.pos >= 0} }

var (
	owl = cloud.Artwork{GalleryID: 11, FileID: "file-owl", Name: "Night owl", Author: "Pip"}
	fox = cloud.Artwork{GalleryID: 22, FileID: "file-fox", Name: "Red fox", Author: "Zed"}
)

type feedWorld struct {
	env   Env
	feed  *fakeFeed
	nest  *nesttest.Fake
	cloud *cloudtest.Fake
	reg   *Registry
}

func newFeedWorld(t *testing.T) *feedWorld {
	t.Helper()
	w := &feedWorld{
		feed: newFakeFeed(owl, fox),
		nest: &nesttest.Fake{},
		cloud: &cloudtest.Fake{Files: map[string][]byte{
			"file-owl": []byte("owl bytes"), "file-fox": []byte("fox bytes"),
		}},
		reg: builtin(t),
	}
	w.env = Env{
		Feed: w.feed, Nest: w.nest, Files: w.cloud,
		Now: func() time.Time { return time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC) },
	}
	return w
}

func (w *feedWorld) run(t *testing.T, name string) (Result, error) {
	t.Helper()
	return w.reg.Run(context.Background(), w.env, name, nil)
}

func TestFeedActionsAreRegisteredWithoutParameters(t *testing.T) {
	r := builtin(t)
	for _, name := range []string{"now", "next", "back", "pin", "keep"} {
		a, ok := r.Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if len(a.Params) != 0 || !a.NoDevice {
			t.Errorf("%s: params=%v NoDevice=%v; want none and true", name, a.Params, a.NoDevice)
		}
		if err := r.Check(name, nil); err != nil {
			t.Errorf("%s: Check = %v", name, err)
		}
		if err := r.Check(name, Input{"x": "1"}); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: Check with input = %v; want ErrBadInput", name, err)
		}
	}
}

func TestNow(t *testing.T) {
	w := newFeedWorld(t)
	res, err := w.run(t, "now")
	if err != nil || res.Text != "Nothing is playing yet." || res.Values["playing"] != false {
		t.Fatalf("before anything plays: %+v, %v", res, err)
	}
	_ = w.feed.Next(context.Background())
	res, err = w.run(t, "now")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"playing": true, "gallery_id": int64(11), "name": "Night owl", "author": "Pip"}
	if !reflect.DeepEqual(res.Values, want) {
		t.Fatalf("Values = %v; want %v (no file id, no addresses)", res.Values, want)
	}
	for _, s := range []string{"Night owl", "Pip", "11"} {
		if !strings.Contains(res.Text, s) {
			t.Errorf("Text %q lacks %q", res.Text, s)
		}
	}
	if strings.Contains(res.Text, "file-owl") {
		t.Errorf("Text %q shows the file id", res.Text)
	}
}

func TestNowCleansControlCharacters(t *testing.T) {
	w := newFeedWorld(t)
	w.feed.list = []cloud.Artwork{{GalleryID: 5, Name: "Hi\x1b[2Jthere", Author: "A\nB"}}
	_ = w.feed.Next(context.Background())
	res, _ := w.run(t, "now")
	if strings.ContainsAny(res.Text, "\x1b\n") || res.Values["name"] != "Hi [2Jthere" || res.Values["author"] != "A B" {
		t.Fatalf("not cleaned: %q %v", res.Text, res.Values)
	}
}

func TestNextAndBack(t *testing.T) {
	w := newFeedWorld(t)
	res, err := w.run(t, "next")
	if err != nil || res.Values["gallery_id"] != int64(11) {
		t.Fatalf("first next = %+v, %v", res, err)
	}
	res, err = w.run(t, "next")
	if err != nil || res.Values["gallery_id"] != int64(22) || !strings.Contains(res.Text, "Red fox") {
		t.Fatalf("second next = %+v, %v", res, err)
	}
	res, err = w.run(t, "back")
	if err != nil || res.Values["gallery_id"] != int64(11) {
		t.Fatalf("back = %+v, %v", res, err)
	}
}

func TestBackAtTheStartIsPlain(t *testing.T) {
	w := newFeedWorld(t)
	_, _ = w.run(t, "next")
	_, err := w.run(t, "back")
	if !errors.Is(err, feed.ErrNoHistory) || err.Error() != "there is no earlier artwork to go back to" {
		t.Fatalf("back at the start = %v", err)
	}
}

func TestPinToggles(t *testing.T) {
	w := newFeedWorld(t)
	res, err := w.run(t, "pin")
	if err != nil || !strings.HasPrefix(res.Text, "Pinned") || res.Values["pinned"] != true {
		t.Fatalf("first pin = %+v, %v", res, err)
	}
	res, err = w.run(t, "pin")
	if err != nil || !strings.HasPrefix(res.Text, "Released") || res.Values["pinned"] != false {
		t.Fatalf("second pin = %+v, %v", res, err)
	}
	if !reflect.DeepEqual(w.feed.pinCall, []bool{true, false}) {
		t.Fatalf("Pin calls = %v", w.feed.pinCall)
	}
}

func TestKeep(t *testing.T) {
	w := newFeedWorld(t)
	_, _ = w.run(t, "next")
	res, err := w.run(t, "keep")
	if err != nil || res.Text != "Kept Night owl." || res.Values["kept"] != true {
		t.Fatalf("keep = %+v, %v", res, err)
	}
	it, file, err := w.nest.Get(context.Background(), 11)
	if err != nil || string(file) != "owl bytes" {
		t.Fatalf("nest has %+v %q, %v", it, file, err)
	}
	if it.Name != "Night owl" || it.Author != "Pip" || it.FileID != "file-owl" || !it.Kept.Equal(w.env.Now()) {
		t.Fatalf("item = %+v", it)
	}
}

func TestKeepTwiceIsHarmlessAndAsksTheCloudOnce(t *testing.T) {
	w := newFeedWorld(t)
	_, _ = w.run(t, "next")
	if _, err := w.run(t, "keep"); err != nil {
		t.Fatal(err)
	}
	res, err := w.run(t, "keep")
	if err != nil || !strings.Contains(res.Text, "already in the nest") {
		t.Fatalf("second keep = %+v, %v", res, err)
	}
	if list, _ := w.nest.List(context.Background()); len(list) != 1 {
		t.Fatalf("nest has %d items", len(list))
	}
	if len(w.cloud.Calls) != 1 {
		t.Fatalf("cloud calls = %v; the second keep should not ask", w.cloud.Calls)
	}
}

func TestKeepFailures(t *testing.T) {
	t.Run("nothing playing", func(t *testing.T) {
		w := newFeedWorld(t)
		if _, err := w.run(t, "keep"); !errors.Is(err, ErrNothingPlaying) {
			t.Fatalf("keep = %v", err)
		}
	})
	t.Run("the cloud fails", func(t *testing.T) {
		w := newFeedWorld(t)
		_, _ = w.run(t, "next")
		w.cloud.Err = cloud.ErrRateLimited
		_, err := w.run(t, "keep")
		if !errors.Is(err, cloud.ErrRateLimited) {
			t.Fatalf("keep = %v", err)
		}
		if list, _ := w.nest.List(context.Background()); len(list) != 0 {
			t.Fatal("something was kept")
		}
	})
	t.Run("the nest fails", func(t *testing.T) {
		w := newFeedWorld(t)
		_, _ = w.run(t, "next")
		w.nest.Err = nest.ErrInvalid
		if _, err := w.run(t, "keep"); !errors.Is(err, nest.ErrInvalid) {
			t.Fatalf("keep = %v", err)
		}
	})
	t.Run("no nest", func(t *testing.T) {
		w := newFeedWorld(t)
		w.env.Nest = nil
		if _, err := w.run(t, "keep"); err == nil || !strings.Contains(err.Error(), "no nest") {
			t.Fatalf("keep = %v", err)
		}
	})
	t.Run("no files", func(t *testing.T) {
		w := newFeedWorld(t)
		w.env.Files = nil
		if _, err := w.run(t, "keep"); err == nil || !strings.Contains(err.Error(), "fetch") {
			t.Fatalf("keep = %v", err)
		}
	})
}

func TestEveryFeedActionSaysTheFeedIsOffWhenThereIsNone(t *testing.T) {
	r := builtin(t)
	for _, name := range []string{"now", "next", "back", "pin", "keep"} {
		_, err := r.Run(context.Background(), Env{}, name, nil)
		if !errors.Is(err, ErrFeedOff) || err.Error() != "the feed is not running" {
			t.Errorf("%s with no feed = %v", name, err)
		}
	}
}

func TestAFailingFeedPassesItsError(t *testing.T) {
	w := newFeedWorld(t)
	w.feed.err = feed.ErrStopped
	for _, name := range []string{"next", "back", "pin"} {
		if _, err := w.run(t, name); !errors.Is(err, feed.ErrStopped) {
			t.Errorf("%s = %v; want ErrStopped", name, err)
		}
	}
}

func TestCleanRemovesWhatCanDisguiseATitle(t *testing.T) {
	for in, want := range map[string]string{
		"plain":             "plain",
		"a\x1b[2Jb":         "a [2Jb",
		"gnp\u202Efdp":      "gnp fdp", // right-to-left override
		"a\u200Bb\u2066c":   "a b c",   // zero-width space, isolate
		"x\u2028y\u2029z\n": "x y z",
		"Zoë 猫 \U0001F989":  "Zoë 猫 \U0001F989", // letters and emoji stay
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q; want %q", in, got, want)
		}
	}
}
