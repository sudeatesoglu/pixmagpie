package pixoo

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
)

// deviceType is what a Pixoo puts in the DeviceType field of replies.
const deviceType = "Divoom"

// Found is a host that answered like a Pixoo.
type Found struct {
	Addr   netip.AddrPort
	Status device.Status
}

// Address is how to save a found device: the IP alone when it uses
// the default port.
func (f Found) Address() string {
	if strconv.Itoa(int(f.Addr.Port())) == DefaultPort {
		return f.Addr.Addr().String()
	}
	return f.Addr.String()
}

// FindOptions tune Find. Zero values mean the defaults.
type FindOptions struct {
	// Timeout per host. A Pixoo that has been idle can take over a
	// second to answer the first request.
	Timeout time.Duration
	// Parallel is how many hosts are asked at once.
	Parallel int
}

// Find asks every target whether it is a Pixoo, a few at a time, and
// returns the ones that answered, sorted by address. Hosts that do not
// answer are skipped silently: on a home network most will not.
func Find(ctx context.Context, targets []netip.AddrPort, o FindOptions) []Found {
	if o.Timeout <= 0 {
		o.Timeout = 2500 * time.Millisecond
	}
	if o.Parallel <= 0 {
		o.Parallel = 64
	}
	slots := make(chan struct{}, o.Parallel)
	var (
		mu    sync.Mutex
		found []Found
		wg    sync.WaitGroup
	)
	for _, t := range targets {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			c, err := New(t.String(), WithRetry(retry.Once)) // hundreds of addresses: ask each once
			if err != nil {
				return
			}
			c.readTimeout = o.Timeout
			// Any host can answer with ReturnCode 0; a Pixoo also names
			// itself, which keeps other things on port 9000 out.
			st, kind, err := c.status(ctx)
			if err != nil || kind != deviceType {
				return
			}
			mu.Lock()
			found = append(found, Found{Addr: t, Status: st})
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.SortFunc(found, func(a, b Found) int { return a.Addr.Compare(b.Addr) })
	return found
}

// Network is an IPv4 network this computer is on, and the hosts on it
// to ask.
type Network struct {
	Prefix netip.Prefix
	Hosts  []netip.Addr
	// Narrowed is true when the network was bigger than a /24 and only
	// the /24 around this computer is listed.
	Narrowed bool
}

// LocalNetworks lists the private IPv4 networks of the interfaces that
// are up, leaving out loopback and point-to-point links (VPNs).
func LocalNetworks() ([]Network, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var addrs []netip.Prefix
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		as, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok {
				if p, ok := prefixOf(n); ok {
					addrs = append(addrs, p)
				}
			}
		}
	}
	return networks(addrs), nil
}

func prefixOf(n *net.IPNet) (netip.Prefix, bool) {
	ip, ok := netip.AddrFromSlice(n.IP)
	if !ok {
		return netip.Prefix{}, false
	}
	bits, _ := n.Mask.Size()
	return netip.PrefixFrom(ip.Unmap(), bits), true
}

// networks turns this computer's addresses (an address with its prefix
// length, such as 192.168.1.20/24) into the networks to scan.
func networks(own []netip.Prefix) []Network {
	var out []Network
	seen := map[netip.Prefix]bool{}
	for _, p := range own {
		ip := p.Addr()
		if !ip.Is4() || !ip.IsPrivate() || p.Bits() > 30 {
			continue
		}
		n := Network{}
		bits := p.Bits()
		if bits < 24 {
			bits, n.Narrowed = 24, true
		}
		n.Prefix = netip.PrefixFrom(ip, bits).Masked()
		if seen[n.Prefix] {
			continue
		}
		seen[n.Prefix] = true
		first := n.Prefix.Addr()
		last := lastAddr(n.Prefix)
		for a := first.Next(); a.IsValid() && a != last; a = a.Next() {
			if a != ip {
				n.Hosts = append(n.Hosts, a)
			}
		}
		out = append(out, n)
	}
	return out
}

// lastAddr is the broadcast address of an IPv4 prefix.
func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := 32 - p.Bits()
	for i := 3; i >= 0 && host > 0; i-- {
		n := min(host, 8)
		b[i] |= byte(1<<n - 1)
		host -= n
	}
	return netip.AddrFrom4(b)
}
