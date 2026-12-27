package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
	"github.com/sudeatesoglu/pixmagpie/internal/core/converter"
	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
	"github.com/sudeatesoglu/pixmagpie/internal/version"
)

// DefaultServicePort is where magpie serve listens unless told
// otherwise. A fixed port lets a second magpie serve notice the first.
const DefaultServicePort = 47264

func newServeCmd(s Streams, d deps, g *globals) *cobra.Command {
	var port int
	var agent bool
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the service that talks to the Pixoo for every other part of magpie",
		Long: "Runs in the foreground until Ctrl-C. Other programs on this computer\n" +
			"(magpie's own commands, hotkeys, the menu bar) send it actions over a\n" +
			"local API on 127.0.0.1. Every request needs the token in magpie's\n" +
			"service file, which only you can read.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if port < 0 || port > 65535 {
				return usageError(fmt.Sprintf("--port %d is not a port (0 to 65535)", port))
			}
			// On macOS the main thread is kept for the hotkeys' event
			// loop; the service itself runs beside it.
			var err error
			d.mainLoop(func() { err = serve(cmd.Context(), s, d, *g, port) })
			if agent && errors.Is(err, errPortTaken) {
				// Started by launchd: a port someone else holds will not
				// free itself, so end without an error and launchd does
				// not start us again until the next login.
				fmt.Fprintf(s.Err, "magpie: %v\nNot trying again until the next login (or 'magpie service install').\n", err)
				return nil
			}
			return err
		},
	}
	cmd.Flags().IntVar(&port, "port", DefaultServicePort, "the port on 127.0.0.1 to listen on (0 picks a free one)")
	cmd.Flags().BoolVar(&agent, "agent", false, "started by 'magpie service install'")
	_ = cmd.Flags().MarkHidden("agent")
	return cmd
}

// errPortTaken means another program holds the service's port.
var errPortTaken = errors.New("the port is in use")

func serve(ctx context.Context, s Streams, d deps, g globals, port int) error {
	g.direct = true // the service is the one that talks to the device
	path, err := d.servicePath()
	if err != nil {
		return err
	}
	svc, err := config.LoadService(path)
	if errors.Is(err, config.ErrInvalid) {
		fmt.Fprintf(s.Err, "Warning: %v; writing a new one.\n", err)
		svc = config.Service{}
	} else if err != nil {
		return err
	}
	if svc.Token == "" {
		svc.Token = rand.Text() // 128 random bits; kept across restarts
	}

	ln, err := d.listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			err = errPortTaken
		}
		return fmt.Errorf("cannot listen on 127.0.0.1:%d (%w).\n"+
			"Is magpie serve already running? To use another port: magpie serve --port <n>", port, err)
	}
	defer func() { _ = ln.Close() }()
	svc.Addr = ln.Addr().String()
	if err := config.SaveService(path, svc); err != nil {
		return err
	}

	logf := func(msg string) { fmt.Fprintf(s.Err, "%s %s\n", time.Now().Format("15:04:05"), msg) }
	seen := newServeNote()
	h := service.Handler(service.Options{
		Addr:    svc.Addr,
		Token:   svc.Token,
		Version: version.Get().Version,
		Actions: registry.List(),
		Run: func(ctx context.Context, name string, in actions.Input, pictures actions.Pictures, note func(string)) (actions.Result, error) {
			// What the action says (warnings, retries, a Pixoo that moved)
			// goes to the log here and back to the client.
			quiet := service.Quiet(ctx)
			lw := &lineWriter{line: func(l string) {
				if !quiet {
					logf(name + ": " + l)
				}
				note(l)
			}}
			defer lw.flush()
			res, _, err := runAction(ctx, Streams{Out: io.Discard, Err: lw}, d, g, name, in, runOpts{timeout: actionTimeout(name), pictures: pictures})
			seen.record(name, err)
			return res, err
		},
		Kind:     errorKind,
		Exit:     exitOf,
		Log:      logf,
		Lifetime: ctx,
	})
	srv := service.Server(h, ctx)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	fmt.Fprintf(s.Out, "magpie is serving on %s; press Ctrl-C to stop.\n", svc.Addr)
	if d.noSession != nil && d.noSession() {
		// One line for everything that needs the window server; the
		// hotkeys and the tray stay quiet about it (see startTray).
		logf("no window server session: hotkeys and the menu bar icon are off")
	}
	var paused atomic.Bool
	hkCtx, stopHotkeys := context.WithCancel(ctx)
	hotkeysDone := make(chan struct{})
	go func() {
		defer close(hotkeysDone)
		watchHotkeys(hkCtx, d, logf, &paused)
	}()
	defer func() { // unregistered before serve returns, however it ends
		stopHotkeys()
		<-hotkeysDone
	}()
	// Started after the hotkeys and deferred after them, so it is removed
	// first, and in every case before serve returns and so before the
	// work inside deps.mainLoop does: the main thread must still be
	// there to take its last menu change.
	defer startTray(ctx, d, logf, &paused, seen)()

	select {
	case err := <-done:
		return err // the listener failed; Serve never returns nil
	case <-ctx.Done():
	}
	// Ctrl-C has already cancelled the running action; give it a moment
	// to answer its client, then close whatever is left.
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(stopCtx); err != nil {
		_ = srv.Close()
	}
	if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	fmt.Fprintln(s.Out, "Stopped.")
	return nil
}

// lineWriter hands each complete line written to it to line.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	line func(string)
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		if s := strings.TrimSpace(string(l.buf[:i])); s != "" {
			l.line(s)
		}
		l.buf = l.buf[i+1:]
	}
}

// flush hands on a last line that did not end with a newline.
func (l *lineWriter) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := strings.TrimSpace(string(l.buf)); s != "" {
		l.line(s)
	}
	l.buf = nil
}

// errorKind sorts an action's error for API clients.
func errorKind(err error) service.Kind {
	var ce *Error
	var refused *device.Error
	switch {
	case errors.As(err, &ce) && ce.Setup:
		return service.KindSetup
	case errors.As(err, &ce) && ce.Code == exitcode.Usage, errors.Is(err, converter.ErrTooLarge):
		return service.KindBadInput
	case errors.Is(err, device.ErrUnreachable):
		return service.KindUnreachable
	case errors.As(err, &refused):
		return service.KindRefused
	default:
		return service.KindFailed
	}
}
