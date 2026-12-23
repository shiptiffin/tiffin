package edge

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func servePage(t *testing.T, req func(*http.Request), app http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "https://shop.test/", nil)
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Accept-Encoding", "gzip, br")
	if req != nil {
		req(r)
	}
	w := httptest.NewRecorder()
	h := &PageScriptsHandler{Scripts: []string{"/_tiffin/site.js", "/_tiffin/ask.js"}}
	if err := h.ServeHTTP(w, r, caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error { app(w, r); return nil })); err != nil {
		t.Fatal(err)
	}
	if r.Header.Get("Accept-Encoding") != "gzip, br" {
		t.Error("the visitor's own request was changed: the access log needs it as sent")
	}
	return w
}

const wantTags = `<script defer src="/_tiffin/site.js"></script><script defer src="/_tiffin/ask.js"></script>`

func TestPageScripts(t *testing.T) {
	page := `<!doctype html><html><HEAD><title>Shop</title></HEAD><body>hi</body></html>`
	want := strings.Replace(page, "</HEAD>", wantTags+"</HEAD>", 1)
	// Every way of cutting the page into two writes, and byte by byte.
	for cut := 0; cut <= len(page); cut++ {
		w := servePage(t, nil, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept-Encoding") != "" {
				t.Error("the app was asked for a compressed page")
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Length", "77")
			_, _ = io.WriteString(w, page[:cut])
			_, _ = io.WriteString(w, page[cut:])
		})
		if w.Body.String() != want {
			t.Fatalf("cut %d: %q", cut, w.Body.String())
		}
		if w.Header().Get("Content-Length") != "" {
			t.Fatal("Content-Length no longer holds")
		}
	}
	w := servePage(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		for i := range page {
			_, _ = w.Write([]byte{page[i]})
		}
	})
	if w.Body.String() != want {
		t.Fatalf("byte by byte: %q", w.Body.String())
	}
	// io.Copy may not go around the writer.
	w = servePage(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.Copy(w, strings.NewReader(page))
	})
	if w.Body.String() != want {
		t.Fatalf("copied: %q", w.Body.String())
	}
}

func TestPageScriptsLeavesAlone(t *testing.T) {
	page := `<html><head></head><body></body></html>`
	send := func(ct string, h ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ct)
			for i := 0; i < len(h); i += 2 {
				w.Header().Set(h[i], h[i+1])
			}
			_, _ = io.WriteString(w, page)
		}
	}
	for name, c := range map[string]struct {
		req func(*http.Request)
		app http.HandlerFunc
	}{
		"json":         {nil, send("application/json")},
		"compressed":   {nil, send("text/html", "Content-Encoding", "br")},
		"a data fetch": {func(r *http.Request) { r.Header.Set("Sec-Fetch-Dest", "empty") }, send("text/html")},
		"a post":       {func(r *http.Request) { r.Method = "POST" }, send("text/html")},
		"csp blocks":   {nil, send("text/html", "Content-Security-Policy", "script-src https://cdn.example")},
		"csp strict":   {nil, send("text/html", "Content-Security-Policy", "script-src 'self' 'strict-dynamic' 'sha256-x'")},
	} {
		if got := servePage(t, c.req, c.app).Body.String(); got != page {
			t.Errorf("%s: %q", name, got)
		}
	}
	// No head at all: the page arrives whole.
	w := servePage(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<p>hello</p></he")
	})
	if w.Body.String() != "<p>hello</p></he" {
		t.Errorf("held bytes lost: %q", w.Body.String())
	}
}

func TestScriptAttr(t *testing.T) {
	for policy, want := range map[string]string{
		"frame-ancestors 'none'":                                "|true",
		"default-src 'self'; img-src data:":                     "|true",
		"script-src 'nonce-aB3=' 'strict-dynamic'":              ` nonce="aB3="|true`,
		"default-src 'none'":                                    "|false",
		"default-src 'none'; script-src 'self' 'unsafe-inline'": "|true",
	} {
		attr, ok := scriptAttr([]string{policy})
		got := attr + "|false"
		if ok {
			got = attr + "|true"
		}
		if got != want {
			t.Errorf("%s: %s, want %s", policy, got, want)
		}
	}
}

func TestPageScriptsOptOut(t *testing.T) {
	page := `<html><head></head><body></body></html>`
	w := servePage(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Tiffin-Scripts", "off")
		_, _ = io.WriteString(w, page)
	})
	if w.Body.String() != page || w.Header().Get("X-Tiffin-Scripts") != "" {
		t.Fatalf("%q %v", w.Body.String(), w.Header())
	}
}
