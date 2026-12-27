// Package switchboard is the edge's own reverse proxy between Caddy and app
// instances. The edge routes every container app's hosts to it, once;
// deploys, rollbacks and restarts then switch instances here, in memory,
// without reloading Caddy. That makes the switch atomic (each request is
// counted in on exactly one instance), lets old instances drain precisely
// (the control plane stops them once their in-flight requests finish), and
// avoids Caddy reloads, which can reset connections that arrive mid-reload.
//
// It runs in the edge process, apart from the control plane (the runtime
// module), which sends it a new Table on every change. What only the
// control plane can do (wake a sleeping app, live progress, bucket images)
// goes through Control; while the control plane is down those get a 503 and
// everything else keeps being served.
package switchboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shiptiffin/tiffin/internal/peer"
)

// Instance is one running app container.
type Instance struct {
	Name string `json:"name"`
	Port int    `json:"port"`
	// FreshConns: every request gets a new connection, never one from the
	// pool. For an app that may send more bytes than its response declares
	// (Next.js before the fix for GHSA-pc58-hwjq-p385): on a reused
	// connection they would be read as the next request's response.
	FreshConns bool `json:"freshConns,omitempty"`
}

// Retired is an earlier release whose hashed client assets are still served.
type Retired struct {
	Deploy string    `json:"deploy"`
	At     time.Time `json:"at"`
}

// Env is one app environment (production or a preview) as it is served.
type Env struct {
	Project   string     `json:"project"`
	App       string     `json:"app"`
	Preview   string     `json:"preview,omitempty"`
	Live      string     `json:"live,omitempty"`
	Stopped   bool       `json:"stopped,omitempty"`
	Sleeping  bool       `json:"sleeping,omitempty"`
	Instances []Instance `json:"instances,omitempty"`
	Retired   []Retired  `json:"retired,omitempty"`
	// Assets is the directory of its extracted client assets (one
	// subdirectory per release, see ServeAsset).
	Assets string `json:"assets,omitempty"`
	// Timeout is how long one request may take (the app's timeoutSeconds).
	Timeout time.Duration `json:"timeout"`
	// Concurrency is how many page requests one instance works on at once
	// (the app's concurrency); 0 is DefaultConcurrency. See crowd.go.
	Concurrency int `json:"concurrency,omitempty"`
	// Cgroup is the cgroup directory whose processes may answer the
	// instances' ports: the project's slice. Every connection to an
	// instance is checked against it (internal/peer), so an app of another
	// project that took a port (while its app slept) gets no request. ""
	// checks nothing (tests).
	Cgroup string `json:"cgroup,omitempty"`
}

// Route sends a path prefix of a host to an environment ("" matches every path).
type Route struct {
	Prefix string `json:"prefix,omitempty"`
	Env    string `json:"env"`
}

// Table is what the switchboard serves from. Envs are keyed
// "project/app" or "project/app@preview".
type Table struct {
	Hosts map[string][]Route `json:"hosts"`
	Envs  map[string]*Env    `json:"envs"`
	// Files is the box's files origin (https://files.<domain>[:port]):
	// next/image requests for a project's own files there go to the
	// control plane, which resizes them (see IsBucketImage).
	Files string `json:"files,omitempty"`
	// AppsDomain and Aliases: the edge also serves the one-label hosts
	// under the apps domain under each alias (an earlier domain, for a
	// while after it changed), and their requests arrive with that name.
	AppsDomain string   `json:"appsDomain,omitempty"`
	Aliases    []string `json:"aliases,omitempty"`
	// Gone are deploy addresses whose version was cleaned up, each with
	// the app's live address: they answer a small page that links to it.
	Gone map[string]string `json:"gone,omitempty"`
	// Busy is what happens to more requests at once than an app takes:
	// ModeOff, ModeCount ("" too) or ModeOn.
	Busy string `json:"busy,omitempty"`
}

// Control is what the switchboard needs the control plane for.
type Control interface {
	// Wake starts a sleeping app environment and returns once the
	// switchboard has its instances; woke says whether this call started it.
	Wake(ctx context.Context, env string) (woke bool, err error)
	// WokeFirstByte records how long a request that woke its app waited
	// for its first byte.
	WokeFirstByte(env string, secs float64)
	// Forward serves a request only the control plane can answer: live
	// progress (LivePrefix) and bucket images.
	Forward(w http.ResponseWriter, r *http.Request, env, prefix string)
}

// LivePrefix is where browsers watch jobs and workflow runs on every app
// host (the queue module's LivePath, without its slash).
const LivePrefix = "/_tiffin/runs"

// WorkflowQueueRoute matches the Workflow DevKit's queue routes: they run
// flows and steps, so only the box's own deliveries may reach them.
var WorkflowQueueRoute = regexp.MustCompile(`/\.well-known/workflow/v\d+/(flow|step)(/|$)`)

// Board is a running switchboard.
type Board struct {
	ctl Control
	log *slog.Logger

	mu       sync.RWMutex
	t        Table
	inflight map[string]*atomic.Int64 // instance name → requests in flight
	crowdState
	proxy *http.Transport
	fresh *http.Transport // no keep-alive (Instance.FreshConns)

	seenMu sync.Mutex
	seen   map[string]time.Time // env → last request

	metaMu sync.Mutex
	metas  map[string]releaseMeta // release dir → its assets.json and pages.json
	// served: the release dirs ServeAsset may read (live releases and
	// those retired within AssetsKept, as of the last Set); only these
	// are cached.
	served map[string]bool

	streamMu sync.Mutex
	streams  map[io.Closer]struct{} // upgraded connections (WebSockets) to apps
}

// New returns an empty switchboard: every request is a 404 until Set.
func New(ctl Control, log *slog.Logger) *Board {
	if log == nil {
		log = slog.Default()
	}
	b := &Board{ctl: ctl, log: log, inflight: map[string]*atomic.Int64{}, seen: map[string]time.Time{}, metas: map[string]releaseMeta{},
		streams: map[io.Closer]struct{}{}, crowdState: crowdState{crowds: map[string]*crowd{}, lineWait: lineWait}}
	// Each request names its app's cgroup (serveApp); the dialer checks
	// every new connection against it.
	d := &peer.Dialer{Dialer: net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}}
	b.proxy = &http.Transport{
		DialContext:           d.DialContext,
		MaxIdleConns:          1024,
		MaxIdleConnsPerHost:   128,
		IdleConnTimeout:       upstreamIdle,
		ResponseHeaderTimeout: 0, // apps may stream
		ForceAttemptHTTP2:     false,
	}
	b.fresh = b.proxy.Clone()
	b.fresh.DisableKeepAlives = true
	return b
}

// Set switches to a new table. Selection and counting (admit) happen
// under the same lock, so once Set returns no new request lands on an
// instance the table no longer has. Counters of instances still busy are
// kept until they drain.
func (b *Board) Set(t Table) {
	hosts := make(map[string][]Route, len(t.Hosts))
	for h, rs := range t.Hosts {
		rs = append([]Route(nil), rs...)
		sort.SliceStable(rs, func(i, j int) bool { return len(rs[i].Prefix) > len(rs[j].Prefix) })
		hosts[h] = rs
	}
	t.Hosts = hosts
	if t.Envs == nil {
		t.Envs = map[string]*Env{}
	}
	live := map[string]bool{}
	served := map[string]bool{}
	for _, e := range t.Envs {
		for _, in := range e.Instances {
			live[in.Name] = true
		}
		if e.Assets == "" {
			continue
		}
		if e.Live != "" {
			served[filepath.Join(e.Assets, e.Live)] = true
		}
		for _, rt := range e.Retired {
			if time.Since(rt.At) < AssetsKept {
				served[filepath.Join(e.Assets, rt.Deploy)] = true
			}
		}
	}
	b.mu.Lock()
	b.t = t
	for _, e := range t.Envs {
		for _, in := range e.Instances {
			if b.inflight[in.Name] == nil {
				b.inflight[in.Name] = &atomic.Int64{}
			}
		}
	}
	for name, n := range b.inflight {
		if !live[name] && n.Load() == 0 {
			delete(b.inflight, name)
		}
	}
	b.tableChanged()
	b.mu.Unlock()
	b.seenMu.Lock()
	for k := range b.seen {
		if t.Envs[k] == nil {
			delete(b.seen, k)
		}
	}
	b.seenMu.Unlock()
	b.metaMu.Lock()
	b.served = served
	for d := range b.metas {
		if !served[d] {
			delete(b.metas, d) // a retired release's pages map can be large
		}
	}
	b.metaMu.Unlock()
}

// Busy counts the requests in flight on the named instances.
func (b *Board) Busy(names []string) int64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var n int64
	for _, name := range names {
		if c := b.inflight[name]; c != nil {
			n += c.Load()
		}
	}
	return n
}

// Activity is when each environment last had a request reach one of its
// instances (or one ended). Requests the box answers itself (client
// assets, prerendered pages, bucket images, live progress) do not count:
// they never need the app awake.
func (b *Board) Activity() map[string]time.Time {
	b.seenMu.Lock()
	defer b.seenMu.Unlock()
	out := make(map[string]time.Time, len(b.seen))
	for k, t := range b.seen {
		out[k] = t
	}
	return out
}

func (b *Board) touch(env string) {
	now := time.Now()
	b.seenMu.Lock()
	b.seen[env] = now
	b.seenMu.Unlock()
}

func (b *Board) env(key string) *Env {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.t.Envs[key]
}

// lookup finds the environment serving host and path, and the route's path prefix.
func (b *Board) lookup(host, p string) (env, prefix string, ok bool) {
	b.mu.RLock()
	rs, ok := b.t.Hosts[host]
	if !ok && b.t.AppsDomain != "" {
		if label, rest, cut := strings.Cut(host, "."); cut && label != "" && slices.Contains(b.t.Aliases, rest) {
			rs = b.t.Hosts[label+"."+b.t.AppsDomain]
		}
	}
	b.mu.RUnlock()
	for _, r := range rs {
		if r.Prefix == "" || p == r.Prefix || strings.HasPrefix(p, r.Prefix+"/") {
			return r.Env, r.Prefix, true
		}
	}
	return "", "", false
}

// ServeHTTP is the switchboard's front door: it finds the app environment a
// request belongs to (by host and path, as the edge routed it), wakes it if
// it sleeps, and proxies to the least busy instance. Only requests that
// reach an instance count as activity (serveApp): a site whose visitors
// only load files the box serves (prerendered pages, client assets) can
// still sleep.
func (b *Board) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	began := time.Now()
	host := strings.ToLower(req.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	b.mu.RLock()
	live, gone := b.t.Gone[host]
	b.mu.RUnlock()
	if gone {
		serveGone(w, req, live)
		return
	}
	key, prefix, ok := b.lookup(host, req.URL.Path)
	if strings.HasPrefix(req.URL.Path, LivePrefix+"/") {
		b.ctl.Forward(w, req, key, prefix)
		return
	}
	if !ok {
		http.Error(w, "no app is served here", http.StatusNotFound)
		return
	}
	if WorkflowQueueRoute.MatchString(path.Clean(req.URL.Path)) {
		http.NotFound(w, req)
		return
	}
	st := b.env(key)
	if st != nil && !st.Stopped {
		// Client assets come from the box's copy of them; a sleeping app
		// need not wake for them.
		if b.ServeAsset(w, req, st, prefix) {
			return
		}
		b.mu.RLock()
		files := b.t.Files
		b.mu.RUnlock()
		if IsBucketImage(req, st.Project, prefix, files) {
			b.ctl.Forward(w, req, key, prefix)
			return
		}
	}
	if st != nil && !st.Stopped && (st.Sleeping || (st.Preview != "" && len(st.Instances) == 0)) {
		started, ok := b.startWaking(key, isWork(req.URL.Path, prefix))
		if !ok {
			serveBusy(w, req, host)
			return
		}
		woke, err := b.ctl.Wake(req.Context(), key)
		started()
		if err != nil {
			w.Header().Set("Retry-After", "5")
			w.Header().Set(boxError, "cannot-start")
			http.Error(w, "the app could not start: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		if woke {
			fb := &firstByte{ResponseWriter: w}
			b.serveApp(fb, req, key, prefix, host)
			if !fb.at.IsZero() {
				b.ctl.WokeFirstByte(key, math.Round(fb.at.Sub(began).Seconds()*1000)/1000)
			}
			return
		}
	}
	b.serveApp(w, req, key, prefix, host)
}

// serveGone answers a deploy address whose version was cleaned up.
func serveGone(w http.ResponseWriter, req *http.Request, live string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	accept := req.Header.Get("Accept")
	if strings.Contains(accept, "application/json") && !strings.Contains(accept, "text/html") {
		h.Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusGone)
		fmt.Fprintf(w, `{"code":"version_cleaned_up","detail":"This version was cleaned up. The live site is at %s.","live":%q}`+"\n", live, live)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusGone)
	if req.Method == http.MethodHead {
		return
	}
	link := "the app’s own address"
	if u, err := url.Parse(live); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
		link = `<a href="` + html.EscapeString(live) + `">` + html.EscapeString(strings.TrimPrefix(strings.TrimPrefix(live, "https://"), "http://")) + `</a>`
	}
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Version cleaned up</title>`+
		`<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"></head>`+
		`<body style="font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem">`+
		`<h1>This version was cleaned up</h1><p>The box keeps the last versions of an app; this one is older. The live site is at %s.</p></body></html>`, link)
}

// upstreamIdle is how long a connection to an app stays pooled unused. It
// is below the shortest keep-alive timeout of the servers apps run (Node's
// http and uvicorn close idle connections after 5s, Bun.serve after 10s):
// a connection the app closed while it sat in the pool would take the next
// request and fail it, and Go retries only requests without a body, so a
// POST after a quiet spell would get a 502. A new connection on localhost
// costs some 50µs.
const upstreamIdle = 4 * time.Second

// errTooLong ends a request that reached its app's time limit.
var errTooLong = errors.New("the request reached its time limit")

// serveApp proxies one request to an instance of the app environment. A
// request that reaches the app's time limit is answered 504, or cut if the
// response has begun (the client sees the stream end early).
func (b *Board) serveApp(w http.ResponseWriter, req *http.Request, key, prefix, host string) {
	place := b.admit(req.Context(), key, isWork(req.URL.Path, prefix))
	switch place.verdict {
	case tooBusy:
		serveBusy(w, req, host)
		return
	case visitorLeft:
		w.WriteHeader(statusVisitorLeft)
		return
	case noInstances:
		w.Header().Set(boxError, "no-instances")
		http.Error(w, "this app has no running instances right now", http.StatusServiceUnavailable)
		return
	}
	st, in := place.st, place.in
	defer place.done()
	b.touch(key)
	defer b.touch(key) // a long request keeps it awake until it ends
	var limit time.Duration
	ctx := peer.WithOwner(req.Context(), st.Cgroup)
	if st.Timeout > 0 {
		limit = st.Timeout
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, limit, errTooLong)
		defer cancel()
	}
	req = req.WithContext(ctx)
	var sent *visitorBody
	if req.Body != nil && req.Body != http.NoBody {
		sent = &visitorBody{ReadCloser: req.Body}
		req.Body = sent
	}
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(in.Port)}
	transport := b.proxy
	if in.FreshConns {
		transport = b.fresh
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			// The edge already set the client's forwarding headers: pass them on as they are.
			for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-Port"} {
				if v := pr.In.Header.Values(h); len(v) > 0 {
					pr.Out.Header[h] = v
				}
			}
			if tp := traceparent(pr.In.Header); tp != "" {
				pr.Out.Header.Set("Traceparent", tp)
			}
			// The edge compresses (zstd or gzip, as the client takes it), so
			// apps need not: no CPU spent twice, and no gzip-only response
			// where the client takes zstd. One an app compresses anyway
			// passes through as it is.
			pr.Out.Header.Set("Accept-Encoding", "identity")
		},
		Transport:  transport,
		BufferPool: &copyBuffers,

		FlushInterval: -1,
		ModifyResponse: func(res *http.Response) error {
			if worksNoMore(res) {
				place.leave()
			}
			if res.StatusCode == http.StatusSwitchingProtocols {
				if c, ok := res.Body.(io.ReadWriteCloser); ok {
					res.Body = b.stream(c)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			if errors.Is(context.Cause(req.Context()), errTooLong) {
				w.Header().Set(boxError, "time-limit")
				http.Error(w, tooLong(limit), http.StatusGatewayTimeout)
				return
			}
			// The visitor closed the page or lost their connection: nobody
			// reads this answer, and the app did nothing wrong.
			if errors.Is(context.Cause(req.Context()), context.Canceled) || sent != nil && sent.broke.Load() {
				w.WriteHeader(statusVisitorLeft)
				return
			}
			var fe *peer.ForeignError
			if errors.As(err, &fe) {
				b.log.Warn("switchboard: an app's port is answered by another project's process", "host", req.Host, "addr", fe.Addr, "project", st.Project)
			}
			w.Header().Set(boxError, "no-answer")
			http.Error(w, "the app did not answer: "+err.Error(), http.StatusBadGateway)
		},
	}
	defer func() { // also when a response under way is cut (a panic that aborts it)
		if errors.Is(context.Cause(req.Context()), errTooLong) {
			b.log.Info("switchboard: request reached its time limit", "host", req.Host, "path", req.URL.Path, "limit", limit, "request_id", req.Header.Get("X-Request-Id"))
		}
	}()
	rp.ServeHTTP(w, req)
}

// stream counts an upgraded connection until it closes (CloseStreams).
func (b *Board) stream(c io.ReadWriteCloser) io.ReadWriteCloser {
	s := &streamConn{ReadWriteCloser: c, b: b}
	b.streamMu.Lock()
	b.streams[s] = struct{}{}
	b.streamMu.Unlock()
	return s
}

type streamConn struct {
	io.ReadWriteCloser
	b    *Board
	once sync.Once
}

func (s *streamConn) Close() error {
	s.once.Do(func() {
		s.b.streamMu.Lock()
		delete(s.b.streams, s)
		s.b.streamMu.Unlock()
	})
	return s.ReadWriteCloser.Close()
}

// CloseStreams ends every WebSocket (any upgraded connection) to an app:
// the edge stopping (its config reloads keep them, see the edge's proxy).
// Requests under way are left to finish.
func (b *Board) CloseStreams() {
	b.streamMu.Lock()
	all := make([]io.Closer, 0, len(b.streams))
	for s := range b.streams {
		all = append(all, s)
	}
	b.streamMu.Unlock()
	for _, s := range all {
		_ = s.Close()
	}
}

// copyBuffers are the 32 KiB buffers responses are copied through, reused
// rather than allocated for every response.
var copyBuffers = bufferPool{sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}}

type bufferPool struct{ p sync.Pool }

func (b *bufferPool) Get() []byte  { return *b.p.Get().(*[]byte) }
func (b *bufferPool) Put(x []byte) { b.p.Put(&x) }

// statusVisitorLeft is what the access log shows for a request the visitor
// gave up on before the app answered (nginx's 499).
const statusVisitorLeft = 499

// visitorBody notes when a visitor's connection broke while they were still
// sending.
type visitorBody struct {
	io.ReadCloser
	broke atomic.Bool
}

func (b *visitorBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF && !errors.Is(err, http.ErrBodyReadAfterClose) {
		b.broke.Store(true)
	}
	return n, err
}

// boxError marks an answer the box gave because the app couldn't, for the
// access log (edgelog.BoxErrorHeader): the app may answer 502 itself.
const boxError = "X-Tiffin-Error"

func tooLong(limit time.Duration) string {
	return fmt.Sprintf("the app took longer than its time limit for one request (%s), so the box stopped waiting. "+
		"Make the request shorter (a queue job or a workflow can run longer), or raise the limit in tiffin.config.ts: timeoutSeconds (up to 86400).\n", limit)
}

// traceparent starts the request's trace with the edge's request ID as its
// trace ID (W3C trace context), so an app's OpenTelemetry spans and the
// request's access log line share one ID. A request that carries its own
// trace context keeps it.
func traceparent(h http.Header) string {
	if h.Get("Traceparent") != "" {
		return ""
	}
	id := strings.ReplaceAll(h.Get("X-Request-Id"), "-", "")
	if len(id) != 32 || strings.Trim(strings.ToLower(id), "0123456789abcdef") != "" || strings.Trim(id, "0") == "" {
		return ""
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "00-" + strings.ToLower(id) + "-" + hex.EncodeToString(b[:]) + "-01"
}

// NextImagePath is Next.js's image optimizer, which next/image's default
// loader points every image at (/_next/image?url=<src>&w=&q=).
const NextImagePath = "/_next/image"

// IsBucketImage reports whether req asks Next.js's image optimizer for a
// file in the project's own buckets (files.<domain>/<project>/...): the
// box answers those with its image transforms (the app cannot fetch them).
func IsBucketImage(req *http.Request, project, prefix, files string) bool {
	if files == "" || (req.Method != http.MethodGet && req.Method != http.MethodHead) || strings.TrimPrefix(req.URL.Path, prefix) != NextImagePath {
		return false
	}
	src, err := url.Parse(req.URL.Query().Get("url"))
	if err != nil || !src.IsAbs() {
		return false
	}
	f, err := url.Parse(files)
	return err == nil && src.Scheme == f.Scheme && strings.EqualFold(src.Host, f.Host) && strings.HasPrefix(src.Path, "/"+project+"/")
}

// firstByte notes when a response's first byte went out.
type firstByte struct {
	http.ResponseWriter
	at time.Time
}

func (f *firstByte) WriteHeader(code int) {
	if f.at.IsZero() {
		f.at = time.Now()
	}
	f.ResponseWriter.WriteHeader(code)
}

func (f *firstByte) Write(b []byte) (int, error) {
	if f.at.IsZero() {
		f.at = time.Now()
	}
	return f.ResponseWriter.Write(b)
}

func (f *firstByte) Unwrap() http.ResponseWriter { return f.ResponseWriter }
