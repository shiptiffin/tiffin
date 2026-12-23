package edge

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
)

// slowBody sends some of what it announced, then ends as the visitor
// closing the page does.
type slowBody struct {
	first []byte
	wait  time.Duration
	leave func()
}

func (b *slowBody) Read(p []byte) (int, error) {
	if len(b.first) > 0 {
		n := copy(p, b.first)
		b.first = b.first[n:]
		return n, nil
	}
	time.Sleep(b.wait)
	b.leave()
	return 0, io.ErrUnexpectedEOF
}

// A visitor who leaves halfway a request's body is not an app failure:
// the access log's entry says 499, whichever proxy noticed first. An app
// that fails, having read the body or not, is one.
func TestVisitorLeavingHalfway(t *testing.T) {
	isolate(t)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/unread" {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return
		}
		http.Error(w, "down", http.StatusBadGateway)
	}))
	t.Cleanup(app.Close)
	cfg := testConfig(t, addr(upstreamServer(t, "platform")))
	cfg.Routes = []Route{{Host: "shop.tiffin.localhost", Upstream: addr(app)}, {Host: "gone.tiffin.localhost", Upstream: "127.0.0.1:1"}}
	cfg.AccessLog = filepath.Join(t.TempDir(), "access.log")
	e, err := Start(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Stop() })
	testEdge, testEdgeCfg = e, cfg
	ca, err := e.RootCAPEM()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	for _, h2 := range []bool{false, true} {
		c := client(t, ca, cfg.HTTPSPort)
		if !h2 {
			tr := c.Transport.(*http.Transport)
			tr.ForceAttemptHTTP2 = false
			tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
		}
		for i := range 30 {
			ctx, cancel := context.WithCancel(t.Context())
			path := fmt.Sprintf("/left?%t%d", h2, i)
			req, _ := http.NewRequestWithContext(ctx, "POST", "https://shop.tiffin.localhost:"+strconv.Itoa(cfg.HTTPSPort)+path, &slowBody{first: []byte(`{"type":`), wait: time.Duration(i%3) * 40 * time.Millisecond, leave: cancel})
			req.ContentLength = 5000
			if r, err := c.Do(req); err == nil {
				t.Fatalf("answered %d", r.StatusCode)
			}
			cancel()
			want[path] = 499
		}
		// Scrapers send what they have and hang up at once.
		for i := range 30 {
			conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(cfg.HTTPSPort), &tls.Config{ServerName: "shop.tiffin.localhost", RootCAs: c.Transport.(*http.Transport).TLSClientConfig.RootCAs})
			if err != nil {
				t.Fatal(err)
			}
			path := fmt.Sprintf("/hung-up?%t%d", h2, i)
			fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: shop.tiffin.localhost\r\nContent-Length: 5000\r\n\r\n{\"type\":", path)
			conn.Close()
			want[path] = 499
		}
		for _, host := range []string{"shop", "gone"} {
			for _, p := range []string{"/read", "/unread"} {
				path := fmt.Sprintf("%s?%s%t", p, host, h2)
				r, err := c.Post("https://"+host+".tiffin.localhost:"+strconv.Itoa(cfg.HTTPSPort)+path, "text/plain", bytes.NewReader(bytes.Repeat([]byte("x"), 3000)))
				if err != nil {
					t.Fatal(err)
				}
				r.Body.Close()
				want[path] = 502
			}
		}
	}
	got := map[string]int{}
	var raw []byte
	for range 100 {
		raw, _ = os.ReadFile(cfg.AccessLog)
		for _, l := range bytes.Split(raw, []byte("\n")) {
			if e, ok := edgelog.Parse(l); ok {
				got[e.URI] = e.Status
			}
		}
		if len(got) >= len(want) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	for path, code := range want {
		if got[path] != code {
			t.Errorf("%s: %d, want %d", path, got[path], code)
		}
	}
	if t.Failed() {
		t.Logf("%s", raw)
	}
}
