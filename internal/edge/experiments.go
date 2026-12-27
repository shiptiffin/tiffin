package edge

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"html"
	"net"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"go.uber.org/zap"
)

// Experiments: which version of something a visitor gets. The edge works it
// out from who is asking, so nothing is looked up or stored to remember it: it
// is the same on the next page, tomorrow, and while the database is down. It
// tells the app in a request header, a finished page in an attribute of its
// <html> tag, and analytics in the access log.

const (
	// ExperimentsHeader tells the app each experiment's version: "price=b,
	// headline=a". The edge drops any a client sends.
	ExperimentsHeader = "X-Tiffin-Experiments"
	// VersionParam in a page's address asks for a version ("price:b"), to
	// look at it; "off" ends that. The choice lasts until the browser closes
	// (VersionCookie) and such page views are not part of the experiment.
	VersionParam  = "tiffin-version"
	VersionCookie = "tiffin_version"
	// ExperimentAttr and the experiment's name is the <html> attribute.
	ExperimentAttr = "data-experiment-"
)

// Experiment is one a host's pages take part in.
type Experiment struct {
	Round    int64    `json:"round"`
	Key      string   `json:"key"`
	Versions []string `json:"versions"` // the first is how the site is today
	Seed     string   `json:"seed"`     // hex
	// Everyone gets this version ("": they are shared out). Before it starts
	// that is the first version, after the verdict the one that won.
	Everyone string `json:"everyone,omitempty"`
}

var (
	experimentsMu     sync.Mutex
	experimentsSource func() map[string][]Experiment
)

// SetExperimentsSource registers the function the edge asks on every Start and
// Reload for each host's experiments. Changes reload the edge
// (Platform.RefreshRoutes). nil unregisters it.
func SetExperimentsSource(fn func() map[string][]Experiment) {
	experimentsMu.Lock()
	defer experimentsMu.Unlock()
	experimentsSource = fn
}

func currentExperiments() map[string][]Experiment {
	experimentsMu.Lock()
	src := experimentsSource
	experimentsMu.Unlock()
	if src == nil {
		return nil
	}
	return src()
}

// experiments are those of a route's hosts.
func (c Config) experiments(r Route) []Experiment {
	if r.Host == "" || r.RedirectTo != "" || r.Body != "" || r.NoCompress {
		return nil
	}
	for _, h := range c.hostsFor(r.Host) {
		if e := c.Experiments[strings.ToLower(h)]; len(e) > 0 {
			return e
		}
	}
	return nil
}

func init() { caddy.RegisterModule(ExperimentsHandler{}) }

// ExperimentsHandler is the Caddy module http.handlers.tiffin_experiments.
type ExperimentsHandler struct {
	Experiments []Experiment `json:"experiments"`
}

// CaddyModule returns the Caddy module information.
func (ExperimentsHandler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "http.handlers.tiffin_experiments", New: func() caddy.Module { return new(ExperimentsHandler) }}
}

// Version is the one a visitor gets when they are shared out.
func (e *Experiment) Version(who string) string {
	seed, _ := hex.DecodeString(e.Seed)
	m := hmac.New(sha256.New, seed)
	m.Write([]byte(who))
	return e.Versions[binary.BigEndian.Uint64(m.Sum(nil))%uint64(len(e.Versions))]
}

// visitorOf is who is asking: the first-visit cookie where there is one,
// otherwise the address and browser, which is also what makes a visit.
func visitorOf(r *http.Request) string {
	if id := r.Header.Get(FirstVisitHeader); id != "" {
		return "cookie " + id
	}
	ip, _ := caddyhttp.GetVar(r.Context(), caddyhttp.ClientIPVarKey).(string)
	if ip == "" {
		ip, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	return "browser " + ip + " " + r.UserAgent()
}

// asked are the versions a browser asked to look at.
func asked(w http.ResponseWriter, r *http.Request) map[string]string {
	want := ""
	if c, err := r.Cookie(VersionCookie); err == nil {
		want = c.Value
	}
	if strings.Contains(r.URL.RawQuery, VersionParam+"=") {
		if v := r.URL.Query().Get(VersionParam); v == "off" {
			want = ""
			http.SetCookie(w, &http.Cookie{Name: VersionCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		} else if v != "" && len(v) <= 200 {
			want = v
			http.SetCookie(w, &http.Cookie{Name: VersionCookie, Value: v, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		}
	}
	out := map[string]string{}
	for _, p := range strings.Split(want, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(p), ":"); ok {
			out[k] = v
		}
	}
	return out
}

// carriesPage reports whether the answer may be a page. Pages swapped in by a
// site's own router are fetched, not opened, so this is wider than isPageLoad;
// files keep their stored compressed copies.
func carriesPage(r *http.Request) bool {
	if isPageLoad(r) {
		return true
	}
	ext := path.Ext(r.URL.Path)
	return r.Method == http.MethodGet && r.Header.Get("Range") == "" && r.Header.Get("Upgrade") == "" && (ext == "" || ext == ".html") &&
		strings.EqualFold(r.Header.Get("Sec-Fetch-Dest"), "empty")
}

// ServeHTTP gives the visitor their versions.
func (h *ExperimentsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	r.Header.Del(ExperimentsHeader)
	who, look := visitorOf(r), asked(w, r)
	var header, logged, attrs []string
	for i := range h.Experiments {
		e := &h.Experiments[i]
		if len(e.Versions) == 0 {
			continue
		}
		v := e.Everyone
		if v == "" {
			v = e.Version(who)
		}
		if l := look[e.Key]; slices.Contains(e.Versions, l) {
			v = l
		} else if e.Everyone == "" {
			logged = append(logged, strconv.FormatInt(e.Round, 10)+":"+v)
		}
		header = append(header, e.Key+"="+v)
		attrs = append(attrs, ExperimentAttr+html.EscapeString(e.Key)+`="`+html.EscapeString(v)+`"`)
	}
	if len(header) == 0 {
		return next.ServeHTTP(w, r)
	}
	r.Header.Set(ExperimentsHeader, strings.Join(header, ", "))
	if extra, ok := r.Context().Value(caddyhttp.ExtraLogFieldsCtxKey).(*caddyhttp.ExtraLogFields); ok && len(logged) > 0 {
		extra.Add(zap.String("experiments", strings.Join(logged, ",")))
	}
	if !carriesPage(r) {
		return next.ServeHTTP(w, r)
	}
	// Uncompressed, as for the page scripts. Whole, too: a copy the browser
	// kept may carry the version from before a verdict.
	r2 := r.Clone(r.Context())
	for _, k := range []string{"Accept-Encoding", "If-None-Match", "If-Modified-Since"} {
		r2.Header.Del(k)
	}
	pw := &pageWriter{ResponseWriterWrapper: &caddyhttp.ResponseWriterWrapper{ResponseWriter: w}, mark: htmlStart, after: true, add: func(hd http.Header) []byte {
		hd.Del("Etag")
		hd.Del("Last-Modified")
		hd.Set("Cache-Control", "private, no-cache") // one visitor's page is not the next one's
		return []byte(" " + strings.Join(attrs, " "))
	}}
	err := next.ServeHTTP(pw, r2)
	if e := pw.finish(); err == nil {
		err = e
	}
	return err
}

var htmlStart = []byte("<html")
