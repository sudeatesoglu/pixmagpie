package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

var (
	// ErrNotRunning means nothing listens at the service's address:
	// run the action in-process instead (ADR-0004).
	ErrNotRunning = errors.New("magpie serve is not running")
	// ErrImpostor means something listens at the service's address but
	// cannot prove it is magpie serve; the token is not sent to it.
	ErrImpostor = errors.New("something other than magpie serve answers at its address")
	// ErrBusy means the service is there but did not answer in time,
	// as while it starts; try again, and do not go around it.
	ErrBusy = errors.New("magpie serve did not answer in time")
)

// helloTimeout bounds one GET /v1/hello: a local answer takes
// milliseconds, so a slow one means the service is busy starting.
const helloTimeout = 2 * time.Second

// Error is an error answer from the service.
type Error struct {
	Kind    Kind
	Message string
}

func (e *Error) Error() string { return e.Message }

// Client talks to a running magpie serve.
type Client struct {
	addr, token string
	http        *http.Client
	wait        time.Duration // for one hello
}

// NewClient returns a client for the service at addr (host:port).
func NewClient(addr, token string) *Client {
	return &Client{addr: addr, token: token, wait: helloTimeout, http: &http.Client{
		// Straight to the loopback address: never through a proxy, and
		// never following a redirect somewhere else with the token.
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Hello checks that magpie serve answers at the address and that it
// knows the token, without sending the token.
func (c *Client) Hello(ctx context.Context) error {
	hctx, cancel := context.WithTimeout(ctx, c.wait)
	defer cancel()
	nonce := rand.Text()
	req, err := http.NewRequestWithContext(hctx, http.MethodGet, "http://"+c.addr+helloPath+"?nonce="+url.QueryEscape(nonce), nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return c.transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return ErrBusy
	}
	var h Hello
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&h) != nil {
		return ErrImpostor
	}
	if h.Service != "magpie" || !hmac.Equal([]byte(h.Proof), []byte(Proof(c.token, nonce))) {
		return ErrImpostor
	}
	return nil
}

// transportError sorts a failed request: nothing listening, the
// service too slow, or the caller giving up.
func (c *Client) transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" && !op.Timeout() {
		return ErrNotRunning // refused at once: no one listens
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrBusy
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return ErrBusy
	}
	return fmt.Errorf("talking to magpie serve: %w", err)
}

// Run asks the service to run an action. picture, if not empty, is the
// picture for actions that show one.
func (c *Client) Run(ctx context.Context, name string, in actions.Input, picture []byte) (actions.Result, error) {
	body, err := json.Marshal(RunRequest{Input: in, Picture: picture})
	if err != nil {
		return actions.Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+c.addr+"/v1/actions/"+url.PathEscape(name), bytes.NewReader(body))
	if err != nil {
		return actions.Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return actions.Result{}, c.transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return actions.Result{}, c.transportError(ctx, err)
	}
	if resp.StatusCode != http.StatusOK {
		var e ErrorReply
		if json.Unmarshal(data, &e) != nil || e.Error.Message == "" {
			return actions.Result{}, &Error{Kind: KindFailed, Message: fmt.Sprintf("magpie serve answered HTTP %d", resp.StatusCode)}
		}
		return actions.Result{}, &Error{Kind: e.Error.Kind, Message: e.Error.Message}
	}
	var r RunReply
	if err := json.Unmarshal(data, &r); err != nil {
		return actions.Result{}, fmt.Errorf("magpie serve's answer is not valid JSON: %w", err)
	}
	return actions.Result{Text: r.Text, Values: r.Values}, nil
}
