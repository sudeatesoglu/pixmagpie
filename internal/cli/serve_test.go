package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/adapters/config"
	"github.com/sudeatesoglu/pixmagpie/internal/exitcode"
	"github.com/sudeatesoglu/pixmagpie/internal/service"
)

// lockedBuffer is a buffer two goroutines can share: the service
// writes its log while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// startServe runs magpie serve on a free loopback port until the test
// ends, and returns what clients read from the service file.
func startServe(t *testing.T, w *world) (config.Service, *lockedBuffer, func() exitcode.Code) {
	t.Helper()
	w.save("192.0.2.7")
	ctx, stop := context.WithCancel(context.Background())
	var out, errOut lockedBuffer
	code := make(chan exitcode.Code, 1)
	go func() {
		code <- runWith(ctx, []string{"serve", "--port", "0"}, Streams{Out: &out, Err: &errOut}, w.deps())
	}()
	t.Cleanup(stop)

	path := filepath.Join(filepath.Dir(w.path), "service.json")
	var svc config.Service
	deadline := time.Now().Add(5 * time.Second)
	for {
		svc, _ = config.LoadService(path)
		if svc.Addr != "" && strings.Contains(out.String(), "serving on") {
			break
		}
		select {
		case c := <-code:
			t.Fatalf("magpie serve ended with %d: %s%s", c, out.String(), errOut.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("magpie serve did not start: %s%s", out.String(), errOut.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	return svc, &errOut, func() exitcode.Code {
		stop()
		select {
		case c := <-code:
			return c
		case <-time.After(10 * time.Second):
			t.Fatal("magpie serve did not stop")
			return 0
		}
	}
}

func apiCall(t *testing.T, svc config.Service, method, path, body string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, "http://"+svc.Addr+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+svc.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestServe(t *testing.T) {
	w := newWorld(t)
	svc, log, stop := startServe(t, w)
	if host, _, _ := net.SplitHostPort(svc.Addr); host != "127.0.0.1" || len(svc.Token) < 20 {
		t.Fatalf("service file %+v", svc)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(filepath.Dir(w.path), "service.json"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("service file mode %v, %v", info.Mode(), err)
		}
	}

	code, body := apiCall(t, svc, "POST", "/v1/actions/brightness", `{"input":{"level":"60"}}`)
	var res service.RunReply
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 200 || res.Text != "Brightness set to 60." || w.fake.State.Brightness != 60 {
		t.Fatalf("%d %s", code, body)
	}
	code, body = apiCall(t, svc, "POST", "/v1/actions/brightness", `{"input":{"level":"300"}}`)
	if code != 400 || !strings.Contains(body, `"kind":"bad_input"`) {
		t.Fatalf("%d %s", code, body)
	}
	if !strings.Contains(log.String(), "brightness: done in") {
		t.Fatalf("log %q", log.String())
	}
	if c := stop(); c != exitcode.OK {
		t.Fatalf("exit %d", c)
	}
}

func TestServeKeepsItsToken(t *testing.T) {
	w := newWorld(t)
	first, _, stop := startServe(t, w)
	stop()
	second, _, stop := startServe(t, w)
	defer stop()
	if first.Token != second.Token {
		t.Fatal("the token changed across restarts; clients would lose access")
	}
}

func TestServeSaysWhenThePortIsTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	w := newWorld(t)
	code, _, errOut := w.run("serve", "--port", port)
	if code != exitcode.Failed || !strings.Contains(errOut, "already running") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestServeBadPort(t *testing.T) {
	w := newWorld(t)
	if code, _, _ := w.run("serve", "--port", "70000"); code != exitcode.Usage {
		t.Fatalf("code %d", code)
	}
}
