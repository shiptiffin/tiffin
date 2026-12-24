package edge

import (
	"bytes"
	"html"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

// Page scripts. A project's box features that run in the browser (click and
// error tracking, the support assistant) need a script on every page. The
// edge adds the tag to HTML pages as they pass, so turning a feature on is
// a setting, not a rebuild of the app. The scripts are served by the box
// under /_tiffin/ on the app's own host, so a policy of script-src 'self'
// allows them; a page whose policy would block the script is left alone.

var (
	pageScriptsMu      sync.Mutex
	pageScriptsSources = map[string]func() map[string][]string{}
)

// SetPageScriptsSource registers, under a module's name, the function the
// edge asks on every Start and Reload for the scripts to add: host -> script
// paths on that host. Settings changes reload the edge
// (Platform.RefreshRoutes). nil unregisters it.
func SetPageScriptsSource(name string, fn func() map[string][]string) {
	pageScriptsMu.Lock()
	defer pageScriptsMu.Unlock()
	if fn == nil {
		delete(pageScriptsSources, name)
		return
	}
	pageScriptsSources[name] = fn
}

func currentPageScripts() map[string][]string {
	pageScriptsMu.Lock()
	names := make([]string, 0, len(pageScriptsSources))
	for n := range pageScriptsSources {
		names = append(names, n)
	}
	sort.Strings(names)
	fns := make([]func() map[string][]string, len(names))
	for i, n := range names {
		fns[i] = pageScriptsSources[n]
	}
	pageScriptsMu.Unlock()
	out := map[string][]string{}
	for _, fn := range fns {
		for host, scripts := range fn() {
			host = strings.ToLower(host)
			for _, s := range scripts {
				if strings.HasPrefix(s, "/_tiffin/") && !slices.Contains(out[host], s) {
					out[host] = append(out[host], s)
				}
			}
		}
	}
	return out
}

// pageScripts are the scripts of a route's hosts.
func (c Config) pageScripts(r Route) []string {
	if r.Host == "" || r.RedirectTo != "" || r.Body != "" || r.NoCompress {
		return nil
	}
	for _, h := range c.hostsFor(r.Host) {
		if s := c.PageScripts[strings.ToLower(h)]; len(s) > 0 {
			return s
		}
	}
	return nil
}

func init() { caddy.RegisterModule(PageScriptsHandler{}) }

// PageScriptsHandler is the Caddy module http.handlers.tiffin_page_scripts.
type PageScriptsHandler struct {
	Scripts []string `json:"scripts"`
}

// CaddyModule returns the Caddy module information.
func (PageScriptsHandler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "http.handlers.tiffin_page_scripts", New: func() caddy.Module { return new(PageScriptsHandler) }}
}

// isPageLoad reports whether a request is a browser opening a page. Data
// fetches, frames and assets never get the scripts.
func isPageLoad(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Range") != "" || r.Header.Get("Upgrade") != "" {
		return false
	}
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" {
		return strings.EqualFold(d, "document")
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// ServeHTTP adds the script tags to an HTML page's head as it streams.
func (h *PageScriptsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	if len(h.Scripts) == 0 || !isPageLoad(r) {
		return next.ServeHTTP(w, r)
	}
	// The page has to arrive uncompressed; the edge compresses it on the
	// way out (the encoder ahead of this handler has read the visitor's
	// Accept-Encoding already). A copy, so the access log keeps what the
	// browser sent.
	r2 := r.Clone(r.Context())
	r2.Header.Del("Accept-Encoding")
	pw := &pageWriter{ResponseWriterWrapper: &caddyhttp.ResponseWriterWrapper{ResponseWriter: w}, mark: headEnd, drop: "X-Tiffin-Scripts", add: func(hd http.Header) []byte {
		if strings.EqualFold(hd.Get("X-Tiffin-Scripts"), "off") {
			return nil
		}
		attr, ok := scriptAttr(hd.Values("Content-Security-Policy"))
		if !ok {
			return nil
		}
		var b bytes.Buffer
		for _, s := range h.Scripts {
			b.WriteString(`<script defer src="` + html.EscapeString(s) + `"` + attr + `></script>`)
		}
		return b.Bytes()
	}}
	err := next.ServeHTTP(pw, r2)
	if e := pw.finish(); err == nil {
		err = e
	}
	return err
}

// headEnd is what the tags go in front of. maxHeadScan bounds the search: a
// page without it in its first megabyte is passed on as it is.
var headEnd = []byte("</head")

const maxHeadScan = 1 << 20

// pageWriter passes a response through, adding something to an HTML page at
// its first mark. It holds back at most len(mark)-1 bytes, so streamed pages
// keep streaming.
type pageWriter struct {
	*caddyhttp.ResponseWriterWrapper
	mark    []byte                   // lowercase, found in any case
	after   bool                     // add behind the mark, not ahead of it
	add     func(http.Header) []byte // for a page with these headers; nil leaves it alone
	drop    string                   // a header of the app's that was meant for add
	wrote   bool
	tags    []byte // nil: nothing (more) to add
	held    []byte
	scanned int
}

func (w *pageWriter) WriteHeader(status int) {
	if w.wrote || status < 200 { // informational responses come first
		w.ResponseWriterWrapper.WriteHeader(status)
		return
	}
	w.wrote = true
	hd := w.Header()
	if status != http.StatusNoContent && status != http.StatusNotModified && status != http.StatusPartialContent &&
		hd.Get("Content-Encoding") == "" && strings.HasPrefix(strings.ToLower(hd.Get("Content-Type")), "text/html") {
		if w.tags = w.add(hd); w.tags != nil {
			hd.Del("Content-Length")
			hd.Del("Accept-Ranges")
		}
	}
	if w.drop != "" {
		hd.Del(w.drop)
	}
	w.ResponseWriterWrapper.WriteHeader(status)
}

func (w *pageWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", http.DetectContentType(p))
		}
		w.WriteHeader(http.StatusOK)
	}
	if w.tags == nil {
		return w.ResponseWriterWrapper.Write(p)
	}
	buf := append(w.held, p...)
	if i := indexFold(buf, w.mark); i >= 0 {
		if w.after {
			i += len(w.mark)
		}
		out := make([]byte, 0, len(buf)+len(w.tags))
		out = append(append(append(out, buf[:i]...), w.tags...), buf[i:]...)
		w.tags, w.held = nil, nil
		_, err := w.ResponseWriterWrapper.Write(out)
		return written(len(p), err)
	}
	keep := min(len(w.mark)-1, len(buf))
	w.scanned += len(p)
	if w.scanned > maxHeadScan {
		w.tags, keep = nil, 0
	}
	out := buf[:len(buf)-keep]
	var err error
	if len(out) > 0 {
		_, err = w.ResponseWriterWrapper.Write(out)
	}
	w.held = append([]byte(nil), buf[len(buf)-keep:]...)
	return written(len(p), err)
}

func written(n int, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	return n, nil
}

// ReadFrom keeps io.Copy from going around Write.
func (w *pageWriter) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{w}, r)
}

// finish writes what was held back.
func (w *pageWriter) finish() error {
	if len(w.held) == 0 {
		return nil
	}
	held := w.held
	w.held, w.tags = nil, nil
	_, err := w.ResponseWriterWrapper.Write(held)
	return err
}

// indexFold is bytes.Index for a lowercase ASCII needle, ignoring case.
func indexFold(b, needle []byte) int {
	for i := 0; i+len(needle) <= len(b); i++ {
		if b[i] == needle[0] && bytes.EqualFold(b[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

// scriptAttr reads a page's policies: the attribute the script tags need
// (a nonce, or nothing) and whether a script from the page's own host runs
// at all.
func scriptAttr(policies []string) (string, bool) {
	attr := ""
	for _, header := range policies {
		for _, policy := range strings.Split(header, ",") {
			var sources []string
			found := false
			for _, want := range []string{"script-src-elem", "script-src", "default-src"} {
				for _, d := range strings.Split(policy, ";") {
					f := strings.Fields(d)
					if len(f) > 0 && strings.EqualFold(f[0], want) {
						sources, found = f[1:], true
						break
					}
				}
				if found {
					break
				}
			}
			if !found {
				continue
			}
			nonce, self, strict := "", false, false
			for _, s := range sources {
				l := strings.ToLower(s)
				switch {
				case strings.HasPrefix(l, "'nonce-"):
					nonce = strings.TrimSuffix(s[len("'nonce-"):], "'")
				case l == "'strict-dynamic'":
					strict = true
				case l == "'self'" || l == "*" || l == "https:":
					self = true
				}
			}
			switch {
			case nonce != "":
				attr = ` nonce="` + html.EscapeString(nonce) + `"`
			case strict || !self:
				return "", false
			}
		}
	}
	return attr, true
}
