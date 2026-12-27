package cli

import (
	"context"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/hotkey"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/launchd"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/nestfs"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/osascript"
	"github.com/sudeatesoglu/pixmagpie/internal/adapters/pixoo"
	traymac "github.com/sudeatesoglu/pixmagpie/internal/adapters/tray"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/notify"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
	"github.com/sudeatesoglu/pixmagpie/internal/core/tray"
)

// deps is everything commands use that reaches outside the process.
// Commands get it as a value, so tests can swap any part.
type deps struct {
	configPath func() (string, error)
	networks   func() ([]pixoo.Network, error)
	find       func(ctx context.Context, hosts []netip.Addr) []pixoo.Found
	// open returns the device at addr.
	open     func(addr string, o openOpts) (device.Device, error)
	getenv   func(key string) string
	pictures actions.Pictures
	// servicePath is where magpie serve writes its address and token;
	// listen opens its port.
	servicePath func() (string, error)
	listen      func(network, address string) (net.Listener, error)
	// goos is the operating system; agent is magpie serve's launchd
	// agent (macOS); executable is the path of this magpie.
	goos       string
	agent      func() (agent, error)
	executable func() (string, error)
	// home is the user's home folder, for ~ in paths.
	home func() (string, error)
	// hotkeys registers key combinations; mainLoop keeps the main
	// thread for their event loop while work runs (hotkey.Main).
	hotkeys  func(hotkey.Combo, func()) (func() error, error)
	mainLoop func(work func())
	// noSession says that mainLoop found no window server session, so
	// there is no event loop; nil means false.
	noSession func() bool
	// tray puts the menu bar item up (macOS, inside mainLoop's work); the
	// function it returns removes it. Nil means there is none.
	tray func() (tray.Tray, func() error, error)
	// notifier shows a short notice after a hotkey action.
	notifier notify.Notifier
	// nest opens the library of kept artworks. Nil means there is none.
	nest func() (nest.Store, error)
}

// openOpts says how to talk to a device.
type openOpts struct {
	// notice, if set, hears a short message before each retry.
	notice func(msg string)
	// once asks each request one time, for a quick check.
	once bool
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
		open: func(addr string, o openOpts) (device.Device, error) {
			var opts []pixoo.Option
			if o.notice != nil {
				opts = append(opts, pixoo.WithRetryNotice(func(_ string, a retry.Attempt) { o.notice(retryMessage(a)) }))
			}
			if o.once {
				opts = append(opts, pixoo.WithRetry(retry.Once))
			}
			return pixoo.New(addr, opts...)
		},
		getenv:      os.Getenv,
		pictures:    imagefile.Files{},
		servicePath: config.ServicePath,
		listen:      net.Listen,
		goos:        runtime.GOOS,
		agent: func() (agent, error) {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			return launchd.Agent{Home: home, UID: os.Getuid(), Run: launchd.Exec}, nil
		},
		// Not resolved through symlinks: a package manager's link
		// (such as /opt/homebrew/bin/magpie) outlives its upgrades.
		executable: os.Executable,
		home:       os.UserHomeDir,
		hotkeys:    hotkey.Register,
		mainLoop:   hotkey.Main,
		noSession:  hotkey.NoSession,
		tray:       traymac.Start,
		notifier:   realNotifier(runtime.GOOS),
		nest: func() (nest.Store, error) {
			dir, err := nestfs.DefaultDir()
			if err != nil {
				return nil, err
			}
			return &nestfs.Store{Dir: dir}, nil
		},
	}
}

// noticeWindow is how long the same notice is shown only once.
const noticeWindow = 3 * time.Second

// realNotifier is the system's notifier: osascript on macOS, nothing
// elsewhere yet.
func realNotifier(goos string) notify.Notifier {
	if goos != "darwin" {
		return notify.Nop{}
	}
	return notify.NewDedup(osascript.Notifier{}, noticeWindow, time.Now)
}
