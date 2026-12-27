package switchboard

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// crowdApp answers each request when it is let go, and notes the order they
// came in and the most there were at once.
type crowdApp struct {
	srv       *httptest.Server
	now, most atomic.Int32
	came      chan string
	letGo     chan struct{}
	kind      string // the Content-Type sent before waiting; "" sends nothing before
}

func newCrowdApp(t *testing.T, kind string) *crowdApp {
	a := &crowdApp{came: make(chan string, 1000), letGo: make(chan struct{}, 1000), kind: kind}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".png") {
			return
		}
		n := a.now.Add(1)
		defer a.now.Add(-1)
		for m := a.most.Load(); n > m && !a.most.CompareAndSwap(m, n); m = a.most.Load() {
		}
		if a.kind != "" {
			w.Header().Set("Content-Type", a.kind)
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
		}
		a.came <- r.URL.RequestURI()
		select {
		case <-a.letGo:
		case <-r.Context().Done():
		}
		io.WriteString(w, "done")
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *crowdApp) port(t *testing.T) int { return portOf(t, a.srv.Listener.Addr().String()) }

func crowdTable(mode string, concurrency int, ports ...int) Table {
	e := &Env{Project: "p", App: "a", Live: "d1", Concurrency: concurrency}
	for _, p := range ports {
		e.Instances = append(e.Instances, Instance{Name: fmt.Sprint("i", p), Port: p})
	}
	return Table{Hosts: map[string][]Route{"app.test": {{Env: "p/a"}}}, Envs: map[string]*Env{"p/a": e}, Busy: mode}
}

func boardWaiting(d time.Duration) *Board {
	b := New(nil, nil)
	b.lineWait = d
	return b
}

// ask sends a request through the board and returns its answer when it ends.
func ask(b *Board, ctx context.Context, method, path string, head ...string) <-chan *httptest.ResponseRecorder {
	out := make(chan *httptest.ResponseRecorder, 1)
	r := httptest.NewRequest(method, "http://app.test"+path, nil).WithContext(ctx)
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	go func() {
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		out <- w
	}()
	return out
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func inLine(b *Board) int {
	b.crowdMu.Lock()
	defer b.crowdMu.Unlock()
	if c := b.crowds["p/a"]; c != nil {
		return c.line.Len()
	}
	return 0
}

func seen(t *testing.T, b *Board) Crowd {
	t.Helper()
	cs := b.Crowds()
	if len(cs) != 1 {
		t.Fatalf("crowds: %+v", cs)
	}
	return cs[0]
}

func TestACrowdIsHeldToTheLimitInOrder(t *testing.T) {
	app := newCrowdApp(t, "")
	b := boardWaiting(time.Minute)
	b.Set(crowdTable(ModeOn, 1, app.port(t)))
	all := []<-chan *httptest.ResponseRecorder{ask(b, t.Context(), "GET", "/first")}
	<-app.came
	for i := range lineLength {
		all = append(all, ask(b, t.Context(), "GET", fmt.Sprint("/", i)))
		until(t, "in line", func() bool { return inLine(b) == i+1 })
	}
	for range 5 {
		w := <-ask(b, t.Context(), "GET", "/late", "Accept", "text/html")
		if w.Code != 503 || w.Header().Get("X-Tiffin-Error") != "overloaded" || w.Header().Get("Retry-After") == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %v", w.Code, w.Header())
		}
	}
	// Files are not held up behind the crowd.
	if w := <-ask(b, t.Context(), "GET", "/logo.png"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for i := range lineLength {
		app.letGo <- struct{}{}
		if got := <-app.came; got != fmt.Sprint("/", i) {
			t.Fatalf("let in %s, want /%d", got, i)
		}
	}
	app.letGo <- struct{}{}
	for _, c := range all {
		if w := <-c; w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if s := seen(t, b); s.Peak != 1 || s.Waited != lineLength || s.Refused != 5 || s.Now != 0 {
		t.Fatalf("%+v", s)
	}
	if n := b.Busy([]string{fmt.Sprint("i", app.port(t))}); n != 0 {
		t.Fatalf("%d in flight", n)
	}
}

func TestWaitingInLineEnds(t *testing.T) {
	app := newCrowdApp(t, "")
	b := boardWaiting(50 * time.Millisecond)
	b.Set(crowdTable(ModeOn, 1, app.port(t)))
	first := ask(b, t.Context(), "GET", "/")
	<-app.came
	if w := <-ask(b, t.Context(), "GET", "/"); w.Code != 503 {
		t.Fatalf("after the wait: %d", w.Code)
	}
	b.lineWait = time.Minute
	ctx, leave := context.WithCancel(t.Context())
	gone := ask(b, ctx, "GET", "/gone")
	until(t, "in line", func() bool { return inLine(b) == 1 })
	leave()
	if w := <-gone; w.Code != statusVisitorLeft {
		t.Fatalf("a visitor who left: %d", w.Code)
	}
	next := ask(b, t.Context(), "GET", "/next")
	until(t, "in line", func() bool { return inLine(b) == 1 })
	app.letGo <- struct{}{}
	if got := <-app.came; got != "/next" {
		t.Fatalf("%s was let in", got)
	}
	app.letGo <- struct{}{}
	<-first
	if w := <-next; w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestCountingHoldsNothingBack(t *testing.T) {
	for _, mode := range []string{"", ModeCount, ModeOff} {
		app := newCrowdApp(t, "")
		b := New(nil, nil)
		b.Set(crowdTable(mode, 1, app.port(t)))
		var all []<-chan *httptest.ResponseRecorder
		for range 1 + lineLength + 3 {
			all = append(all, ask(b, t.Context(), "GET", "/"))
			<-app.came
		}
		s := b.Crowds()
		for range all {
			app.letGo <- struct{}{}
		}
		for _, c := range all {
			if w := <-c; w.Code != 200 {
				t.Fatalf("mode %q: %d", mode, w.Code)
			}
		}
		if mode == ModeOff {
			if s[0].Waited+s[0].Refused != 0 {
				t.Fatalf("off: %+v", s)
			}
		} else if s[0].Waited != lineLength || s[0].Refused != 3 || s[0].Peak != 1+lineLength+3 {
			t.Fatalf("mode %q: %+v", mode, s)
		}
	}
}

func TestTheLineFollowsAReleaseAndTheSwitch(t *testing.T) {
	old, new := newCrowdApp(t, ""), newCrowdApp(t, "")
	b := boardWaiting(time.Minute)
	b.Set(crowdTable(ModeOn, 1, old.port(t)))
	first := ask(b, t.Context(), "GET", "/first")
	<-old.came
	var line []<-chan *httptest.ResponseRecorder
	for i := range 3 {
		line = append(line, ask(b, t.Context(), "GET", "/"))
		until(t, "in line", func() bool { return inLine(b) == i+1 })
	}
	b.Set(crowdTable(ModeOn, 1, new.port(t))) // a release: the new instance takes the line
	<-new.came
	if n := b.Busy([]string{fmt.Sprint("i", old.port(t))}); n != 1 {
		t.Fatalf("the old instance has %d under way, want 1", n)
	}
	if inLine(b) != 2 {
		t.Fatalf("%d in line", inLine(b))
	}
	b.Set(crowdTable(ModeOff, 1, new.port(t))) // switched off: everyone in
	<-new.came
	<-new.came
	old.letGo <- struct{}{}
	for range line {
		new.letGo <- struct{}{}
	}
	for _, c := range append(line, first) {
		if w := <-c; w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	// Stopping the app answers whoever waits.
	b.Set(crowdTable(ModeOn, 1, new.port(t)))
	first = ask(b, t.Context(), "GET", "/")
	<-new.came
	waiting := ask(b, t.Context(), "GET", "/")
	until(t, "in line", func() bool { return inLine(b) == 1 })
	b.Set(crowdTable(ModeOn, 1))
	if w := <-waiting; w.Code != 503 || w.Header().Get("X-Tiffin-Error") != "no-instances" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	new.letGo <- struct{}{}
	<-first
}

func TestLiveConnectionsAndDownloadsGiveTheirPlaceBack(t *testing.T) {
	for kind, frees := range map[string]bool{"text/event-stream; charset=utf-8": true, "video/mp4": true, "application/zip": true, "text/html": false, "application/json": false} {
		app := newCrowdApp(t, kind)
		b := boardWaiting(time.Minute)
		b.Set(crowdTable(ModeOn, 1, app.port(t)))
		first := ask(b, t.Context(), "GET", "/live")
		<-app.came
		if frees {
			until(t, kind+" frees its place", func() bool { return seen(t, b).Now == 0 })
		} else {
			time.Sleep(30 * time.Millisecond)
			if seen(t, b).Now != 1 {
				t.Fatalf("%s gave its place back while the app was still writing", kind)
			}
		}
		if n := b.Busy([]string{fmt.Sprint("i", app.port(t))}); n != 1 {
			t.Fatalf("%s: %d in flight; a release would cut it", kind, n)
		}
		app.letGo <- struct{}{}
		<-first
		if s := seen(t, b); s.Now != 0 {
			t.Fatalf("%s: %+v", kind, s)
		}
	}
}

type sleepyControl struct {
	Control
	wake chan struct{}
	b    *Board
	t    Table
	n    atomic.Int32
}

func (c *sleepyControl) Wake(context.Context, string) (bool, error) {
	c.n.Add(1)
	<-c.wake
	c.b.Set(c.t)
	return false, nil
}

func TestACrowdAtASleepingAppIsBounded(t *testing.T) {
	app := newCrowdApp(t, "")
	ctl := &sleepyControl{wake: make(chan struct{}), t: crowdTable(ModeOn, 2, app.port(t))}
	b := New(ctl, nil)
	b.lineWait = time.Minute
	ctl.b = b
	asleep := crowdTable(ModeOn, 2)
	asleep.Envs["p/a"].Sleeping = true
	b.Set(asleep)
	var all []<-chan *httptest.ResponseRecorder
	for range 2 + lineLength {
		all = append(all, ask(b, t.Context(), "GET", "/"))
	}
	until(t, "waking", func() bool { return ctl.n.Load() == 2+lineLength })
	if w := <-ask(b, t.Context(), "GET", "/"); w.Code != 503 || w.Header().Get("X-Tiffin-Error") != "overloaded" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	close(ctl.wake)
	for range all {
		app.letGo <- struct{}{}
	}
	for _, c := range all {
		if w := <-c; w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if m := app.most.Load(); m > 2 {
		t.Fatalf("%d at once after waking", m)
	}
}

// Visitors who come and go, releases and the switch, all at once: whatever
// the order, every place is given back and the limit was never passed.
func TestNoPlaceIsLost(t *testing.T) {
	var most, now [2]atomic.Int32
	ports := make([]int, 2)
	for i := range 2 {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := now[i].Add(1)
			for m := most[i].Load(); n > m && !most[i].CompareAndSwap(m, n); m = most[i].Load() {
			}
			time.Sleep(time.Duration(rand.IntN(2000)) * time.Microsecond)
			now[i].Add(-1)
		}))
		defer srv.Close()
		ports[i] = portOf(t, srv.Listener.Addr().String())
	}
	b := boardWaiting(3 * time.Millisecond)
	b.Set(crowdTable(ModeOn, 3, ports...))
	stop := make(chan struct{})
	var wg, table sync.WaitGroup
	table.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
			b.Set(crowdTable(ModeOn, 3, [][]int{ports, ports[:1], ports[1:]}[i%3]...))
			b.Crowds()
		}
	})
	var ok, busy, left atomic.Int32
	for range 60 {
		wg.Go(func() {
			for range 60 {
				ctx, cancel := context.WithCancel(context.Background())
				if rand.IntN(3) == 0 {
					time.AfterFunc(time.Duration(rand.IntN(3000))*time.Microsecond, cancel)
				}
				switch w := <-ask(b, ctx, "GET", "/"); w.Code {
				case 200:
					ok.Add(1)
				case 503:
					busy.Add(1)
				case statusVisitorLeft:
					left.Add(1)
				default:
					t.Errorf("status %d", w.Code)
				}
				cancel()
			}
		})
	}
	wg.Wait()
	close(stop)
	table.Wait()
	t.Logf("%d served, %d busy, %d left", ok.Load(), busy.Load(), left.Load())
	if ok.Load() == 0 || busy.Load() == 0 {
		t.Fatal("the test held nobody to the limit")
	}
	b.Set(crowdTable(ModeOn, 3, ports...))
	if s := seen(t, b); s.Now != 0 || inLine(b) != 0 {
		t.Fatalf("%+v, %d in line", s, inLine(b))
	}
	if n := b.Busy([]string{fmt.Sprint("i", ports[0]), fmt.Sprint("i", ports[1])}); n != 0 {
		t.Fatalf("%d in flight", n)
	}
	if s := seen(t, b); s.Peak > 6 {
		t.Fatalf("peak %d with 2 copies of 3", s.Peak)
	}
}

func TestBusyAnswers(t *testing.T) {
	const page, form, data = "Try again", "press your browser’s Back button", `"code":"busy"`
	for _, c := range []struct {
		method string
		head   []string
		want   string
	}{
		{"GET", []string{"Sec-Fetch-Mode", "navigate", "Accept", "text/html"}, page},
		{"GET", []string{"Accept", "text/html,*/*"}, page},
		{"POST", []string{"Sec-Fetch-Mode", "navigate"}, form},
		{"POST", []string{"Sec-Fetch-Mode", "cors", "Accept", "text/html"}, data},
		{"GET", []string{"Accept", "*/*"}, data},
		{"HEAD", []string{"Accept", "text/html"}, ""},
	} {
		r := httptest.NewRequest(c.method, "/", nil)
		for i := 0; i < len(c.head); i += 2 {
			r.Header.Set(c.head[i], c.head[i+1])
		}
		w := httptest.NewRecorder()
		serveBusy(w, r, "shop.test")
		got := w.Body.String()
		if w.Code != 503 || !strings.Contains(got, c.want) || c.want == "" && got != "" || strings.Contains(got, "{{") {
			t.Errorf("%s %v: %d %.300s", c.method, c.head, w.Code, got)
		}
		if isPage := c.want == page || c.want == form; isPage != strings.Contains(got, "<footer>shop.test</footer>") {
			t.Errorf("%s %v: the site's address: %v", c.method, c.head, !isPage)
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept", "text/html")
	serveBusy(w, r, `<b>"`)
	if strings.Contains(w.Body.String(), "<b>") {
		t.Error("the host is not escaped")
	}
}

func TestIsWork(t *testing.T) {
	for p, want := range map[string]bool{"/": true, "/zip/14201/": true, "/api/ai": true, "/a.html": true, "/v1.": true, "/@user.name/x": true, "/say/a.b c": true,
		"/logo.PNG": false, "/a/b.webp": false, "/_next/image": false, "/base/_next/image": false, "/base/": true, "/fonts/x.woff2": false} {
		prefix := ""
		if strings.HasPrefix(p, "/base") {
			prefix = "/base"
		}
		if got := isWork(p, prefix); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}
