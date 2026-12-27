// Package service is the local API of magpie serve: the one program
// that talks to the Pixoo (ADR-0002). Other programs on this computer
// (the CLI, hotkeys, the menu bar, later the web panel) send it actions
// over HTTP on the loopback address.
//
// The API is a security boundary. Every request must
//   - come to the loopback address under its own host name, which keeps
//     web pages that rebind a domain to 127.0.0.1 out;
//   - carry the token from the service file, which only this user can
//     read (except GET /v1/hello, which proves to a client that it is
//     talking to the real service before the client sends the token);
//   - come from no web page at all (requests with an Origin header are
//     refused; the web panel will get its own way in);
//   - send JSON, and never a file path: pictures travel as bytes.
package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/imagefile"
	"github.com/sudeatesoglu/pixmagpie/internal/core/actions"
)

// MaxBody bounds a request: a picture of imagefile.MaxFileSize grows
// by a third as base64, plus room for the rest of the JSON.
const MaxBody = imagefile.MaxFileSize*4/3 + 1<<20

// Runner runs one action against the device. pictures, when not nil,
// is where the action reads its picture from instead of the disk. note
// passes a line for the client to show, such as a warning.
type Runner func(ctx context.Context, name string, in actions.Input, pictures actions.Pictures, note func(string)) (actions.Result, error)

// QuietHeader marks a request that must leave no log line. It is for
// magpie serve's own periodic status read, which would fill the log. The
// service honours it only for the action "status" with no input; on any
// other action it is ignored and the run is logged as usual.
const QuietHeader = "X-Magpie-Quiet"

type quietKey struct{}

// Quiet reports whether ctx, passed to a Runner, belongs to a quiet
// request, whose action should log nothing.
func Quiet(ctx context.Context) bool {
	q, _ := ctx.Value(quietKey{}).(bool)
	return q
}

// Options configure the API.
type Options struct {
	// Addr is the address the service listens on, such as
	// 127.0.0.1:47264; requests must name it as their host.
	Addr string
	// Token is the secret every request must send.
	Token string
	// Version is reported by GET /v1/status.
	Version string
	// Actions are the actions clients may run; Run runs them.
	Actions []actions.Action
	Run     Runner
	// Kind sorts an error from Run into one of the API's error kinds;
	// nil means every error is KindFailed.
	Kind func(error) Kind
	// Exit, if set, gives the exit code a command line program should
	// end with for an error from Run, so magpie's commands end the same
	// way with or without the service.
	Exit func(error) int
	// Log, if set, hears one line per action run.
	Log func(msg string)
	// Lifetime ends when the service stops. An action, once it has the
	// device, runs until it is done or Lifetime ends, even if its client
	// goes away: an upload cut short leaves the Pixoo on its loading
	// screen. Nil means it never ends.
	Lifetime context.Context
}

// Kind names a class of error in API replies, so clients can act on
// it without reading the message.
type Kind string

const (
	KindBadInput    Kind = "bad_input"    // fix the request; 400
	KindUnknown     Kind = "unknown"      // no such action; 404
	KindUnreachable Kind = "unreachable"  // the Pixoo did not answer; 502
	KindRefused     Kind = "refused"      // the Pixoo said no; 502
	KindFailed      Kind = "failed"       // anything else; 500
	KindAuth        Kind = "unauthorized" // missing or wrong token; 401
	KindForbidden   Kind = "forbidden"    // wrong host or a web page; 403
	KindSetup       Kind = "setup"        // magpie has no usable Pixoo address; 409
)

func (k Kind) status() int {
	switch k {
	case KindBadInput:
		return http.StatusBadRequest
	case KindUnknown:
		return http.StatusNotFound
	case KindUnreachable, KindRefused:
		return http.StatusBadGateway
	case KindAuth:
		return http.StatusUnauthorized
	case KindForbidden:
		return http.StatusForbidden
	case KindSetup:
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// ActionInfo describes an action in GET /v1/actions.
type ActionInfo struct {
	Name    string      `json:"name"`
	Summary string      `json:"summary"`
	Params  []ParamInfo `json:"params"`
	// Picture is true when the action takes a picture, sent in the
	// request's picture field.
	Picture bool `json:"picture,omitempty"`
}

// ParamInfo describes one input of an action.
type ParamInfo struct {
	Name     string `json:"name"`
	Help     string `json:"help"`
	Required bool   `json:"required,omitempty"`
}

// RunRequest is the body of POST /v1/actions/{name}.
type RunRequest struct {
	Input actions.Input `json:"input,omitempty"`
	// Picture is the picture's bytes (base64 in the JSON) for actions
	// that show one.
	Picture []byte `json:"picture,omitempty"`
}

// RunReply is a successful answer to POST /v1/actions/{name}.
type RunReply struct {
	Text   string         `json:"text"`
	Values map[string]any `json:"values,omitempty"`
	// Notes are lines the action had for the person waiting, such as a
	// warning that a GIF was cut short.
	Notes []string `json:"notes,omitempty"`
}

// Status is the answer to GET /v1/status.
type Status struct {
	Service string `json:"service"` // always "magpie"
	Version string `json:"version"`
	// Busy is true while an action runs; others wait their turn.
	Busy bool `json:"busy"`
}

// ErrorReply is the body of every error answer.
type ErrorReply struct {
	Error struct {
		Kind    Kind   `json:"kind"`
		Message string `json:"message"`
		// Exit is the exit code for a command line program; 0 if the
		// service has none to suggest.
		Exit int `json:"exit,omitempty"`
	} `json:"error"`
	Notes []string `json:"notes,omitempty"`
}

// pictureParam is the input that names a picture file in the CLI; over
// the API the picture comes as bytes instead.
const pictureParam = "file"

// uploaded is what pictureParam is set to for an action run over the
// API, so the action's own check (a file is required) still passes.
const uploaded = "uploaded picture"

type api struct {
	o     Options
	byKey map[string]actions.Action
	// turn lets one action at a time talk to the device: a channel
	// with room for one, used as a lock that a waiting request can give
	// up on when its client goes away.
	turn chan struct{}
	busy atomic.Bool
}

// Handler returns the local API.
func Handler(o Options) http.Handler {
	a := &api{o: o, byKey: map[string]actions.Action{}, turn: make(chan struct{}, 1)}
	for _, act := range o.Actions {
		a.byKey[act.Name] = act
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/hello", a.hello)
	mux.HandleFunc("GET /v1/status", a.status)
	mux.HandleFunc("GET /v1/actions", a.list)
	mux.HandleFunc("POST /v1/actions/{name}", a.run)
	return a.guard(mux)
}

// guard applies the security rules in the package comment before any
// route runs.
func (a *api) guard(next http.Handler) http.Handler {
	_, port, _ := net.SplitHostPort(a.o.Addr)
	hosts := map[string]bool{a.o.Addr: true, "localhost:" + port: true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !hosts[r.Host]:
			fail(w, KindForbidden, "requests must be addressed to "+a.o.Addr)
		case r.Header.Get("Origin") != "":
			fail(w, KindForbidden, "web pages cannot use this API")
		case r.Method == http.MethodGet && r.URL.Path == helloPath:
			next.ServeHTTP(w, r) // answers with a proof, not with anything secret
		case !a.authorized(r):
			fail(w, KindAuth, "missing or wrong token; it is in magpie's service file")
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func (a *api) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	// Compare in constant time, so the answer's timing does not tell
	// how much of a guess was right.
	return ok && a.o.Token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(a.o.Token)) == 1
}

// maxNotes bounds the notes one reply carries.
const maxNotes = 50

// helloPath is the one route that needs no token.
const helloPath = "/v1/hello"

// Hello is the answer to GET /v1/hello?nonce=...
type Hello struct {
	Service string `json:"service"` // always "magpie"
	// Proof shows the service knows the token: see Proof.
	Proof string `json:"proof"`
}

// Proof is what the real service answers to a client's nonce: an HMAC
// of the nonce keyed with the token. Only a holder of the token can
// compute it, and it tells nothing about the token, so a client can
// check the service before it sends the token. Another program that
// took the port while magpie serve was stopped cannot answer it.
func Proof(token, nonce string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("magpie hello " + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *api) hello(w http.ResponseWriter, r *http.Request) {
	nonce := r.URL.Query().Get("nonce")
	if len(nonce) < 16 || len(nonce) > 128 || strings.Trim(nonce, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789") != "" {
		fail(w, KindBadInput, "nonce must be 16 to 128 letters and digits")
		return
	}
	reply(w, http.StatusOK, Hello{Service: "magpie", Proof: Proof(a.o.Token, nonce)})
}

func (a *api) status(w http.ResponseWriter, _ *http.Request) {
	reply(w, http.StatusOK, Status{Service: "magpie", Version: a.o.Version, Busy: a.busy.Load()})
}

func (a *api) list(w http.ResponseWriter, _ *http.Request) {
	out := make([]ActionInfo, 0, len(a.o.Actions))
	for _, act := range a.o.Actions {
		info := ActionInfo{Name: act.Name, Summary: act.Summary, Params: []ParamInfo{}}
		for _, p := range act.Params {
			if p.Name == pictureParam {
				info.Picture = true
				continue
			}
			info.Params = append(info.Params, ParamInfo{Name: p.Name, Help: p.Help, Required: p.Required})
		}
		out = append(out, info)
	}
	reply(w, http.StatusOK, out)
}

func (a *api) run(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	act, ok := a.byKey[name]
	if !ok {
		fail(w, KindUnknown, fmt.Sprintf("no action named %q; GET /v1/actions lists them", name))
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		fail(w, KindBadInput, "send the request as application/json")
		return
	}
	var req RunRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, KindBadInput, fmt.Sprintf("the request is larger than %d MiB", MaxBody>>20))
			return
		}
		fail(w, KindBadInput, "the request is not valid JSON: "+err.Error())
		return
	}
	in, pictures, msg := a.prepare(act, req)
	if msg != "" {
		fail(w, KindBadInput, msg)
		return
	}

	// A quiet request (magpie serve's own status probe) still waits its
	// turn like any other, but adds no log line; Runner sees it as
	// Quiet(ctx). Only a plain status read can be quiet: the log is the
	// record of what changed the Pixoo, so the header means nothing on
	// any other action.
	ctx := r.Context()
	quiet := r.Header.Get(QuietHeader) == "1" && name == "status" && len(in) == 0
	if quiet {
		ctx = context.WithValue(ctx, quietKey{}, true)
	}
	res, ran, err := a.runAlone(ctx, name, in, pictures)
	if !ran {
		return // the client gave up while waiting its turn
	}

	if err != nil {
		kind := KindFailed
		if a.o.Kind != nil {
			kind = a.o.Kind(err)
		}
		if !quiet {
			a.log("%s: %s after %s", name, kind, res.took)
		}
		var e ErrorReply
		e.Error.Kind, e.Error.Message, e.Notes = kind, err.Error(), res.notes
		if a.o.Exit != nil {
			e.Error.Exit = a.o.Exit(err)
		}
		reply(w, kind.status(), e)
		return
	}
	if !quiet {
		a.log("%s: done in %s", name, res.took)
	}
	reply(w, http.StatusOK, RunReply{Text: res.Text, Values: res.Values, Notes: res.notes})
}

// timed is an action's result and how long it took.
type timed struct {
	actions.Result
	took  time.Duration
	notes []string
}

// runAlone waits for the device to be free, then runs the action. The
// device is released however the action ends, even by a panic, which
// net/http would otherwise catch with the device still held. ran is
// false when the client went away before its turn came.
func (a *api) runAlone(client context.Context, name string, in actions.Input, pictures actions.Pictures) (res timed, ran bool, err error) {
	select {
	case a.turn <- struct{}{}:
	case <-client.Done():
		return timed{}, false, nil
	}
	defer func() {
		a.busy.Store(false)
		<-a.turn
	}()
	if client.Err() != nil {
		return timed{}, false, nil // gone while the turn came; nothing started
	}
	a.busy.Store(true)

	// From here the action belongs to the service, not to the client.
	ctx, cancel := context.WithCancel(context.WithoutCancel(client))
	defer cancel()
	if a.o.Lifetime != nil {
		stop := context.AfterFunc(a.o.Lifetime, cancel)
		defer stop()
	}
	var mu sync.Mutex
	var notes []string
	note := func(line string) {
		mu.Lock()
		defer mu.Unlock()
		if len(notes) < maxNotes {
			notes = append(notes, line)
		}
	}
	start := time.Now()
	r, err := a.o.Run(ctx, name, in, pictures, note)
	mu.Lock()
	defer mu.Unlock()
	return timed{Result: r, took: time.Since(start).Round(time.Millisecond), notes: notes}, true, err
}

// prepare turns a request into an action's input. A path to a picture
// is never accepted: any program with the token could otherwise make
// the service read files. The picture comes as bytes and only ever
// reaches the decoder.
func (a *api) prepare(act actions.Action, req RunRequest) (actions.Input, actions.Pictures, string) {
	takesPicture := false
	for _, p := range act.Params {
		if p.Name == pictureParam {
			takesPicture = true
		}
	}
	in := actions.Input{}
	for k, v := range req.Input {
		in[k] = v
	}
	if _, ok := in[pictureParam]; ok && takesPicture {
		return nil, nil, "send the picture's bytes in the picture field, not a file path"
	}
	if !takesPicture {
		if len(req.Picture) > 0 {
			return nil, nil, act.Name + " does not take a picture"
		}
		return in, nil, ""
	}
	if len(req.Picture) == 0 {
		return nil, nil, act.Name + " needs a picture in the picture field"
	}
	in[pictureParam] = uploaded
	return in, imagefile.Upload(req.Picture), ""
}

func (a *api) log(format string, args ...any) {
	if a.o.Log != nil {
		a.o.Log(fmt.Sprintf(format, args...))
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // messages such as "magpie device set <address>" stay readable
	_ = enc.Encode(v)
}

func fail(w http.ResponseWriter, kind Kind, msg string) {
	var e ErrorReply
	e.Error.Kind, e.Error.Message = kind, msg
	reply(w, kind.status(), e)
}

// Server returns an http.Server for h with time limits that fit a
// local API: headers must arrive quickly, but an action such as a long
// upload may take minutes to answer.
func Server(h http.Handler, base context.Context) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       2 * time.Minute,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
		// Requests run under base, so stopping the service stops the
		// action in progress (an upload stops between frames).
		BaseContext: func(net.Listener) context.Context { return base },
	}
}
