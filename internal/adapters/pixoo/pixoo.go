// Package pixoo talks to a Divoom Pixoo over its local HTTP API.
//
// This is the newer API (Pixoo-64 on recent firmware): POST
// http://<ip>:9000/divoom_api with a JSON body whose first key is
// "Command", and every reply carries ReturnCode (0 means done). The
// timings below were measured on a real Pixoo-64 (issue #1).
package pixoo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
)

const (
	// DefaultPort is where the newer API listens.
	DefaultPort = "9000"
	// Size is the screen width and height in pixels.
	Size = 64
	// MaxFrames is the longest animation Show sends. 60 frames were
	// checked on a real device; each takes about FrameUploadTime.
	MaxFrames = 60
	// FrameUploadTime is about how long the device takes to accept one
	// frame. It shows a loading screen until the last one arrives.
	FrameUploadTime = 1500 * time.Millisecond

	defaultReadTimeout  = 5 * time.Second
	defaultFrameTimeout = 10 * time.Second
	maxReply            = 64 << 10
)

// Client is a device.Device for one Pixoo.
type Client struct {
	url          string
	http         *http.Client
	readTimeout  time.Duration
	frameTimeout time.Duration

	// retry says how hard each request is tried (ADR-0006); notice
	// hears about each retry so a person waiting is told.
	retry  retry.Policy
	notice func(command string, a retry.Attempt)
	clock  retry.Clock

	// mu lets one request through at a time. The device handles
	// requests one by one, and another command arriving in the middle
	// of an upload would break the animation.
	mu sync.Mutex
}

// Client must satisfy the port; the compiler checks this line.
var _ device.Device = (*Client)(nil)

// Option changes how a Client works; pass them to New.
type Option func(*Client)

// WithRetry sets how hard each request is tried. The default is
// retry.Default; discovery uses retry.Once.
func WithRetry(p retry.Policy) Option {
	return func(c *Client) { c.retry = p }
}

// WithRetryNotice calls fn before each retry, for example to tell a
// person that the device did not answer and magpie is trying again.
func WithRetryNotice(fn func(command string, a retry.Attempt)) Option {
	return func(c *Client) { c.notice = fn }
}

// New returns a client for the Pixoo at addr: an IP address or host
// name, with an optional :port (default 9000). It sends nothing yet.
// transport opens a new connection for every request. The Pixoo drops
// idle connections without telling, so one kept for reuse (as Go does
// by default) makes a long-running magpie serve wait for a dead one.
// The device is on the local network, so no proxy either.
var transport = &http.Transport{
	Proxy:             nil,
	DisableKeepAlives: true,
}

func New(addr string, opts ...Option) (*Client, error) {
	host, err := hostPort(addr)
	if err != nil {
		return nil, err
	}
	c := &Client{
		url: "http://" + host + "/divoom_api",
		http: &http.Client{
			// The device never redirects; do not let another host on
			// the network send our requests somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     transport,
		},
		readTimeout:  defaultReadTimeout,
		frameTimeout: defaultFrameTimeout,
		retry:        retry.Default,
		clock:        retry.RealClock{},
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

func hostPort(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	bad := func() (string, error) {
		return "", fmt.Errorf("device address %q: give an IP address or host name, optionally with :port", addr)
	}
	if addr == "" || strings.ContainsAny(addr, "/?#@ ") {
		return bad()
	}
	if host, port, err := net.SplitHostPort(addr); err == nil {
		if n, err := strconv.Atoi(port); host == "" || err != nil || n < 1 || n > 65535 {
			return bad()
		}
		return addr, nil
	}
	// No port. A bare IPv6 address has colons of its own.
	if ip := net.ParseIP(addr); ip != nil || !strings.Contains(addr, ":") {
		return net.JoinHostPort(addr, DefaultPort), nil
	}
	return bad()
}

// Status reads the channel and the brightness.
func (c *Client) Status(ctx context.Context) (device.Status, error) {
	st, _, err := c.status(ctx)
	return st, err
}

// status is Status plus the DeviceType the device names itself with.
func (c *Client) status(ctx context.Context) (device.Status, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx, err := c.try(ctx, c.readTimeout, "Channel/GetIndex", nil)
	if err != nil {
		return device.Status{}, "", err
	}
	clock, err := c.try(ctx, c.readTimeout, "Channel/GetClockInfo", nil)
	if err != nil {
		return device.Status{}, "", err
	}
	if idx.SelectIndex == nil || clock.Brightness == nil {
		return device.Status{}, "", errors.New("the device's status reply is missing the channel or the brightness")
	}
	st := device.Status{Channel: device.Channel(*idx.SelectIndex), Brightness: *clock.Brightness}
	if idx.DeviceID != nil {
		st.ID = strconv.FormatInt(*idx.DeviceID, 10)
	}
	return st, idx.DeviceType, nil
}

// SetBrightness sets the screen brightness, 0 to 100.
func (c *Client) SetBrightness(ctx context.Context, percent int) error {
	if percent < 0 || percent > 100 {
		return fmt.Errorf("brightness %d is outside 0..100", percent)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.try(ctx, c.readTimeout, "Channel/SetBrightness", map[string]any{"Brightness": percent})
	return err
}

// SetChannel switches to one of the device's own screens.
func (c *Client) SetChannel(ctx context.Context, ch device.Channel) error {
	if ch < device.Clock || ch > device.Custom {
		return fmt.Errorf("unknown %s", ch)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.try(ctx, c.readTimeout, "Channel/SetIndex", map[string]any{"SelectIndex": int(ch)})
	return err
}

// PlayCloud makes the device download and play a cloud artwork itself.
// It answers at once; there is no loading screen of ours.
func (c *Client) PlayCloud(ctx context.Context, fileID string) error {
	fileID = strings.TrimSpace(fileID)
	if fileID == "" {
		return errors.New("no artwork file id")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.try(ctx, c.readTimeout, "Draw/SendRemote", map[string]any{"FileId": fileID})
	return err
}

// Show uploads frames made on the computer, one request per frame.
// Cancelling ctx stops between frames. Progress is called with the
// device locked: it must not call c.
func (c *Client) Show(ctx context.Context, a device.Animation) error {
	if err := checkAnimation(a); err != nil {
		return err
	}
	speed := a.Speed.Milliseconds()
	if speed <= 0 {
		speed = 100
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// The device counts animation ids from 1 again after a reset, and
	// runs out of room if ids keep growing; every upload starts fresh.
	if _, err := c.try(ctx, c.readTimeout, "Draw/ResetHttpGifId", nil); err != nil {
		return err
	}
	const id = 1

	n := len(a.Frames)
	for i, f := range a.Frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := c.try(ctx, c.frameTimeout, "Draw/SendHttpGif", map[string]any{
			"PicNum":    n,
			"PicWidth":  Size,
			"PicOffset": i,
			"PicID":     id,
			"PicSpeed":  speed,
			"PicData":   base64.StdEncoding.EncodeToString(rgb(f)),
		})
		if err != nil {
			return fmt.Errorf("frame %d of %d: %w", i+1, n, err)
		}
		if a.Progress != nil {
			a.Progress(i+1, n)
		}
	}
	return nil
}

func checkAnimation(a device.Animation) error {
	switch n := len(a.Frames); {
	case n == 0:
		return errors.New("nothing to show: no frames")
	case n > MaxFrames:
		return fmt.Errorf("%d frames is more than the %d the device takes", n, MaxFrames)
	}
	for i, f := range a.Frames {
		if f == nil {
			return fmt.Errorf("frame %d is missing", i+1)
		}
		if b := f.Bounds(); b.Dx() != Size || b.Dy() != Size {
			return fmt.Errorf("frame %d is %dx%d; the Pixoo-64 needs %dx%d", i+1, b.Dx(), b.Dy(), Size, Size)
		}
	}
	return nil
}

// rgb returns the pixels row by row as R, G, B bytes, which is what
// the device expects; alpha is dropped.
func rgb(img *image.RGBA) []byte {
	b := img.Bounds()
	out := make([]byte, 0, b.Dx()*b.Dy()*3)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[img.PixOffset(b.Min.X, y):]
		for x := range b.Dx() {
			out = append(out, row[x*4], row[x*4+1], row[x*4+2])
		}
	}
	return out
}

// reply holds the fields we read from any answer; others are ignored.
type reply struct {
	ReturnCode    *int   `json:"ReturnCode"`
	ReturnMessage string `json:"ReturnMessage"`
	DeviceType    string `json:"DeviceType"`
	DeviceID      *int64 `json:"DeviceId"`
	SelectIndex   *int   `json:"SelectIndex"`
	Brightness    *int   `json:"Brightness"`
}

// try sends one command, again when it fails for a reason that passes:
// no answer, a dropped connection or a server error. The device's own
// refusal is final. The caller holds c.mu.
func (c *Client) try(ctx context.Context, timeout time.Duration, command string, fields map[string]any) (reply, error) {
	var r reply
	o := retry.Options{Clock: c.clock, Retryable: passing}
	if c.notice != nil {
		o.OnRetry = func(a retry.Attempt) { c.notice(command, a) }
	}
	err := retry.Do(ctx, c.retry, o, func(ctx context.Context) error {
		var err error
		r, err = c.do(ctx, timeout, command, fields)
		return err
	})
	return r, err
}

// passing reports whether err may go away if the request is sent again.
func passing(err error) bool {
	var h *httpError
	return errors.Is(err, device.ErrUnreachable) || (errors.As(err, &h) && h.code >= 500)
}

// httpError is an answer other than 200 OK.
type httpError struct {
	command string
	code    int
}

func (e *httpError) Error() string {
	return fmt.Sprintf("%s: the device answered HTTP %d", e.command, e.code)
}

// do sends one command once. The caller holds c.mu.
func (c *Client) do(parent context.Context, timeout time.Duration, command string, fields map[string]any) (reply, error) {
	body, err := encode(command, fields)
	if err != nil {
		return reply{}, err
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return reply{}, c.networkError(parent, command, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return reply{}, c.networkError(parent, command, err)
	}
	if resp.StatusCode != http.StatusOK {
		return reply{}, &httpError{command: command, code: resp.StatusCode}
	}

	var r reply
	if err := json.Unmarshal(raw, &r); err != nil || r.ReturnCode == nil {
		// The raw reply holds the device's id; keep it out of messages
		// that people paste into bug reports.
		return reply{}, fmt.Errorf("%s: unexpected reply from the device (%d bytes)", command, len(raw))
	}
	if *r.ReturnCode != 0 {
		return reply{}, &device.Error{Command: command, Code: *r.ReturnCode, Message: r.ReturnMessage}
	}
	return r, nil
}

// networkError explains a failed request without the device's address
// (net/http puts the URL in its errors), so the message is safe to paste
// into a public bug report.
func (c *Client) networkError(parent context.Context, command string, err error) error {
	if perr := parent.Err(); perr != nil {
		return perr // the caller gave up; not the device's fault
	}
	reason := "network error"
	var op *net.OpError
	var te interface{ Timeout() bool }
	switch {
	case errors.As(err, &te) && te.Timeout(), errors.Is(err, context.DeadlineExceeded):
		reason = "no answer in time"
	case errors.As(err, &op) && op.Err != nil:
		reason = op.Err.Error() // such as "connect: connection refused"
	}
	return fmt.Errorf("%s: %w (%s)", command, device.ErrUnreachable, reason)
}

// encode writes {"Command": ..., <fields>}. The device reads Command
// only when it is the first key, and encoding a map sorts the keys, so
// Command is written by hand in front.
func encode(command string, fields map[string]any) ([]byte, error) {
	cmd, err := json.Marshal(command)
	if err != nil {
		return nil, err
	}
	buf := append([]byte(`{"Command":`), cmd...)
	if len(fields) == 0 {
		return append(buf, '}'), nil
	}
	rest, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	buf = append(buf, ',')
	return append(buf, rest[1:]...), nil // rest without its opening brace
}
