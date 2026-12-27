package analytics

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
)

//go:embed script.js
var trackerJS []byte

// CollectorAddr serves the tracker script, browser beacons and server-side
// track() calls. The edge publishes it as t.<domain>.
const (
	CollectorPort = "7091"
	CollectorAddr = "127.0.0.1:" + CollectorPort
)

const maxBeacon = 8 << 10

// EdgePageview reports whether an access log entry is a page a person
// loaded: a GET with a 2xx or 304 response for a top-level document that
// is not a prefetch or prerender, and not a file like a script or an
// image (scanners and people opening one in a tab send the same headers).
// Bots are filtered later (user agent, Accept-Language, cloud IPs, and
// edgeNotBrowser).
func EdgePageview(e *edgelog.Entry) bool {
	p, _, _ := strings.Cut(e.URI, "?")
	if assetExt[strings.ToLower(path.Ext(p))] || strings.HasPrefix(p, "/_next/") {
		return false
	}
	if e.Method != http.MethodGet || !(e.Status >= 200 && e.Status < 300 || e.Status == http.StatusNotModified) {
		return false
	}
	if !strings.EqualFold(e.Header("Sec-Fetch-Dest"), "document") {
		return false
	}
	if m := e.Header("Sec-Fetch-Mode"); m != "" && !strings.EqualFold(m, "navigate") {
		return false
	}
	for _, h := range []string{"Sec-Purpose", "Purpose", "X-Purpose", "X-Moz"} {
		v := strings.ToLower(e.Header(h))
		if strings.Contains(v, "prefetch") || strings.Contains(v, "prerender") || strings.Contains(v, "preview") {
			return false
		}
	}
	return true
}

// assetExt are the file types that are never a page. Markdown copies of
// pages are published for AI agents, which fetch them by the thousand.
var assetExt = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".map": true, ".json": true, ".xml": true, ".txt": true, ".webmanifest": true,
	".md": true, ".markdown": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".ico": true, ".webp": true, ".avif": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".mp4": true, ".webm": true, ".mp3": true,
}

// edgeNotBrowser returns why a page request was not sent by a browser,
// or "". Scrapers that send a browser's user agent and Sec-Fetch headers
// from home IP addresses pass every other check; how they speak HTTP gives
// them away:
//   - HTTP/1.x over HTTPS: every browser speaks HTTP/2 or HTTP/3 to the
//     edge, which offers both. Not checked when a proxy (a CDN) sits in
//     front of the edge and may speak HTTP/1.1 itself.
//   - Accept-Encoding written as "gzip,deflate,br": browsers separate the
//     encodings with a comma and a space; HTTP libraries often do not.
//   - Sec-Fetch-Dest without Sec-Fetch-Site: browsers send the two
//     together on every request.
//   - "HeadlessChrome" among the Sec-CH-UA brands, whatever the user
//     agent says.
//   - A typed address loaded with Cache-Control: no-cache by Chromium on
//     Linux that names no browser brand (Chrome, Edge, Brave...): headless
//     Chromium with its cache off. People send no-cache only on a forced
//     reload, and Linux builds of Chromium are rare among them.
func edgeNotBrowser(e *edgelog.Entry) string {
	if e.TLS && strings.HasPrefix(e.Proto, "HTTP/1.") && e.Header("Via") == "" && e.Header("Cf-Ray") == "" &&
		e.Header("X-Forwarded-For") == "" && e.Header("Forwarded") == "" {
		return "bot: HTTP/1.x over HTTPS"
	}
	if ae := e.Header("Accept-Encoding"); ae != "" {
		for i := 0; i+1 < len(ae); i++ {
			if ae[i] == ',' && ae[i+1] != ' ' {
				return "bot: Accept-Encoding no browser sends"
			}
		}
	}
	site := e.Header("Sec-Fetch-Site")
	if site == "" {
		return "bot: Sec-Fetch-Dest without Sec-Fetch-Site"
	}
	brands := chUABrands(e.Header("Sec-Ch-Ua"))
	for _, b := range brands {
		if strings.Contains(b, "HeadlessChrome") {
			return "bot: headless Chrome"
		}
	}
	if strings.EqualFold(site, "none") && e.Header("Referer") == "" &&
		strings.EqualFold(strings.TrimSpace(e.Header("Cache-Control")), "no-cache") &&
		e.Header("Sec-Ch-Ua-Platform") == `"Linux"` && len(brands) > 0 {
		branded := false
		for _, b := range brands {
			if b != "Chromium" && !greaseBrand(b) {
				branded = true
			}
		}
		if !branded {
			return "bot: headless Chromium (typed address, no-cache, no browser brand)"
		}
	}
	return ""
}

// chUABrand matches one brand of a Sec-CH-UA list: "Chromium";v="156".
var chUABrand = regexp.MustCompile(`"([^"]*)"\s*;\s*v=`)

// chUABrands returns the brand names of a Sec-CH-UA header.
func chUABrands(h string) []string {
	var out []string
	for _, m := range chUABrand.FindAllStringSubmatch(h, -1) {
		out = append(out, m[1])
	}
	return out
}

// greaseBrand reports whether b is one of the made-up brands Chromium adds
// so servers don't depend on the list ("Not:A-Brand", "Not)A;Brand").
func greaseBrand(b string) bool {
	return strings.HasPrefix(b, "Not") && strings.Contains(b, "Brand")
}

// handleEdge turns one access log line into a pageview when it is one.
// Every request to an analytics project's hosts is noted in m.recent first.
func (m *Module) handleEdge(ctx context.Context, line []byte) {
	e, ok := edgelog.Parse(line)
	if !ok {
		return
	}
	path, _, _ := strings.Cut(e.URI, "?")
	site, ok := m.sites.Lookup(ctx, e.Host, path)
	if !ok || !site.Analytics {
		return
	}
	ua := e.Header("User-Agent")
	before, sure := m.recent.seen(site.Project, e.ClientIP, ua, e.Time)
	if !EdgePageview(&e) {
		return
	}
	ref := e.Header("Referer")
	why := edgeNotBrowser(&e)
	if why == "" && sure && !before && ref != "" && m.ownPage(ctx, site.Project, ref) {
		// A click on a link of the site by someone who loaded nothing from
		// it: a crawler that changes IP address on every request. (A
		// person whose address changed mid-visit was counted at the old one.)
		why = "bot: followed a link from a page it never loaded"
	}
	m.pipe.Add(ctx, Hit{At: e.Time, Project: site.Project, App: site.App, Kind: "pageview", URL: e.URI, Host: e.Host,
		Referrer: ref, IP: e.ClientIP, UA: ua, Src: "edge", GPC: e.Header("Sec-GPC") == "1",
		Lang: e.Header("Accept-Language") != "", FirstVisit: e.FirstVisit, Experiments: e.Experiments, NotBrowser: why})
}

// ownPage reports whether ref is a page served by one of project's apps.
func (m *Module) ownPage(ctx context.Context, project, ref string) bool {
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" {
		return false
	}
	site, ok := m.sites.Lookup(ctx, u.Host, u.EscapedPath())
	return ok && site.Project == project
}

// collectorRoutes add handlers to the collector; appPaths are path
// prefixes the edge sends to the collector on every app host (like
// VitalsPath). Other files of the module add theirs from init.
var (
	collectorRoutes []func(m *Module, mux *http.ServeMux)
	appPaths        []string
)

func (m *Module) collectorHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/script.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write(trackerJS)
	})
	mux.HandleFunc("/e", m.beacon)
	mux.HandleFunc("/track", m.serverTrack)
	mux.HandleFunc(VitalsPath, m.vitalsBeacon)
	for _, add := range collectorRoutes {
		add(m, mux)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "Tiffin analytics collector.\n\nGET /script.js   the tracker; add <script defer src=\"/script.js on this host\"></script> to your pages\nPOST /e          browser beacons\nPOST /track      server-side track() (Authorization: Bearer $TIFFIN_ANALYTICS_KEY)\n"+
			"POST "+VitalsPath+" on an app's own host: Web Vitals {\"path\": \"/\", \"metrics\": {\"LCP\": 1840}}\n")
	})
	return mux
}

// clientIP is the visitor's address: the edge appends it to X-Forwarded-For.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type beaconBody struct {
	N string         `json:"n"`
	U string         `json:"u"`
	R string         `json:"r"`
	P map[string]any `json:"p"`
}

// beacon accepts events from the tracker script.
func (m *Module) beacon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.Header().Set("Access-Control-Allow-Headers", "content-type")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		reply(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var b beaconBody
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBeacon)).Decode(&b); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "body must be JSON {n, u, r, p}"})
		return
	}
	u, err := url.Parse(b.U)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "u must be the page URL"})
		return
	}
	// A browser sends the page's origin; a beacon claiming another site's
	// page was not sent from it.
	if o := r.Header.Get("Origin"); o != "" {
		if ou, err := url.Parse(o); err != nil || !strings.EqualFold(ou.Host, u.Host) {
			reply(w, http.StatusAccepted, map[string]string{"dropped": "origin does not match the page"})
			return
		}
	}
	name := strings.TrimSpace(b.N)
	if name == "" || len(name) > 120 {
		reply(w, http.StatusBadRequest, map[string]string{"error": "n must be pageview or an event name (1-120 chars)"})
		return
	}
	site, ok := m.sites.Lookup(r.Context(), u.Host, u.EscapedPath())
	if !ok || !site.Analytics {
		reply(w, http.StatusNotFound, map[string]string{"error": "no app with analytics serves " + u.Host})
		return
	}
	h := Hit{Project: site.Project, App: site.App, Kind: "event", Name: name, URL: b.U, Referrer: b.R,
		IP: clientIP(r), UA: r.Header.Get("User-Agent"), Props: b.P, Src: "script", GPC: r.Header.Get("Sec-GPC") == "1",
		Lang: r.Header.Get("Accept-Language") != ""}
	switch {
	case name == "pageview":
		h.Kind = "pageview"
	case autoEvents[name]:
		// What a visit did is recorded for nobody who asked not to be tracked,
		// in the browser (Do Not Track) or with the site's opt-out link.
		if c, err := r.Cookie(edge.ConsentCookie); r.Header.Get("DNT") == "1" || err == nil && c.Value == "no" {
			reply(w, http.StatusAccepted, map[string]string{"dropped": "opted out"})
			return
		}
		h.Kind = kindAuto
		if name == "$error" {
			m.browserError(r.Context(), h)
			delete(h.Props, "stack")
		}
	case strings.HasPrefix(name, "$"):
		reply(w, http.StatusBadRequest, map[string]string{"error": "names starting with $ are the box's own"})
		return
	}
	if ok, why := m.pipe.Add(r.Context(), h); !ok {
		reply(w, http.StatusAccepted, map[string]string{"dropped": why})
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

type trackBody struct {
	Name     string         `json:"name"`
	Props    map[string]any `json:"props"`
	URL      string         `json:"url"`
	Referrer string         `json:"referrer"`
	IP       string         `json:"ip"`
	UA       string         `json:"ua"`
	GPC      bool           `json:"gpc"`
	At       *time.Time     `json:"at"`
}

// serverTrack accepts events from app servers (@shiptiffin/sdk/analytics track()).
func (m *Module) serverTrack(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		reply(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	key := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	project, app, ok := m.store.LookupKey(r.Context(), key)
	if !ok {
		reply(w, http.StatusUnauthorized, map[string]string{"error": "send Authorization: Bearer $TIFFIN_ANALYTICS_KEY"})
		return
	}
	var b trackBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&b); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "body must be JSON {name, props, url, referrer, ip, ua}"})
		return
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || len(b.Name) > 120 {
		reply(w, http.StatusBadRequest, map[string]string{"error": "name is required (1-120 chars)"})
		return
	}
	if !m.sites.AnalyticsEnabled(r.Context(), project) {
		reply(w, http.StatusConflict, map[string]string{"error": "analytics is not enabled for project " + project})
		return
	}
	h := Hit{Project: project, App: app, Kind: "event", Name: b.Name, URL: b.URL, Referrer: b.Referrer, IP: b.IP, UA: b.UA, Props: b.Props, Src: "server", GPC: b.GPC}
	if b.URL == "" {
		h.URL = "/"
	}
	if b.At != nil && time.Since(*b.At) < 24*time.Hour && time.Until(*b.At) < time.Minute {
		h.At = *b.At
	}
	if b.Name == "pageview" {
		h.Kind = "pageview"
	}
	if ok, why := m.pipe.Add(r.Context(), h); !ok {
		reply(w, http.StatusAccepted, map[string]string{"dropped": why})
		return
	}
	reply(w, http.StatusAccepted, map[string]bool{"ok": true})
}
