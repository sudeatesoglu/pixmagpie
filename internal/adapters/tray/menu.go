package tray

import (
	"encoding/json"

	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

// node is one menu line as the Objective-C side reads it (as JSON).
type node struct {
	Handle   uint32 `json:"h,omitempty"` // 0: not clickable
	Title    string `json:"t,omitempty"`
	Sep      bool   `json:"s,omitempty"`
	Disabled bool   `json:"d,omitempty"`
	Checked  bool   `json:"c,omitempty"`
	Children []node `json:"k,omitempty"`
}

// encode turns a menu into JSON for the native side and returns the
// handles it handed out, each mapped back to the item's ID. Handles
// start after *last and are never reused, so a click from a menu that
// has since been replaced cannot reach the wrong item. A line gets a
// handle only if it can be clicked: it has an ID and no submenu.
func encode(m tray.Menu, last *uint32) ([]byte, map[uint32]string, error) {
	ids := map[uint32]string{}
	var conv func(items []tray.Item) []node
	conv = func(items []tray.Item) []node {
		out := make([]node, 0, len(items))
		for _, it := range items {
			n := node{Title: it.Title, Disabled: it.Disabled, Checked: it.Checked}
			switch {
			case it.Title == tray.Separator && it.ID == "" && len(it.Children) == 0:
				n = node{Sep: true}
			case len(it.Children) > 0:
				n.Children = conv(it.Children)
			case it.ID != "":
				*last++
				n.Handle = *last
				ids[n.Handle] = it.ID
			}
			out = append(out, n)
		}
		return out
	}
	b, err := json.Marshal(conv(m))
	return b, ids, err
}
