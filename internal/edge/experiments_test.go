package edge

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExperiments(t *testing.T) {
	price := Experiment{Round: 12, Key: "price", Versions: []string{"a", "b"}, Seed: "00112233445566778899aabbccddeeff"}
	type got struct {
		w        *httptest.ResponseRecorder
		app      string // what the app was told
		stripped bool   // the app saw no conditional or compressed request
	}
	run := func(e Experiment, path, ip string, hdr map[string]string, body, ctype string) got {
		h := &ExperimentsHandler{Experiments: []Experiment{e}}
		r := httptest.NewRequest(http.MethodGet, "https://shop.example.com"+path, nil)
		r.RemoteAddr = ip + ":5555"
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Accept-Encoding", "br")
		r.Header.Set("If-None-Match", `"x"`)
		r.Header.Set(ExperimentsHeader, "price=spoofed")
		r.Header.Set("User-Agent", "Chrome")
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		g := got{w: httptest.NewRecorder()}
		if err := h.ServeHTTP(g.w, r, nextFunc(func(w http.ResponseWriter, r *http.Request) error {
			g.app = r.Header.Get(ExperimentsHeader)
			g.stripped = r.Header.Get("If-None-Match") == "" && r.Header.Get("Accept-Encoding") == ""
			w.Header().Set("Content-Type", ctype)
			w.Header().Set("Etag", `"x"`)
			w.Header().Set("Cache-Control", "public, max-age=600")
			for _, c := range body { // a page in tiny pieces
				_, _ = w.Write([]byte(string(c)))
			}
			return nil
		})); err != nil {
			t.Fatal(err)
		}
		return g
	}
	const page = `<!doctype html><HTML lang="en"><head></head><body>hi</body></html>`

	// The same visitor gets the same one; many are shared out evenly.
	n := map[string]int{}
	for i := range 4000 {
		ip := fmt.Sprintf("203.0.%d.%d", i/250, i%250)
		n[run(price, "/", ip, nil, "", "text/plain").app]++
	}
	if n["price=a"]+n["price=b"] != 4000 || math.Abs(float64(n["price=a"]-2000)) > 160 {
		t.Fatalf("shared out as %v", n)
	}
	a := run(price, "/", "203.0.113.1", nil, page, "text/html; charset=utf-8")
	for range 3 {
		if b := run(price, "/pricing", "203.0.113.1", nil, page, "text/html"); b.app != a.app {
			t.Fatalf("a visitor got %s, then %s", a.app, b.app)
		}
	}
	// A remembered visitor keeps theirs at another address.
	id := map[string]string{FirstVisitHeader: "AAAAAAAAAAAAAAAAAAAAAA"}
	for i := range 20 {
		if x := run(price, "/", fmt.Sprintf("198.51.100.%d", i), id, "", "text/plain").app; x != run(price, "/", "203.0.113.9", id, "", "text/plain").app {
			t.Fatal("the cookie's visitor changed version")
		}
	}

	// The page says which, isn't kept for the next visitor, and is asked for whole.
	v := strings.TrimPrefix(a.app, "price=")
	if want := strings.Replace(page, "<HTML", `<HTML data-experiment-price="`+v+`"`, 1); a.w.Body.String() != want {
		t.Fatalf("page: %s", a.w.Body)
	}
	if h := a.w.Header(); h.Get("Cache-Control") != "private, no-cache" || h.Get("Etag") != "" || !a.stripped {
		t.Fatalf("headers %v, stripped %v", h, a.stripped)
	}
	// Pages fetched by the site's own router too; its data and files are left alone.
	fetched := run(price, "/pricing", "203.0.113.1", map[string]string{"Sec-Fetch-Dest": "empty"}, page, "text/html")
	if !strings.Contains(fetched.w.Body.String(), "data-experiment-price") {
		t.Fatal("a fetched page has no version")
	}
	for path, dest := range map[string]string{"/app.js": "script", "/data.json": "empty"} {
		if x := run(price, path, "203.0.113.1", map[string]string{"Sec-Fetch-Dest": dest}, "{}", "application/json"); x.stripped || x.w.Header().Get("Etag") == "" || x.app != a.app {
			t.Fatalf("%s: %+v", path, x)
		}
	}

	// Before the start and after the verdict everyone gets the same.
	won := price
	won.Everyone = "b"
	for i := range 20 {
		if x := run(won, "/", fmt.Sprintf("198.51.100.%d", i), nil, "", "text/plain").app; x != "price=b" {
			t.Fatalf("after the verdict: %s", x)
		}
	}
	// Looking at a version: until the browser closes, or off.
	look := run(won, "/?x=1&tiffin-version=price:a", "203.0.113.1", nil, page, "text/html")
	if look.app != "price=a" || !strings.Contains(look.w.Header().Get("Set-Cookie"), VersionCookie+"=price:a") || strings.Contains(look.w.Header().Get("Set-Cookie"), "Max-Age") {
		t.Fatalf("looking at a: %s, %v", look.app, look.w.Header())
	}
	if x := run(won, "/next", "203.0.113.1", map[string]string{"Cookie": VersionCookie + "=price:a"}, page, "text/html"); x.app != "price=a" {
		t.Fatalf("the next page: %s", x.app)
	}
	if x := run(won, "/?tiffin-version=off", "203.0.113.1", map[string]string{"Cookie": VersionCookie + "=price:a"}, page, "text/html"); x.app != "price=b" || !strings.Contains(x.w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("off: %s", x.app)
	}
	if x := run(won, "/?tiffin-version=price:zz", "203.0.113.1", nil, page, "text/html"); x.app != "price=b" {
		t.Fatalf("a version there isn't: %s", x.app)
	}
}
