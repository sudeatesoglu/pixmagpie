package pixoo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/device"
	"github.com/sudeatesoglu/pixmagpie/internal/core/retry"
)

// fakePixoo answers like the device: it records each request and
// replies with ReturnCode 0 unless told otherwise. Tests never talk to
// a real Pixoo.
type fakePixoo struct {
	t *testing.T

	mu       sync.Mutex
	requests []map[string]any
	// answer, if set, replaces the normal reply for a command.
	answer func(command string) (status int, body string)
	delay  time.Duration

	inFlight, maxInFlight atomic.Int32
}

func (f *fakePixoo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		m := f.maxInFlight.Load()
		if n <= m || f.maxInFlight.CompareAndSwap(m, n) {
			break
		}
	}
	if r.Method != http.MethodPost || r.URL.Path != "/divoom_api" {
		f.t.Errorf("request %s %s, want POST /divoom_api", r.Method, r.URL.Path)
	}
	body, _ := io.ReadAll(r.Body)
	if !bytes.HasPrefix(body, []byte(`{"Command":`)) {
		f.t.Errorf("Command is not the first key: %.60s", body)
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		f.t.Errorf("body is not JSON: %v", err)
	}
	cmd, _ := req["Command"].(string)
	f.mu.Lock()
	f.requests = append(f.requests, req)
	answer := f.answer
	f.mu.Unlock()

	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-r.Context().Done():
			return
		}
	}
	if answer != nil {
		if status, body := answer(cmd); status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
	}
	// Pretty-printed with tabs, as the device does.
	extra := ""
	switch cmd {
	case "Channel/GetIndex":
		extra = ",\n\t\"SelectIndex\":\t1"
	case "Channel/GetClockInfo":
		extra = ",\n\t\"Brightness\":\t74,\n\t\"ClockId\":\t182"
	}
	_, _ = io.WriteString(w, "{\n\t\"Command\":\t\""+cmd+"\",\n\t\"DeviceId\":\t1,\n\t\"DeviceType\":\t\"Divoom\",\n\t\"ReturnCode\":\t0,\n\t\"ReturnMessage\":\t\"\""+extra+"\n}")
}

func (f *fakePixoo) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		out = append(out, r["Command"].(string))
	}
	return out
}

func (f *fakePixoo) request(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[i]
}

func newFake(t *testing.T) (*fakePixoo, *Client) {
	t.Helper()
	f := &fakePixoo{t: t}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := New(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c.clock = instant{}
	return f, c
}

// instant is a retry clock whose waits end at once, so tests of
// retries do not really wait.
type instant struct{}

func (instant) Now() time.Time { return time.Now() }

func (instant) Sleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

func frames(n int) []*image.RGBA {
	out := make([]*image.RGBA, n)
	for i := range out {
		img := image.NewRGBA(image.Rect(0, 0, Size, Size))
		img.SetRGBA(0, 0, color.RGBA{uint8(10 + i), 20, 30, 255})
		img.SetRGBA(Size-1, Size-1, color.RGBA{40, 50, 60, 255})
		out[i] = img
	}
	return out
}

func TestHostPort(t *testing.T) {
	tests := []struct{ in, want string }{
		{"192.168.0.5", "192.168.0.5:9000"},
		{" 192.168.0.5 ", "192.168.0.5:9000"},
		{"192.168.0.5:80", "192.168.0.5:80"},
		{"pixoo.local", "pixoo.local:9000"},
		{"fe80::1", "[fe80::1]:9000"},
		{"[fe80::1]:9000", "[fe80::1]:9000"},
		{"", ""},
		{"http://192.168.0.5", ""},
		{"192.168.0.5:", ""},
		{"192.168.0.5:99999", ""},
		{":9000", ""},
		{"a:b:c", ""},
	}
	for _, tt := range tests {
		got, err := hostPort(tt.in)
		if tt.want == "" {
			if err == nil {
				t.Errorf("hostPort(%q) = %q, want an error", tt.in, got)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("hostPort(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestEncodeKeepsCommandFirst(t *testing.T) {
	got, err := encode("Channel/SetIndex", map[string]any{"A": 1, "SelectIndex": 2})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"Command":"Channel/SetIndex","A":1,"SelectIndex":2}`; string(got) != want {
		t.Fatalf("encode = %s, want %s", got, want)
	}
	if got, _ := encode("Draw/ResetHttpGifId", nil); string(got) != `{"Command":"Draw/ResetHttpGifId"}` {
		t.Fatalf("encode without fields = %s", got)
	}
}

func TestStatus(t *testing.T) {
	f, c := newFake(t)
	got, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (device.Status{Channel: device.Cloud, Brightness: 74, ID: "1"}); got != want {
		t.Fatalf("Status = %+v, want %+v", got, want)
	}
	if cmds := strings.Join(f.commands(), " "); cmds != "Channel/GetIndex Channel/GetClockInfo" {
		t.Fatalf("commands = %s", cmds)
	}
}

func TestStatusWithoutDeviceID(t *testing.T) {
	f, c := newFake(t)
	f.answer = func(cmd string) (int, string) {
		if cmd == "Channel/GetIndex" {
			return http.StatusOK, `{"ReturnCode": 0, "SelectIndex": 0}`
		}
		return 0, ""
	}
	st, err := c.Status(context.Background())
	if err != nil || st.ID != "" {
		t.Fatalf("Status = %+v, %v; want no identity", st, err)
	}
}

func TestStatusMissingFields(t *testing.T) {
	f, c := newFake(t)
	f.answer = func(cmd string) (int, string) {
		return http.StatusOK, `{"Command":"` + cmd + `","ReturnCode":0}`
	}
	if _, err := c.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("error = %v, want a missing-field error", err)
	}
}

func TestSetters(t *testing.T) {
	f, c := newFake(t)
	ctx := context.Background()
	if err := c.SetBrightness(ctx, 80); err != nil {
		t.Fatal(err)
	}
	if err := c.SetChannel(ctx, device.Clock); err != nil {
		t.Fatal(err)
	}
	if err := c.PlayCloud(ctx, " group1/M00/00/00/abc "); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		cmd, key string
		want     any
	}{
		{"Channel/SetBrightness", "Brightness", 80.0},
		{"Channel/SetIndex", "SelectIndex", 0.0},
		{"Draw/SendRemote", "FileId", "group1/M00/00/00/abc"},
	}
	for i, ch := range checks {
		r := f.request(i)
		if r["Command"] != ch.cmd || r[ch.key] != ch.want {
			t.Errorf("request %d = %v, want %s with %s=%v", i, r, ch.cmd, ch.key, ch.want)
		}
	}
}

// Bad input is refused before anything is sent.
func TestRefusedBeforeSending(t *testing.T) {
	f, c := newFake(t)
	ctx := context.Background()
	wrongSize := []*image.RGBA{image.NewRGBA(image.Rect(0, 0, 32, 32))}
	tests := []struct {
		name string
		call func() error
		want string
	}{
		{"brightness high", func() error { return c.SetBrightness(ctx, 101) }, "outside"},
		{"brightness low", func() error { return c.SetBrightness(ctx, -1) }, "outside"},
		{"channel", func() error { return c.SetChannel(ctx, 7) }, "unknown channel 7"},
		{"file id", func() error { return c.PlayCloud(ctx, "  ") }, "file id"},
		{"no frames", func() error { return c.Show(ctx, device.Animation{}) }, "no frames"},
		{"too many", func() error { return c.Show(ctx, device.Animation{Frames: frames(MaxFrames + 1)}) }, "61 frames"},
		{"nil frame", func() error { return c.Show(ctx, device.Animation{Frames: []*image.RGBA{nil}}) }, "missing"},
		{"wrong size", func() error { return c.Show(ctx, device.Animation{Frames: wrongSize}) }, "32x32"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
	if cmds := f.commands(); len(cmds) != 0 {
		t.Fatalf("sent %v", cmds)
	}
}

func TestShow(t *testing.T) {
	f, c := newFake(t)
	var progress []int
	err := c.Show(context.Background(), device.Animation{
		Frames:   frames(3),
		Speed:    250 * time.Millisecond,
		Progress: func(sent, total int) { progress = append(progress, sent*10+total) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if cmds := strings.Join(f.commands(), " "); cmds != "Draw/ResetHttpGifId Draw/SendHttpGif Draw/SendHttpGif Draw/SendHttpGif" {
		t.Fatalf("commands = %s", cmds)
	}
	firstID := f.request(1)["PicID"]
	for i := range 3 {
		r := f.request(i + 1)
		if r["PicNum"] != 3.0 || r["PicWidth"] != 64.0 || r["PicOffset"] != float64(i) || r["PicSpeed"] != 250.0 || r["PicID"] != firstID {
			t.Errorf("frame %d request = %v", i, r)
		}
		data, err := base64.StdEncoding.DecodeString(r["PicData"].(string))
		if err != nil || len(data) != Size*Size*3 {
			t.Fatalf("frame %d: %d bytes of data, err %v", i, len(data), err)
		}
		if got := data[:3]; !bytes.Equal(got, []byte{uint8(10 + i), 20, 30}) {
			t.Errorf("frame %d first pixel = %v", i, got)
		}
		if got := data[len(data)-3:]; !bytes.Equal(got, []byte{40, 50, 60}) {
			t.Errorf("frame %d last pixel = %v", i, got)
		}
	}
	if want := []int{13, 23, 33}; !equal(progress, want) {
		t.Errorf("progress = %v, want %v", progress, want)
	}

	// Every upload resets and starts again at id 1.
	if err := c.Show(context.Background(), device.Animation{Frames: frames(1)}); err != nil {
		t.Fatal(err)
	}
	if f.commands()[4] != "Draw/ResetHttpGifId" {
		t.Fatalf("second upload did not reset first: %v", f.commands())
	}
	if r := f.request(5); firstID != 1.0 || r["PicID"] != 1.0 || r["PicSpeed"] != 100.0 {
		t.Errorf("second upload = %v; want PicID 1 and the default speed", r)
	}
}

// A frame cut out of a bigger picture keeps its own pixels.
func TestShowSubImage(t *testing.T) {
	f, c := newFake(t)
	big := image.NewRGBA(image.Rect(0, 0, 100, 100))
	big.SetRGBA(10, 10, color.RGBA{1, 2, 3, 255})
	sub := big.SubImage(image.Rect(10, 10, 74, 74)).(*image.RGBA)
	if err := c.Show(context.Background(), device.Animation{Frames: []*image.RGBA{sub}}); err != nil {
		t.Fatal(err)
	}
	data, _ := base64.StdEncoding.DecodeString(f.request(1)["PicData"].(string))
	if !bytes.Equal(data[:3], []byte{1, 2, 3}) {
		t.Fatalf("first pixel = %v", data[:3])
	}
}

func TestShowCancelStopsBetweenFrames(t *testing.T) {
	f, c := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := c.Show(ctx, device.Animation{
		Frames: frames(5),
		Progress: func(sent, _ int) {
			if sent == 2 {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if n := len(f.commands()); n != 3 {
		t.Fatalf("%d requests, want the reset and 2 frames", n)
	}
}

func TestDeviceRefuses(t *testing.T) {
	f, c := newFake(t)
	f.answer = func(string) (int, string) {
		return http.StatusOK, `{"ReturnCode": 1, "ReturnMessage": "busy"}`
	}
	err := c.SetBrightness(context.Background(), 50)
	var de *device.Error
	if !errors.As(err, &de) || de.Code != 1 || de.Message != "busy" || de.Command != "Channel/SetBrightness" {
		t.Fatalf("error = %#v", err)
	}
	if n := len(f.commands()); n != 1 {
		t.Fatalf("a refusal was sent %d times; it is final", n)
	}
}

// failFirst answers HTTP 503 to the first n requests for command.
func failFirst(command string, n int) func(string) (int, string) {
	var mu sync.Mutex
	return func(cmd string) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		if cmd == command && n > 0 {
			n--
			return http.StatusServiceUnavailable, "busy"
		}
		return 0, ""
	}
}

func TestRetriesPassingFailures(t *testing.T) {
	f, c := newFake(t)
	f.answer = failFirst("Channel/GetIndex", 2)
	var heard []string
	c.notice = func(command string, a retry.Attempt) {
		heard = append(heard, fmt.Sprintf("%s %d/%d", command, a.Number, a.Of))
	}
	st, err := c.Status(context.Background())
	if err != nil || st.Brightness != 74 {
		t.Fatalf("Status = %+v, %v", st, err)
	}
	if got := strings.Join(heard, ", "); got != "Channel/GetIndex 1/3, Channel/GetIndex 2/3" {
		t.Fatalf("heard %s", got)
	}
}

func TestGivesUpAfterThreeTries(t *testing.T) {
	f, c := newFake(t)
	f.answer = failFirst("Channel/SetIndex", 100)
	err := c.SetChannel(context.Background(), device.Clock)
	var g *retry.GaveUp
	if !errors.As(err, &g) || g.Tries != 3 || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("error = %v", err)
	}
	if n := len(f.commands()); n != 3 {
		t.Fatalf("%d requests, want 3", n)
	}
}

func TestShowRetriesOnlyTheFailedFrame(t *testing.T) {
	f, c := newFake(t)
	sent := 0
	f.answer = func(cmd string) (int, string) {
		if cmd == "Draw/SendHttpGif" {
			if sent++; sent == 2 { // the first try of the second frame
				return http.StatusBadGateway, ""
			}
		}
		return 0, ""
	}
	if err := c.Show(context.Background(), device.Animation{Frames: frames(3)}); err != nil {
		t.Fatal(err)
	}
	var offsets []int
	for i, cmd := range f.commands() {
		if cmd == "Draw/SendHttpGif" {
			offsets = append(offsets, int(f.request(i)["PicOffset"].(float64)))
		}
	}
	if !equal(offsets, []int{0, 1, 1, 2}) {
		t.Fatalf("frame offsets sent %v, want 0 1 1 2", offsets)
	}
}

func TestWithRetryOnce(t *testing.T) {
	f := &fakePixoo{t: t}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := New(srv.Listener.Addr().String(), WithRetry(retry.Once), WithRetryNotice(func(string, retry.Attempt) { t.Error("no retry expected") }))
	if err != nil {
		t.Fatal(err)
	}
	f.answer = failFirst("Channel/GetIndex", 1)
	if _, err := c.Status(context.Background()); err == nil || len(f.commands()) != 1 {
		t.Fatalf("err %v after %d requests", err, len(f.commands()))
	}
}

func TestShowReportsTheFailingFrame(t *testing.T) {
	f, c := newFake(t)
	sent := 0
	f.answer = func(cmd string) (int, string) {
		if cmd == "Draw/SendHttpGif" {
			if sent++; sent == 2 {
				return http.StatusOK, `{"ReturnCode": 3}`
			}
		}
		return 0, ""
	}
	err := c.Show(context.Background(), device.Animation{Frames: frames(3)})
	var de *device.Error
	if !errors.As(err, &de) || !strings.HasPrefix(err.Error(), "frame 2 of 3:") {
		t.Fatalf("error = %v", err)
	}
}

func TestBadReplies(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"http error", http.StatusInternalServerError, "oops", "HTTP 500"},
		{"not json", http.StatusOK, "<html>", "unexpected reply"},
		{"no return code", http.StatusOK, `{"error_code": 0}`, "unexpected reply"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := newFake(t)
			f.answer = func(string) (int, string) { return tt.status, tt.body }
			err := c.SetChannel(context.Background(), device.Clock)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if errors.Is(err, device.ErrUnreachable) {
				t.Fatal("a reply is not unreachable")
			}
		})
	}
}

func TestUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.Listener.Addr().String()
	srv.Close()
	c, err := New(addr)
	if err != nil {
		t.Fatal(err)
	}
	c.clock = instant{}
	_, err = c.Status(context.Background())
	if !errors.Is(err, device.ErrUnreachable) {
		t.Fatalf("error = %v, want ErrUnreachable", err)
	}
	// People paste errors into public issues: no address in them.
	host, _, _ := strings.Cut(addr, ":")
	if strings.Contains(err.Error(), host) || strings.Contains(err.Error(), "http://") {
		t.Fatalf("error shows the address: %v", err)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var elsewhere atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Store(true) }))
	defer other.Close()
	_, c := newFake(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/divoom_api", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c.url = srv.URL + "/divoom_api"
	err := c.SetChannel(context.Background(), device.Clock)
	if err == nil || !strings.Contains(err.Error(), "HTTP 307") || elsewhere.Load() {
		t.Fatalf("error = %v, followed = %v", err, elsewhere.Load())
	}
}

// The caller cancelling while the reply is being read is not the
// device's fault either.
func TestCallerCancelWhileReading(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ReturnCode":`)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	defer srv.Close()
	defer close(stop) // runs first: release the handler, then close
	c, err := New(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err = c.SetChannel(ctx, device.Clock)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, device.ErrUnreachable) {
		t.Fatalf("error = %v, want the caller's deadline", err)
	}
}

func TestTimeoutIsUnreachable(t *testing.T) {
	f, c := newFake(t)
	f.delay = time.Minute
	c.readTimeout = 50 * time.Millisecond
	err := c.SetChannel(context.Background(), device.Clock)
	if !errors.Is(err, device.ErrUnreachable) || !strings.Contains(err.Error(), "no answer in time") {
		t.Fatalf("error = %v, want ErrUnreachable with no answer in time", err)
	}
}

func TestCallerCancelIsNotUnreachable(t *testing.T) {
	f, c := newFake(t)
	f.delay = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := c.SetChannel(ctx, device.Clock)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, device.ErrUnreachable) {
		t.Fatalf("error = %v, want the caller's deadline", err)
	}
}

// Requests from several goroutines reach the device one at a time, and
// an upload is never interleaved with other commands.
func TestOneRequestAtATime(t *testing.T) {
	f, c := newFake(t)
	f.delay = 5 * time.Millisecond
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := c.Show(ctx, device.Animation{Frames: frames(3)}); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if _, err := c.Status(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if m := f.maxInFlight.Load(); m != 1 {
		t.Fatalf("%d requests at once, want 1", m)
	}
	cmds := f.commands()
	for i, cmd := range cmds {
		if cmd == "Draw/ResetHttpGifId" {
			for j := 1; j <= 3; j++ {
				if cmds[i+j] != "Draw/SendHttpGif" {
					t.Fatalf("upload interleaved: %v", cmds[i:i+4])
				}
			}
		}
	}
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestEveryRequestUsesItsOwnConnection(t *testing.T) {
	var reused, total atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		if !r.Close {
			reused.Add(1) // the client would keep this connection
		}
		_, _ = w.Write([]byte(`{"ReturnCode":0,"ReturnMessage":"","SelectIndex":0}`))
	}))
	defer srv.Close()
	c, err := New(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		_ = c.SetChannel(context.Background(), device.Clock)
	}
	if total.Load() != 3 || reused.Load() != 0 {
		t.Fatalf("%d requests, %d asked to keep the connection", total.Load(), reused.Load())
	}
}
