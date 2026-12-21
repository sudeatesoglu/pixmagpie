package cli

import (
	"context"
	"net/netip"
	"os"
	"strconv"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/pixoo"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
)

// deps is everything commands use that reaches outside the process.
// Commands get it as a value, so tests can swap any part.
type deps struct {
	configPath func() (string, error)
	networks   func() ([]pixoo.Network, error)
	find       func(ctx context.Context, hosts []netip.Addr) []pixoo.Found
	open       func(addr string) (device.Device, error)
	getenv     func(key string) string
	pictures   actions.Pictures
}

func realDeps() deps {
	return deps{
		configPath: config.DefaultPath,
		networks:   pixoo.LocalNetworks,
		find: func(ctx context.Context, hosts []netip.Addr) []pixoo.Found {
			port, _ := strconv.Atoi(pixoo.DefaultPort)
			targets := make([]netip.AddrPort, len(hosts))
			for i, h := range hosts {
				targets[i] = netip.AddrPortFrom(h, uint16(port))
			}
			return pixoo.Find(ctx, targets, pixoo.FindOptions{})
		},
		open:     func(addr string) (device.Device, error) { return pixoo.New(addr) },
		getenv:   os.Getenv,
		pictures: imagefile.Files{},
	}
}
