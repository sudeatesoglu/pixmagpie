package device

import (
	"strings"
	"testing"
)

func TestChannelNames(t *testing.T) {
	for _, c := range []Channel{Clock, Cloud, Visualizer, Custom} {
		got, err := ParseChannel(c.String())
		if err != nil || got != c {
			t.Errorf("ParseChannel(%q) = %v, %v; want %v", c.String(), got, err, c)
		}
	}
	if got := Channel(9).String(); got != "channel 9" {
		t.Errorf("Channel(9).String() = %q", got)
	}
	if _, err := ParseChannel("Clock"); err == nil || !strings.Contains(err.Error(), "use clock") {
		t.Errorf("ParseChannel(Clock) error = %v", err)
	}
}

func TestErrorMessage(t *testing.T) {
	if got := (&Error{Command: "Draw/SendRemote", Code: 1}).Error(); got != "Draw/SendRemote: the device refused (code 1)" {
		t.Errorf("got %q", got)
	}
	if got := (&Error{Command: "X", Code: 2, Message: "busy"}).Error(); got != "X: the device refused (code 2): busy" {
		t.Errorf("got %q", got)
	}
}
