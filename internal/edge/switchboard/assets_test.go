package switchboard

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestServeFileStaysInside(t *testing.T) {
	www := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("secret"), 0o644)
	os.MkdirAll(filepath.Join(www, "assets"), 0o755)
	os.WriteFile(filepath.Join(www, "assets", "a.js"), []byte("js"), 0o644)
	os.Symlink(outside, filepath.Join(www, "assets", "leak.js"))
	os.Symlink("a.js", filepath.Join(www, "assets", "b.js"))
	get := func(p string) (bool, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		ok := serveFile(w, httptest.NewRequest("GET", p, nil), www, p, true)
		return ok, w
	}
	if ok, w := get("/assets/a.js"); !ok || w.Body.String() != "js" || !strings.Contains(w.Header().Get("Content-Type"), "javascript") ||
		w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("a.js: %v %v %q", ok, w.Header(), w.Body)
	}
	if ok, _ := get("/assets/leak.js"); ok {
		t.Fatal("a link out of the directory must not be followed")
	}
	if ok, w := get("/assets/b.js"); !ok || w.Body.String() != "js" {
		t.Fatal("a link inside the directory is fine")
	}
	if ok, _ := get("/assets"); ok {
		t.Fatal("directories are not served")
	}
}

// writeRelease lays out an extracted release as the runtime leaves it.
func writeRelease(t *testing.T, dir string, meta string, files map[string]string) {
	t.Helper()
	for p, b := range files {
		f := filepath.Join(dir, "www", p)
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "assets.json"), []byte(meta), 0o644)
}

func TestServeAssetAcrossReleases(t *testing.T) {
	b := New(nil, nil)
	base := t.TempDir()
	next := `[{"dir":".next/static","path":"/_next/static","immutable":["/_next/static/"]},{"dir":"public","path":"/","liveOnly":true}]`
	writeRelease(t, filepath.Join(base, "dep_1"), next, map[string]string{"_next/static/chunks/old.js": "old", "robots.txt": "v1", "gone.txt": "v1"})
	writeRelease(t, filepath.Join(base, "dep_2"), next, map[string]string{"_next/static/chunks/new.js": "new", "robots.txt": "v2"})
	st := &Env{Project: "shop", App: "web", Live: "dep_2", Assets: base, Retired: []Retired{{Deploy: "dep_1", At: time.Now()}}}
	get := func(method, p, prefix string) (bool, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		return b.ServeAsset(w, httptest.NewRequest(method, p, nil), st, prefix), w
	}
	for _, c := range []struct {
		method, path, prefix, body, cache string
	}{
		{"GET", "/_next/static/chunks/new.js", "", "new", "immutable"},
		{"GET", "/_next/static/chunks/old.js", "", "old", "immutable"}, // a page of dep_1 still finds it
		{"GET", "/robots.txt", "", "v2", "must-revalidate"},
		{"HEAD", "/robots.txt", "", "", "must-revalidate"},
		{"GET", "/gone.txt", "", "-", ""},                    // public files are the live release's only
		{"GET", "/_next/static/chunks/nope.js", "", "-", ""}, // the app says 404
		{"POST", "/robots.txt", "", "-", ""},
		{"GET", "/", "", "-", ""},
		{"GET", "/shop/robots.txt", "/shop", "v2", "must-revalidate"},
	} {
		ok, w := get(c.method, c.path, c.prefix)
		if c.body == "-" {
			if ok {
				t.Errorf("%s %s: served, want it passed to the app", c.method, c.path)
			}
			continue
		}
		if !ok || w.Body.String() != c.body || !strings.Contains(w.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s %s: %v %q %q", c.method, c.path, ok, w.Body.String(), w.Header().Get("Cache-Control"))
		}
	}
	// A conditional request for an unchanged file is a 304.
	_, w := get("GET", "/robots.txt", "")
	req := httptest.NewRequest("GET", "/robots.txt", nil)
	req.Header.Set("If-None-Match", w.Header().Get("ETag"))
	w2 := httptest.NewRecorder()
	if b.ServeAsset(w2, req, st, ""); w2.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", w2.Code)
	}
	// A tab brought back days later still finds them; after AssetsKept they
	// are gone from serving.
	st.Retired[0].At = time.Now().Add(-6 * 24 * time.Hour)
	if ok, _ := get("GET", "/_next/static/chunks/old.js", ""); !ok {
		t.Error("a release retired six days ago no longer serves its hashed files")
	}
	st.Retired[0].At = time.Now().Add(-AssetsKept - time.Minute)
	if ok, _ := get("GET", "/_next/static/chunks/old.js", ""); ok {
		t.Error("a release retired longer ago than AssetsKept still serves")
	}
}

// With deploymentId set, every Next.js build has the same build id, so
// /_next/static/<build id>/_buildManifest.js keeps its path across deploys
// while its content changes; pages ask for it with ?dpl=<deploy>. Each
// release answers for its own deploy, and a dpl the box does not know (or a
// public file, the live release's only) falls back to the usual order.
func TestServeAssetFollowsDeploymentID(t *testing.T) {
	b := New(nil, nil)
	base := t.TempDir()
	next := `[{"dir":".next/static","path":"/_next/static","immutable":["/_next/static/"]},{"dir":"public","path":"/","liveOnly":true}]`
	man := "_next/static/build-TfctsWXpff2fKS/_buildManifest.js"
	writeRelease(t, filepath.Join(base, "dep_1"), next, map[string]string{man: "routes of 1", "robots.txt": "v1"})
	writeRelease(t, filepath.Join(base, "dep_2"), next, map[string]string{man: "routes of 2", "robots.txt": "v2"})
	st := &Env{Project: "shop", App: "web", Live: "dep_2", Assets: base, Retired: []Retired{{Deploy: "dep_1", At: time.Now()}}}
	get := func(p string) string {
		w := httptest.NewRecorder()
		if !b.ServeAsset(w, httptest.NewRequest("GET", p, nil), st, "") {
			return "-"
		}
		return w.Body.String()
	}
	for p, want := range map[string]string{
		"/" + man + "?dpl=dep_1":   "routes of 1",
		"/" + man + "?dpl=dep_2":   "routes of 2",
		"/" + man:                  "routes of 2",
		"/" + man + "?dpl=mine":    "routes of 2", // an app's own deploymentId
		"/robots.txt?dpl=dep_1":    "v2",          // public/ stays live-only
		"/_next/static/x.js?dpl=a": "-",
	} {
		if got := get(p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
	// Past the day an earlier release is kept, its dpl gets the live copy.
	st.Retired[0].At = time.Now().Add(-AssetsKept - time.Minute)
	if got := get("/" + man + "?dpl=dep_1"); got != "routes of 2" {
		t.Errorf("expired release: %q", got)
	}
}

// Next.js 16.3+ immutable assets load without ?dpl from one shared path: a
// chunk two releases have is the live one's, a chunk only the retired
// release has is still found for a day; build manifests (with ?dpl) too.
// Nuxt's build manifest keeps its name, so it is revalidated and live only.
func TestServeAssetImmutableAndExceptions(t *testing.T) {
	b := New(nil, nil)
	base := t.TempDir()
	next := `[{"dir":".next/static","path":"/_next/static","immutable":["/_next/static/"]},{"dir":"public","path":"/","liveOnly":true}]`
	writeRelease(t, filepath.Join(base, "dep_1"), next, map[string]string{"_next/static/immutable/chunks/0cz1d0mv5g_q7.js": "same", "_next/static/immutable/chunks/1rj7ns8rte9vc.js": "only in 1"})
	writeRelease(t, filepath.Join(base, "dep_2"), next, map[string]string{"_next/static/immutable/chunks/0cz1d0mv5g_q7.js": "same", "_next/static/immutable/chunks/22i43cg4l4-dq.js": "only in 2"})
	nuxt := `[{"dir":".output/public","path":"/","immutable":["/_nuxt/","/_fonts/","!/_nuxt/builds/latest.json"]}]`
	writeRelease(t, filepath.Join(base, "nux_1"), nuxt, map[string]string{"_nuxt/B1x9Qa2c.js": "old chunk", "_nuxt/builds/latest.json": `{"id":"1"}`, "_nuxt/builds/meta/1.json": "{}"})
	writeRelease(t, filepath.Join(base, "nux_2"), nuxt, map[string]string{"_nuxt/C2y8Rb3d.js": "chunk", "_nuxt/builds/latest.json": `{"id":"2"}`, "_fonts/inter-4a2b9c1d.woff2": "font"})
	st := &Env{Live: "dep_2", Assets: base, Retired: []Retired{{Deploy: "dep_1", At: time.Now()}}}
	nst := &Env{Live: "nux_2", Assets: base, Retired: []Retired{{Deploy: "nux_1", At: time.Now()}}}
	for _, c := range []struct {
		st                *Env
		path, body, cache string
	}{
		{st, "/_next/static/immutable/chunks/0cz1d0mv5g_q7.js", "same", "immutable"},
		{st, "/_next/static/immutable/chunks/22i43cg4l4-dq.js", "only in 2", "immutable"},
		{st, "/_next/static/immutable/chunks/1rj7ns8rte9vc.js", "only in 1", "immutable"},
		{nst, "/_nuxt/C2y8Rb3d.js", "chunk", "immutable"},
		{nst, "/_nuxt/B1x9Qa2c.js", "old chunk", "immutable"},
		{nst, "/_fonts/inter-4a2b9c1d.woff2", "font", "immutable"},
		{nst, "/_nuxt/builds/latest.json", `{"id":"2"}`, "public, max-age=0, must-revalidate"},
		{nst, "/_nuxt/builds/meta/1.json", "{}", "immutable"}, // named by build ID
	} {
		w := httptest.NewRecorder()
		ok := b.ServeAsset(w, httptest.NewRequest("GET", c.path, nil), c.st, "")
		if !ok || w.Body.String() != c.body || !strings.Contains(w.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s: %v %q %q", c.path, ok, w.Body.String(), w.Header().Get("Cache-Control"))
		}
	}
	// With latest.json gone from the live release, the retired one's is not served.
	os.Remove(filepath.Join(base, "nux_2", "www", "_nuxt", "builds", "latest.json"))
	if b.ServeAsset(httptest.NewRecorder(), httptest.NewRequest("GET", "/_nuxt/builds/latest.json", nil), nst, "") {
		t.Error("an earlier release's latest.json was served")
	}
}

func TestPrecompressedAssets(t *testing.T) {
	b := New(nil, nil)
	base := t.TempDir()
	dir := filepath.Join(base, "dep_1")
	js := strings.Repeat("console.log('hello from a chunk');\n", 200)
	writeRelease(t, dir, `[{"dir":".next/static","path":"/_next/static","immutable":["/_next/static/"]}]`,
		map[string]string{"_next/static/chunks/a.js": js, "_next/static/chunks/tiny.js": "x()", "_next/static/media/f.woff2": js})
	if _, err := Precompress(filepath.Join(dir, "www")); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{"chunks/a.js.zst": true, "chunks/a.js.gz": true, "chunks/tiny.js.gz": false, "media/f.woff2.gz": false} {
		if got := exists(filepath.Join(dir, "www", "_next", "static", f)); got != want {
			t.Errorf("%s written: %v, want %v", f, got, want)
		}
	}
	st := &Env{Project: "shop", App: "web", Live: "dep_1", Assets: base}
	for _, c := range []struct{ ae, enc string }{
		{"gzip, deflate, br, zstd", "zstd"}, {"gzip", "gzip"}, {"zstd;q=0, gzip", "gzip"}, {"", ""}, {"br", ""},
	} {
		req := httptest.NewRequest("GET", "/_next/static/chunks/a.js", nil)
		req.Header.Set("Accept-Encoding", c.ae)
		w := httptest.NewRecorder()
		if !b.ServeAsset(w, req, st, "") {
			t.Fatal("not served")
		}
		h := w.Header()
		if h.Get("Content-Encoding") != c.enc || h.Get("Vary") != "Accept-Encoding" || !strings.HasPrefix(h.Get("Content-Type"), "text/javascript") {
			t.Errorf("Accept-Encoding %q: encoding %q vary %q type %q", c.ae, h.Get("Content-Encoding"), h.Get("Vary"), h.Get("Content-Type"))
		}
		body := w.Body.Bytes()
		switch c.enc {
		case "gzip":
			zr, _ := gzip.NewReader(bytes.NewReader(body))
			body, _ = io.ReadAll(zr)
		case "zstd":
			zr, _ := zstd.NewReader(nil)
			body, _ = zr.DecodeAll(body, nil)
		}
		if string(body) != js {
			t.Errorf("Accept-Encoding %q: the body does not decode to the file", c.ae)
		}
	}
}

func TestTraceparentFromRequestID(t *testing.T) {
	h := http.Header{"X-Request-Id": {"0B7C4E2A-9F1D-4C3B-8A6E-2D5F7E9A1B3C"}}
	tp := traceparent(h)
	if !regexp.MustCompile(`^00-0b7c4e2a9f1d4c3b8a6e2d5f7e9a1b3c-[0-9a-f]{16}-01$`).MatchString(tp) {
		t.Fatalf("traceparent %q", tp)
	}
	h.Set("Traceparent", "00-11111111111111111111111111111111-2222222222222222-01")
	if traceparent(h) != "" {
		t.Fatal("a request's own trace context is kept")
	}
	for _, id := range []string{"", "abc", "00000000-0000-0000-0000-000000000000", "zz7c4e2a-9f1d-4c3b-8a6e-2d5f7e9a1b3c"} {
		if tp := traceparent(http.Header{"X-Request-Id": {id}}); tp != "" {
			t.Fatalf("request ID %q gave %q", id, tp)
		}
	}
}

// Prerendered pages are found once, at extraction, and answered at the
// paths the frameworks' own servers answer them at, from the live release.
func TestPrerenderedPages(t *testing.T) {
	www := t.TempDir()
	for f, b := range map[string]string{"index.html": "home", "about/index.html": "about", "blog.html": "blog flat", "blog/index.html": "blog dir",
		"404.html": "nope", "_shell.html": "shell", "assets/x.html": "hashed dir", "robots.txt": "r", "sub/deep/index.html": "deep"} {
		os.MkdirAll(filepath.Dir(filepath.Join(www, f)), 0o755)
		os.WriteFile(filepath.Join(www, f), []byte(b), 0o644)
	}
	dirs := []AssetDir{{Dir: ".output/public", Path: "/", Immutable: []string{"/assets/"}, Pages: true}}
	got := Pages(www, dirs)
	want := map[string]string{"/": "index.html", "/about": "about/index.html", "/about/": "about/index.html", "/blog": "blog.html", "/blog/": "blog/index.html",
		"/sub/deep": "sub/deep/index.html", "/sub/deep/": "sub/deep/index.html"}
	if len(got) != len(want) {
		t.Fatalf("pages: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if p := Pages(www, []AssetDir{{Dir: "public", Path: "/"}}); len(p) != 0 {
		t.Errorf("a folder without Pages has pages: %v", p)
	}

	b := New(nil, nil)
	base := t.TempDir()
	meta := `[{"dir":".output/public","path":"/","immutable":["/assets/"],"pages":true}]`
	writeRelease(t, filepath.Join(base, "dep_1"), meta, map[string]string{"old.html": "old page"})
	os.WriteFile(filepath.Join(base, "dep_1", PagesFile), []byte(`{"/old":"old.html"}`), 0o644)
	writeRelease(t, filepath.Join(base, "dep_2"), meta, map[string]string{"index.html": "home", "about/index.html": "about"})
	os.WriteFile(filepath.Join(base, "dep_2", PagesFile), []byte(`{"/":"index.html","/about":"about/index.html","/about/":"about/index.html"}`), 0o644)
	st := &Env{Live: "dep_2", Assets: base, Retired: []Retired{{Deploy: "dep_1", At: time.Now()}}}
	for _, c := range []struct{ method, path, prefix, body string }{
		{"GET", "/", "", "home"},
		{"GET", "/about", "", "about"},
		{"GET", "/about/", "", "about"},
		{"HEAD", "/about", "", ""},
		{"GET", "/shop", "/shop", "home"},
		{"GET", "/shop/about", "/shop", "about"},
		{"GET", "/old", "", "-"},            // pages are the live release's only
		{"GET", "/about//", "", "-"},        // not a clean path
		{"GET", "/nope/", "", "-"},          // the app's
		{"POST", "/about", "", "-"},         // only reads
		{"GET", "/contact", "", "-"},        // no file: the app's
		{"GET", "/about/../about", "", "-"}, // never cleaned for the app
	} {
		w := httptest.NewRecorder()
		ok := b.ServeAsset(w, httptest.NewRequest(c.method, c.path, nil), st, c.prefix)
		if c.body == "-" {
			if ok {
				t.Errorf("%s %s: served %q, want it passed to the app", c.method, c.path, w.Body.String())
			}
			continue
		}
		if !ok || w.Body.String() != c.body || w.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Errorf("%s %s: %v %q %v", c.method, c.path, ok, w.Body.String(), w.Header())
		}
	}
}

// Precompression is bounded: a file over the cap, or past the budget,
// stays as it is, and a link the build left at a copy's name is replaced,
// never written through.
func TestPrecompressIsBounded(t *testing.T) {
	defer func(m, b int64) { maxPrecompress, precompressBudget = m, b }(maxPrecompress, precompressBudget)
	maxPrecompress, precompressBudget = 64<<10, 100<<10
	dir := t.TempDir()
	text := func(n int) []byte { return bytes.Repeat([]byte("let a = 1;\n"), n/11) }
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{"big.js": text(80 << 10), "a.js": text(60 << 10), "b.js": text(60 << 10)} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "a.js.gz")); err != nil {
		t.Fatal(err)
	}
	n, err := Precompress(dir)
	if err != nil || n != 1 {
		t.Fatalf("compressed %d: %v", n, err)
	}
	if exists(filepath.Join(dir, "big.js.zst")) {
		t.Error("a file over the cap was compressed")
	}
	if got, _ := os.ReadFile(outside); string(got) != "keep" {
		t.Errorf("wrote through a link: %q", got)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "a.js.gz")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("a.js.gz: %v %v", fi, err)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".precompress-") {
			t.Errorf("left %s", e.Name())
		}
	}
}

// What serving reads from each release (its pages map can be large) is
// kept only for releases the table still serves from: the live ones and
// those retired within AssetsKept.
func TestReleaseMetaKeptOnlyWhileServed(t *testing.T) {
	b := New(nil, nil)
	base := t.TempDir()
	meta := `[{"dir":"public","path":"/","immutable":["/assets/"],"pages":true}]`
	for _, id := range []string{"dep_1", "dep_2", "dep_3"} {
		writeRelease(t, filepath.Join(base, id), meta, map[string]string{"index.html": id})
		os.WriteFile(filepath.Join(base, id, PagesFile), []byte(`{"/":"index.html"}`), 0o644)
	}
	cached := func() map[string]bool {
		b.metaMu.Lock()
		defer b.metaMu.Unlock()
		out := map[string]bool{}
		for d := range b.metas {
			out[filepath.Base(d)] = true
		}
		return out
	}
	set := func(live string, retired ...Retired) *Env {
		st := &Env{Project: "shop", App: "web", Live: live, Assets: base, Retired: retired}
		b.Set(Table{Envs: map[string]*Env{"shop/web": st}})
		return st
	}
	read := func(st *Env) {
		w := httptest.NewRecorder()
		b.ServeAsset(w, httptest.NewRequest("GET", "/assets/x.js", nil), st, "")
	}
	read(set("dep_2", Retired{Deploy: "dep_1", At: time.Now()}))
	if c := cached(); !c["dep_1"] || !c["dep_2"] || len(c) != 2 {
		t.Fatalf("live and retired releases not cached: %v", c)
	}
	// dep_1 retired longer ago than AssetsKept: it goes; dep_2 (retired now) stays.
	read(set("dep_3", Retired{Deploy: "dep_2", At: time.Now()}, Retired{Deploy: "dep_1", At: time.Now().Add(-AssetsKept - time.Minute)}))
	if c := cached(); c["dep_1"] || !c["dep_2"] || !c["dep_3"] {
		t.Fatalf("after a deploy: %v", c)
	}
	// A request for a release the table no longer has (a stale table) is
	// answered but not kept.
	read(&Env{Live: "dep_1", Assets: base})
	if c := cached(); c["dep_1"] {
		t.Fatalf("a release the table does not serve was cached: %v", c)
	}
}

// Only requests that reach an instance are activity: a prerendered page or
// a client asset the board answers itself never needs the app awake, so it
// must not keep the app from sleeping.
func TestActivityCountsRequestsThatReachTheApp(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "app") }))
	t.Cleanup(app.Close)
	base := t.TempDir()
	meta := `[{"dir":"dist/client","path":"/","immutable":["/_astro/"],"pages":true}]`
	writeRelease(t, filepath.Join(base, "dep_1"), meta, map[string]string{"about/index.html": "about", "_astro/a.js": "js"})
	os.WriteFile(filepath.Join(base, "dep_1", PagesFile), []byte(`{"/about":"about/index.html","/about/":"about/index.html"}`), 0o644)
	b := New(nil, nil)
	b.Set(Table{
		Hosts: map[string][]Route{"app.test": {{Env: "p/a"}}},
		Envs: map[string]*Env{"p/a": {Project: "p", App: "a", Live: "dep_1", Assets: base,
			Instances: []Instance{{Name: "p-a-1", Port: portOf(t, app.Listener.Addr().String())}}}},
	})
	get := func(p string) string {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://app.test"+p, nil)
		b.ServeHTTP(w, req)
		return w.Body.String()
	}
	for _, p := range []string{"/about", "/_astro/a.js"} {
		if got := get(p); got == "app" || got == "" {
			t.Fatalf("%s: %q, want the board's file", p, got)
		}
		if _, ok := b.Activity()["p/a"]; ok {
			t.Fatalf("%s, answered by the board, counted as activity", p)
		}
	}
	before := time.Now()
	if got := get("/contact"); got != "app" {
		t.Fatalf("/contact: %q", got)
	}
	if at, ok := b.Activity()["p/a"]; !ok || at.Before(before) {
		t.Fatalf("a request that reached the app is not activity: %v %v", at, ok)
	}
}

// A .br copy the build wrote is served to a client that takes Brotli and not
// zstd; a client that takes zstd keeps getting the box's zstd copy, and a
// file with no .br copy falls back as before.
func TestBuildBrotliCopyIsServed(t *testing.T) {
	b := New(nil, nil)
	base := t.TempDir()
	dir := filepath.Join(base, "dep_1")
	js := strings.Repeat("console.log('hello from a chunk');\n", 200)
	writeRelease(t, dir, `[{"dir":"build/client","path":"/","immutable":["/_app/immutable/"]}]`,
		map[string]string{"_app/immutable/a.js": js, "_app/immutable/b.js": js})
	if _, err := Precompress(filepath.Join(dir, "www")); err != nil {
		t.Fatal(err)
	}
	// The build's own Brotli copy: marker bytes stand in for a Brotli stream.
	if err := os.WriteFile(filepath.Join(dir, "www", "_app/immutable/a.js.br"), []byte("BROTLI-BYTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &Env{Project: "shop", App: "web", Live: "dep_1", Assets: base}
	get := func(file, ae string, rng string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/_app/immutable/"+file, nil)
		req.Header.Set("Accept-Encoding", ae)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		if !b.ServeAsset(w, req, st, "") {
			t.Fatal("not served")
		}
		return w
	}
	for _, c := range []struct{ file, ae, enc string }{
		{"a.js", "gzip, deflate, br", "br"},
		{"a.js", "gzip, deflate, br, zstd", "zstd"},
		{"a.js", "br;q=0, gzip", "gzip"},
		{"b.js", "gzip, br", "gzip"}, // no .br copy
	} {
		w := get(c.file, c.ae, "")
		if got := w.Header().Get("Content-Encoding"); got != c.enc || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s with %q: encoding %q vary %q, want %q", c.file, c.ae, got, w.Header().Get("Vary"), c.enc)
		}
	}
	w := get("a.js", "br", "")
	if w.Body.String() != "BROTLI-BYTES" || !strings.HasSuffix(w.Header().Get("ETag"), `-br"`) || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("br response: body %q etag %q cache %q", w.Body.String(), w.Header().Get("ETag"), w.Header().Get("Cache-Control"))
	}
	etag := w.Header().Get("ETag")
	if etag == get("a.js", "zstd", "").Header().Get("ETag") {
		t.Error("the br and zstd representations share an ETag")
	}
	// Ranges address the encoded bytes, as for the other copies.
	if r := get("a.js", "br", "bytes=0-5"); r.Code != http.StatusPartialContent || r.Body.String() != "BROTLI" || r.Header().Get("Content-Encoding") != "br" {
		t.Errorf("range: %d %q %q", r.Code, r.Body.String(), r.Header().Get("Content-Encoding"))
	}
	req := httptest.NewRequest("GET", "/_app/immutable/a.js", nil)
	req.Header.Set("Accept-Encoding", "br")
	req.Header.Set("If-None-Match", etag)
	w2 := httptest.NewRecorder()
	b.ServeAsset(w2, req, st, "")
	if w2.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d, want 304", w2.Code)
	}
}

// ?dpl= reorders releases only; it never changes where a release's files
// are. An Astro app with its own outDir (build/client) and a SvelteKit app
// (build/client, /_app/immutable/) still get their hashed files and
// prerendered pages with any dpl, the deploy's own, another or none.
func TestServeAssetDplWithOwnOutDir(t *testing.T) {
	b := New(nil, nil)
	for _, c := range []struct{ name, meta, hashed string }{
		{"astro", `[{"dir":"build/client","path":"/","immutable":["/_astro/"],"pages":true}]`, "_astro/a.js"},
		{"sveltekit", `[{"dir":"build/client","path":"/","immutable":["/_app/immutable/"],"pages":true}]`, "_app/immutable/a.js"},
	} {
		base := t.TempDir()
		writeRelease(t, filepath.Join(base, "dep_1"), c.meta, map[string]string{c.hashed: "old chunk"})
		writeRelease(t, filepath.Join(base, "dep_2"), c.meta, map[string]string{c.hashed: "new chunk", "favicon.svg": "icon"})
		st := &Env{Project: "shop", App: "web", Live: "dep_2", Assets: base, Retired: []Retired{{Deploy: "dep_1", At: time.Now()}}}
		get := func(p string) string {
			w := httptest.NewRecorder()
			if !b.ServeAsset(w, httptest.NewRequest("GET", p, nil), st, "") {
				return "-"
			}
			return w.Body.String()
		}
		for p, want := range map[string]string{
			"/" + c.hashed:                "new chunk",
			"/" + c.hashed + "?dpl=dep_2": "new chunk",
			"/" + c.hashed + "?dpl=dep_1": "old chunk",
			"/" + c.hashed + "?dpl=nope":  "new chunk",
			"/favicon.svg?dpl=dep_1":      "icon",
		} {
			if got := get(p); got != want {
				t.Errorf("%s %s: %q, want %q", c.name, p, got, want)
			}
		}
	}
}
