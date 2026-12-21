package pixoo

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
)

func addrPort(t *testing.T, srv *httptest.Server) netip.AddrPort {
	t.Helper()
	ap, err := netip.ParseAddrPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return ap
}

// silentServer accepts requests and never answers, like a host that
// takes the connection and then hangs. Handlers are released when the
// test ends, so closing the server does not wait for them.
func silentServer(t *testing.T) *httptest.Server {
	t.Helper()
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // lets the server notice the client leaving
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	t.Cleanup(func() { close(stop); srv.Close() })
	return srv
}

func TestFind(t *testing.T) {
	pixooA := httptest.NewServer(&fakePixoo{t: t})
	defer pixooA.Close()
	pixooB := httptest.NewServer(&fakePixoo{t: t})
	defer pixooB.Close()
	// Something else on the network: a web server that is not a Pixoo.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>router</html>"))
	}))
	defer other.Close()
	// Something on port 9000 that answers the commands but is not a Pixoo.
	lookalike := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ReturnCode":0,"SelectIndex":0,"Brightness":50}`))
	}))
	defer lookalike.Close()
	silent := silentServer(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	gone := addrPort(t, closed)
	closed.Close()

	a, b := addrPort(t, pixooA), addrPort(t, pixooB)
	targets := []netip.AddrPort{addrPort(t, silent), b, addrPort(t, other), addrPort(t, lookalike), gone, a}
	start := time.Now()
	got := Find(context.Background(), targets, FindOptions{Timeout: 200 * time.Millisecond, Parallel: 2})
	if time.Since(start) > 5*time.Second {
		t.Fatalf("Find took %v", time.Since(start))
	}
	if len(got) != 2 {
		t.Fatalf("found %v, want the two Pixoos", got)
	}
	want := []netip.AddrPort{a, b}
	if a.Compare(b) > 0 {
		want = []netip.AddrPort{b, a}
	}
	for i, f := range got {
		if f.Addr != want[i] || f.Status != (device.Status{Channel: device.Cloud, Brightness: 74, ID: "1"}) {
			t.Errorf("found[%d] = %+v, want %v", i, f, want[i])
		}
	}
}

func TestFindStopsWhenCancelled(t *testing.T) {
	silent := silentServer(t)
	targets := make([]netip.AddrPort, 50)
	for i := range targets {
		targets[i] = addrPort(t, silent)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if got := Find(ctx, targets, FindOptions{Timeout: time.Minute, Parallel: 4}); len(got) != 0 {
		t.Fatalf("found %v", got)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("Find kept going for %v after the cancel", time.Since(start))
	}
}

func TestFoundAddress(t *testing.T) {
	if got := (Found{Addr: netip.MustParseAddrPort("192.0.2.7:9000")}).Address(); got != "192.0.2.7" {
		t.Errorf("default port: %q", got)
	}
	if got := (Found{Addr: netip.MustParseAddrPort("192.0.2.7:80")}).Address(); got != "192.0.2.7:80" {
		t.Errorf("other port: %q", got)
	}
}

func TestNetworks(t *testing.T) {
	got := networks([]netip.Prefix{
		netip.MustParsePrefix("192.168.1.20/24"),
		netip.MustParsePrefix("192.168.1.21/24"), // same network again
		netip.MustParsePrefix("10.1.2.3/16"),     // wide: narrowed to a /24
		netip.MustParsePrefix("172.16.5.9/28"),   // small
		netip.MustParsePrefix("203.0.113.4/24"),  // public: never scanned
		netip.MustParsePrefix("192.168.9.1/32"),  // no other hosts
		netip.MustParsePrefix("fd00::1/64"),      // IPv6: skipped
	})
	if len(got) != 3 {
		t.Fatalf("networks = %+v", got)
	}
	tests := []struct {
		prefix      string
		hosts       int
		first, last string
		narrowed    bool
	}{
		{"192.168.1.0/24", 253, "192.168.1.1", "192.168.1.254", false},
		{"10.1.2.0/24", 253, "10.1.2.1", "10.1.2.254", true},
		{"172.16.5.0/28", 13, "172.16.5.1", "172.16.5.14", false},
	}
	for i, tt := range tests {
		n := got[i]
		if n.Prefix.String() != tt.prefix || len(n.Hosts) != tt.hosts || n.Narrowed != tt.narrowed ||
			n.Hosts[0].String() != tt.first || n.Hosts[len(n.Hosts)-1].String() != tt.last {
			t.Errorf("network %d = %v, %d hosts (%v..%v), narrowed %v; want %+v",
				i, n.Prefix, len(n.Hosts), n.Hosts[0], n.Hosts[len(n.Hosts)-1], n.Narrowed, tt)
		}
		for _, h := range n.Hosts {
			if h.String() == "192.168.1.20" || h.String() == "10.1.2.3" || h.String() == "172.16.5.9" {
				t.Errorf("this computer's own address %v is in the list", h)
			}
		}
	}
}

func TestLocalNetworks(t *testing.T) {
	// Whatever this machine has; only check that it does not fail and
	// lists nothing public.
	ns, err := LocalNetworks()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range ns {
		if !n.Prefix.Addr().IsPrivate() {
			t.Errorf("public network %v", n.Prefix)
		}
	}
}
