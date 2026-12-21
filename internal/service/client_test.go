package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

// realService runs the API on a loopback port and returns a client
// that knows its token.
func realService(t *testing.T, rec *recorder) *Client {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := Handler(Options{Addr: ln.Addr().String(), Token: token, Actions: testActions, Run: rec.run,
		Kind: func(err error) Kind {
			if errors.Is(err, errOffline) {
				return KindUnreachable
			}
			return KindFailed
		}})
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return NewClient(ln.Addr().String(), token)
}

func TestClientTalksToTheRealService(t *testing.T) {
	rec := &recorder{}
	c := realService(t, rec)
	if err := c.Hello(context.Background()); err != nil {
		t.Fatal(err)
	}
	res, err := c.Run(context.Background(), "brightness", actions.Input{"level": "60"}, nil)
	if err != nil || res.Text != "brightness done." || res.Values["name"] != "brightness" {
		t.Fatalf("%+v, %v", res, err)
	}
	rec.err = errOffline
	_, err = c.Run(context.Background(), "brightness", actions.Input{"level": "60"}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindUnreachable || e.Message != errOffline.Error() {
		t.Fatalf("err = %#v", err)
	}
}

// testNonce is a nonce as a client would send one.
var testNonce = strings.Repeat("n", 20)

func TestHelloNeedsNoTokenButHidesIt(t *testing.T) {
	h := newAPI(t, &recorder{})
	w := call(t, h, "GET", "/v1/hello?nonce="+testNonce, nil, func(r *http.Request) { r.Header.Del("Authorization") })
	if w.Code != 200 || strings.Contains(w.Body.String(), token) || !strings.Contains(w.Body.String(), Proof(token, testNonce)) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, nonce := range []string{"", "short", "has spaces in it ok", strings.Repeat("a", 129)} {
		if w := call(t, h, "GET", "/v1/hello?nonce="+strings.ReplaceAll(nonce, " ", "%20"), nil, nil); w.Code != 400 {
			t.Errorf("nonce %q: %d", nonce, w.Code)
		}
	}
	// Still only for this computer's own address, and never for web pages.
	if w := call(t, h, "GET", "/v1/hello?nonce="+testNonce, nil, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); w.Code != 403 {
		t.Fatalf("from a web page: %d", w.Code)
	}
}

func TestClientWillNotTellAnImpostorTheToken(t *testing.T) {
	var sawToken atomic.Bool
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawToken.Store(true)
		}
		_, _ = w.Write([]byte(`{"service":"magpie","proof":"0000"}`))
	}))
	defer impostor.Close()
	c := NewClient(strings.TrimPrefix(impostor.URL, "http://"), token)
	if err := c.Hello(context.Background()); !errors.Is(err, ErrImpostor) {
		t.Fatalf("err = %v", err)
	}
	if sawToken.Load() {
		t.Fatal("the token was sent before the service proved itself")
	}
}

func TestClientSortsMissingAndSlowServices(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	if err := NewClient(closed, token).Hello(context.Background()); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("nothing listening: %v", err)
	}

	stop := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }))
	defer slow.Close()
	defer close(stop)
	c := NewClient(strings.TrimPrefix(slow.URL, "http://"), token)
	c.wait = 50 * time.Millisecond
	if err := c.Hello(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("slow: %v", err)
	}

	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer busy.Close()
	if err := NewClient(strings.TrimPrefix(busy.URL, "http://"), token).Hello(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("503: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Hello(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestClientOddAnswers(t *testing.T) {
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/teapot") {
			w.WriteHeader(418)
			return
		}
		_, _ = w.Write([]byte("not json"))
	}))
	defer odd.Close()
	c := NewClient(strings.TrimPrefix(odd.URL, "http://"), token)
	var e *Error
	if _, err := c.Run(context.Background(), "teapot", nil, nil); !errors.As(err, &e) || e.Message != "magpie serve answered HTTP 418" {
		t.Fatalf("err = %v", err)
	}
	if _, err := c.Run(context.Background(), "brightness", nil, nil); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("err = %v", err)
	}
	if err := c.Hello(context.Background()); !errors.Is(err, ErrImpostor) {
		t.Fatalf("hello = %v", err)
	}
}

func TestHelloKnowsAnOlderServiceAndNonHTTPListeners(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":{"kind":"unauthorized","message":"missing or wrong token"}}`))
	}))
	defer old.Close()
	if err := NewClient(strings.TrimPrefix(old.URL, "http://"), token).Hello(context.Background()); !errors.Is(err, ErrTooOld) {
		t.Fatalf("older service: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close() // takes the connection, says nothing
		}
	}()
	if err := NewClient(ln.Addr().String(), token).Hello(context.Background()); !errors.Is(err, ErrImpostor) {
		t.Fatalf("non-HTTP listener: %v", err)
	}
}
