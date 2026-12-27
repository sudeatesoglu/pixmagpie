package traytest

import (
	"errors"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

var _ tray.Tray = (*Fake)(nil)

func TestFakeRecordsMenusAndClicks(t *testing.T) {
	f := &Fake{}
	if f.Click("a") {
		t.Fatal("a click with no handler reported true")
	}
	var got []string
	f.OnClick(func(id string) { got = append(got, id) })
	sub := []tray.Item{{ID: "x", Title: "X"}}
	m := tray.Menu{{Title: "status", Disabled: true}, {Title: "More", Children: sub}}
	if err := f.SetMenu(m); err != nil {
		t.Fatal(err)
	}
	sub[0].Title = "changed" // later edits of the caller's menu are not seen
	m[0].Title = "changed"
	if last := f.Last(); last[0].Title != "status" || last[1].Children[0].Title != "X" {
		t.Fatalf("Last = %+v", last)
	}
	if !f.Click("x") || len(got) != 1 || got[0] != "x" {
		t.Fatalf("clicks = %v", got)
	}
	if len(f.Menus()) != 1 {
		t.Fatalf("Menus = %d", len(f.Menus()))
	}
}

func TestFakeErr(t *testing.T) {
	boom := errors.New("boom")
	f := &Fake{Err: boom}
	if err := f.SetMenu(tray.Menu{{Title: "a"}}); !errors.Is(err, boom) {
		t.Fatalf("error = %v", err)
	}
	if f.Last() != nil {
		t.Fatal("a failing SetMenu recorded a menu")
	}
}
