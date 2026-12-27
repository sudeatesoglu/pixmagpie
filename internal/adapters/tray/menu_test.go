package tray

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

func TestEncodeHandlesAndIDs(t *testing.T) {
	m := tray.Menu{
		{Title: "Pixoo: connected", Disabled: true},
		{Title: tray.Separator},
		{ID: "bright.50", Title: "50 %", Checked: true},
		{Title: "Hotkeys", Children: []tray.Item{
			{ID: "hk.1", Title: "ctrl+alt+d"},
			{Title: tray.Separator},
			{ID: "hk.2", Title: "ctrl+alt+u"},
		}},
		{ID: "quit", Title: "Quit"},
	}
	var last uint32 = 10
	data, ids, err := encode(m, &last)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uint32]string{11: "bright.50", 12: "hk.1", 13: "hk.2", 14: "quit"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	if last != 14 {
		t.Fatalf("last = %d, want 14", last)
	}

	var got []node
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || !got[0].Disabled || got[0].Handle != 0 {
		t.Fatalf("status line wrong: %+v", got)
	}
	if !got[1].Sep || got[1].Title != "" {
		t.Fatalf("separator wrong: %+v", got[1])
	}
	if !got[2].Checked || got[2].Handle != 11 {
		t.Fatalf("checked item wrong: %+v", got[2])
	}
	sub := got[3]
	if sub.Handle != 0 || len(sub.Children) != 3 || !sub.Children[1].Sep || sub.Children[2].Handle != 13 {
		t.Fatalf("submenu wrong: %+v", sub)
	}
}

// A second menu gets new handles: a click from a menu that has been
// replaced must not reach a different item.
func TestEncodeNeverReusesHandles(t *testing.T) {
	var last uint32
	m := tray.Menu{{ID: "a", Title: "A"}}
	_, first, _ := encode(m, &last)
	_, second, _ := encode(m, &last)
	for h := range first {
		if _, again := second[h]; again {
			t.Fatalf("handle %d handed out twice", h)
		}
	}
}

func TestEncodeLinesWithoutAnIDCannotBeClicked(t *testing.T) {
	var last uint32
	_, ids, err := encode(tray.Menu{{Title: "Just text"}, {Title: "Submenu", ID: "x", Children: []tray.Item{{Title: "inner"}}}}, &last)
	if err != nil || len(ids) != 0 {
		t.Fatalf("ids = %v, err = %v; want none", ids, err)
	}
}

func TestEncodeEmptyMenu(t *testing.T) {
	var last uint32
	data, ids, err := encode(nil, &last)
	if err != nil || string(data) != "[]" || len(ids) != 0 {
		t.Fatalf("got %q, %v, %v", data, ids, err)
	}
}
