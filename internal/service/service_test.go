package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

const (
	addr  = "127.0.0.1:47264"
	token = "s3cret-token"
)

var testActions = []actions.Action{
	{Name: "brightness", Summary: "Set the brightness", Params: []actions.Param{{Name: "level", Help: "0 to 100", Required: true}}},
	{Name: "show", Summary: "Show a picture", Params: []actions.Param{{Name: "file", Help: "a picture", Required: true}, {Name: "fit", Help: "fit"}}},
}

var errOffline = errors.New("the Pixoo did not answer")

// recorder is a Runner that remembers what it was asked to run.
type recorder struct {
	mu   sync.Mutex
	runs []string
	in   actions.Input
	pics actions.Pictures
	err  error
	// hold, if set, keeps a run going until it is closed.
	hold chan struct{}
	// panics makes the next run panic.
	panics bool
	// say are notes each run passes on.
	say []string
	// ended is the context error a held run saw when it ended.
	ended error
}

func (r *recorder) run(ctx context.Context, name string, in actions.Input, pics actions.Pictures, note func(string)) (actions.Result, error) {
	for _, n := range r.say {
		note(n)
	}
	r.mu.Lock()
	r.runs = append(r.runs, name)
	r.in, r.pics = in, pics
	hold, err, boom := r.hold, r.err, r.panics
	r.panics = false
	r.mu.Unlock()
	if boom {
		panic("an action broke")
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
		}
		r.mu.Lock()
		r.ended = ctx.Err()
		r.mu.Unlock()
		if ctx.Err() != nil {
			return actions.Result{}, ctx.Err()
		}
	}
	if err != nil {
		return actions.Result{}, err
	}
	return actions.Result{Text: name + " done.", Values: map[string]any{"name": name}}, nil
}

func newAPI(t *testing.T, r *recorder) http.Handler {
	t.Helper()
	return newAPIUntil(t, r, nil)
}

// newAPIUntil is newAPI for a service whose life ends with lifetime.
func newAPIUntil(t *testing.T, r *recorder, lifetime context.Context) http.Handler {
	t.Helper()
	return Handler(Options{
		Lifetime: lifetime,
		Addr:     addr, Token: token, Version: "v0.2.0-test",
		Actions: testActions, Run: r.run,
		Kind: func(err error) Kind {
			if errors.Is(err, errOffline) {
				return KindUnreachable
			}
			return KindFailed
		},
	})
}

// call sends one request the way a well-behaved client does; change
// lets a test break one rule.
func call(t *testing.T, h http.Handler, method, path string, body any, change func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, "http://"+addr+path, rd)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if change != nil {
		change(req)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func errorKind(t *testing.T, w *httptest.ResponseRecorder) Kind {
	t.Helper()
	var e ErrorReply
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("error body %q: %v", w.Body.String(), err)
	}
	return e.Error.Kind
}

func TestGuard(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*http.Request)
		status int
		kind   Kind
	}{
		{"no token", func(r *http.Request) { r.Header.Del("Authorization") }, 401, KindAuth},
		{"wrong token", func(r *http.Request) { r.Header.Set("Authorization", "Bearer guess") }, 401, KindAuth},
		{"token without Bearer", func(r *http.Request) { r.Header.Set("Authorization", token) }, 401, KindAuth},
		{"another host name", func(r *http.Request) { r.Host = "evil.example:47264" }, 403, KindForbidden},
		{"another port", func(r *http.Request) { r.Host = "127.0.0.1:8080" }, 403, KindForbidden},
		{"from a web page", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403, KindForbidden},
		{"localhost is fine", func(r *http.Request) { r.Host = "localhost:47264" }, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			w := call(t, newAPI(t, rec), "POST", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "60"}}, tc.change)
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body)
			}
			if tc.kind != "" {
				if k := errorKind(t, w); k != tc.kind {
					t.Fatalf("kind %s, want %s", k, tc.kind)
				}
				if len(rec.runs) != 0 {
					t.Fatal("a refused request reached the device")
				}
			}
		})
	}
}

func TestEmptyTokenLetsNobodyIn(t *testing.T) {
	h := Handler(Options{Addr: addr, Actions: testActions, Run: (&recorder{}).run})
	w := call(t, h, "GET", "/v1/status", nil, func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") })
	if w.Code != 401 {
		t.Fatalf("status %d", w.Code)
	}
}

func TestStatusAndList(t *testing.T) {
	h := newAPI(t, &recorder{})
	w := call(t, h, "GET", "/v1/status", nil, nil)
	var st Status
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || w.Code != 200 || st != (Status{Service: "magpie", Version: "v0.2.0-test"}) {
		t.Fatalf("status %d %+v %v", w.Code, st, err)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control %q", got)
	}
	w = call(t, h, "GET", "/v1/actions", nil, nil)
	var list []ActionInfo
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 2 {
		t.Fatalf("list %s %v", w.Body, err)
	}
	show := list[1]
	if !show.Picture || len(show.Params) != 1 || show.Params[0].Name != "fit" {
		t.Fatalf("show = %+v; the file input should be the picture field", show)
	}
}

func TestRun(t *testing.T) {
	rec := &recorder{}
	w := call(t, newAPI(t, rec), "POST", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "60"}}, nil)
	var res RunReply
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != 200 || res.Text != "brightness done." {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if rec.in["level"] != "60" || rec.pics != nil {
		t.Fatalf("ran with %v, %v", rec.in, rec.pics)
	}
}

func TestRunErrors(t *testing.T) {
	rec := &recorder{err: errOffline}
	h := newAPI(t, rec)
	for _, tc := range []struct {
		name, path string
		body       any
		change     func(*http.Request)
		status     int
		kind       Kind
		say        string
	}{
		{"unknown action", "/v1/actions/explode", RunRequest{}, nil, 404, KindUnknown, "no action named"},
		{"not JSON", "/v1/actions/brightness", nil, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
			r.Body = io.NopCloser(strings.NewReader("{"))
		}, 400, KindBadInput, "not valid JSON"},
		{"form post", "/v1/actions/brightness", RunRequest{}, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}, 400, KindBadInput, "application/json"},
		{"unknown field", "/v1/actions/brightness", map[string]any{"inputs": map[string]string{}}, nil, 400, KindBadInput, "unknown field"},
		{"device offline", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "60"}}, nil, 502, KindUnreachable, "did not answer"},
		{"a path to a picture", "/v1/actions/show", RunRequest{Input: actions.Input{"file": "/etc/passwd"}}, nil, 400, KindBadInput, "not a file path"},
		{"no picture", "/v1/actions/show", RunRequest{}, nil, 400, KindBadInput, "needs a picture"},
		{"a picture where none goes", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "1"}, Picture: []byte("x")}, nil, 400, KindBadInput, "does not take a picture"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := call(t, h, "POST", tc.path, tc.body, tc.change)
			var e ErrorReply
			_ = json.Unmarshal(w.Body.Bytes(), &e)
			if w.Code != tc.status || e.Error.Kind != tc.kind || !strings.Contains(e.Error.Message, tc.say) {
				t.Fatalf("status %d, body %s", w.Code, w.Body)
			}
		})
	}
	if strings.Join(rec.runs, " ") != "brightness" {
		t.Fatalf("ran %v; only the offline case should reach the device", rec.runs)
	}
}

func TestRunWithAPicture(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.NRGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	w := call(t, newAPI(t, rec), "POST", "/v1/actions/show", RunRequest{Input: actions.Input{"fit": "true"}, Picture: buf.Bytes()}, nil)
	if w.Code != 200 {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if rec.in["file"] != uploaded || rec.in["fit"] != "true" || rec.pics == nil {
		t.Fatalf("ran with %v, %v", rec.in, rec.pics)
	}
	// Whatever name the action asks for, it gets the uploaded bytes.
	src, err := rec.pics.Load("/etc/passwd", 0)
	if err != nil || src.Still == nil || src.Still.Bounds().Dx() != 4 {
		t.Fatalf("picture %+v, %v", src, err)
	}
}

func TestTooLarge(t *testing.T) {
	rec := &recorder{}
	h := newAPI(t, rec)
	w := call(t, h, "POST", "/v1/actions/show", nil, func(r *http.Request) {
		r.Header.Set("Content-Type", "application/json")
		big := `{"picture":"` + strings.Repeat("A", MaxBody) + `"}`
		r.Body = io.NopCloser(strings.NewReader(big))
	})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "larger than") || len(rec.runs) != 0 {
		t.Fatalf("status %d %.200s", w.Code, w.Body)
	}
}

// send makes one request to a running test server, as a client on this
// computer would.
func send(srv *httptest.Server, method, path, body string) (int, string, error) {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, rd)
	if err != nil {
		return 0, "", err
	}
	req.Host = addr
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.runs)
}

func TestOneActionAtATime(t *testing.T) {
	rec := &recorder{hold: make(chan struct{})}
	srv := httptest.NewServer(newAPI(t, rec))
	defer srv.Close()
	post := func() <-chan int {
		done := make(chan int, 1)
		go func() {
			code, _, _ := send(srv, "POST", "/v1/actions/brightness", `{"input":{"level":"5"}}`)
			done <- code
		}()
		return done
	}
	first := post()
	waitFor(t, func() bool { return rec.count() == 1 })
	second := post()

	// The second waits its turn while the first runs, and status says busy.
	time.Sleep(50 * time.Millisecond)
	if n := rec.count(); n != 1 {
		t.Fatalf("%d actions running at once", n)
	}
	if _, body, err := send(srv, "GET", "/v1/status", ""); err != nil || !strings.Contains(body, `"busy":true`) {
		t.Fatalf("status while running: %s %v", body, err)
	}
	close(rec.hold)
	if a, b := <-first, <-second; a != 200 || b != 200 {
		t.Fatalf("answers %d, %d", a, b)
	}
	if n := rec.count(); n != 2 {
		t.Fatalf("%d runs", n)
	}
}

func TestStoppingStopsTheRunningAction(t *testing.T) {
	rec := &recorder{hold: make(chan struct{})}
	base, stop := context.WithCancel(context.Background())
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = Server(newAPIUntil(t, rec, base), base)
	srv.Start()
	defer srv.Close()

	got := make(chan string, 1)
	go func() {
		_, body, err := send(srv, "POST", "/v1/actions/brightness", `{"input":{"level":"5"}}`)
		if err != nil {
			body = err.Error()
		}
		got <- body
	}()
	waitFor(t, func() bool { return rec.count() == 1 })
	stop()
	select {
	case body := <-got:
		if !strings.Contains(body, "context canceled") {
			t.Fatalf("answer %q", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the action kept running after the service stopped")
	}
}

func TestAPanicFreesTheDevice(t *testing.T) {
	rec := &recorder{panics: true}
	srv := httptest.NewUnstartedServer(newAPI(t, rec))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the panic is expected
	srv.Start()
	defer srv.Close()
	if _, _, err := send(srv, "POST", "/v1/actions/brightness", `{"input":{"level":"5"}}`); err == nil {
		t.Fatal("the panicking run answered")
	}
	done := make(chan int, 1)
	go func() {
		code, _, _ := send(srv, "POST", "/v1/actions/brightness", `{"input":{"level":"5"}}`)
		done <- code
	}()
	select {
	case code := <-done:
		if code != 200 {
			t.Fatalf("next run answered %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the device stayed held after a panic")
	}
	if _, body, _ := send(srv, "GET", "/v1/status", ""); !strings.Contains(body, `"busy":false`) {
		t.Fatalf("status %s", body)
	}
}

func TestAClientLeavingDoesNotStopItsAction(t *testing.T) {
	rec := &recorder{hold: make(chan struct{})}
	srv := httptest.NewServer(newAPIUntil(t, rec, context.Background()))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/actions/brightness", strings.NewReader(`{"input":{"level":"5"}}`))
		req.Host = addr
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	waitFor(t, func() bool { return rec.count() == 1 })
	cancel() // the client hangs up mid-upload
	time.Sleep(100 * time.Millisecond)
	close(rec.hold)
	waitFor(t, func() bool { _, _, err := send(srv, "GET", "/v1/status", ""); return err == nil && !rec.isBusy(srv) })
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.ended != nil {
		t.Fatalf("the action was stopped (%v) when its client left", rec.ended)
	}
}

func (r *recorder) isBusy(srv *httptest.Server) bool {
	_, body, _ := send(srv, "GET", "/v1/status", "")
	return strings.Contains(body, `"busy":true`)
}

func TestNotesAndExitCodesReachTheClient(t *testing.T) {
	rec := &recorder{say: []string{"The GIF has 80 frames; showing the first 60."}}
	h := Handler(Options{Addr: addr, Token: token, Actions: testActions, Run: rec.run,
		Exit: func(error) int { return 2 }})
	w := call(t, h, "POST", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "1"}}, nil)
	var ok RunReply
	if err := json.Unmarshal(w.Body.Bytes(), &ok); err != nil || len(ok.Notes) != 1 || !strings.Contains(ok.Notes[0], "80 frames") {
		t.Fatalf("%s", w.Body)
	}
	rec.err = errOffline
	w = call(t, h, "POST", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "1"}}, nil)
	var e ErrorReply
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error.Exit != 2 || len(e.Notes) != 1 {
		t.Fatalf("%s", w.Body)
	}
}

func TestNotesAreBounded(t *testing.T) {
	rec := &recorder{say: make([]string, maxNotes+10)}
	for i := range rec.say {
		rec.say[i] = "again"
	}
	w := call(t, newAPI(t, rec), "POST", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "1"}}, nil)
	var r RunReply
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || len(r.Notes) != maxNotes {
		t.Fatalf("%d notes, %v", len(r.Notes), err)
	}
}

func TestQuietHeaderSilencesOnlyAPlainStatusRead(t *testing.T) {
	var mu sync.Mutex
	var log []string
	rec := &recorder{}
	h := Handler(Options{
		Addr: addr, Token: token, Version: "v0.2.0-test",
		Actions: append([]actions.Action{{Name: "status", Summary: "Read the status"}}, testActions...),
		Run:     rec.run,
		Log:     func(m string) { mu.Lock(); log = append(log, m); mu.Unlock() },
	})
	quiet := func(r *http.Request) { r.Header.Set(QuietHeader, "1") }
	lines := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(log, "\n") }

	if w := call(t, h, "POST", "/v1/actions/status", RunRequest{}, quiet); w.Code != 200 {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if got := lines(); got != "" {
		t.Fatalf("a quiet status read logged %q", got)
	}
	if w := call(t, h, "POST", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "60"}}, quiet); w.Code != 200 {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if got := lines(); !strings.Contains(got, "brightness: done in") {
		t.Fatalf("a quiet brightness change was kept out of the log: %q", got)
	}
	// A failing action under the header is logged too.
	rec.err = errOffline
	call(t, h, "POST", "/v1/actions/brightness", RunRequest{Input: actions.Input{"level": "10"}}, quiet)
	if got := lines(); strings.Count(got, "brightness:") != 2 {
		t.Fatalf("log %q", got)
	}
}
