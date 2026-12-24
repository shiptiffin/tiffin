package search

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/dnskit"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/platform"
	"golang.org/x/net/publicsuffix"
)

// The Google connection. Once someone has pressed Connect with Google, each
// findable address is verified in their Search Console without a click (one
// they own already needs no proof): through
// a TXT record on the domain when its zone is on a connected DNS provider
// (one Domain property covers every name under it), else through Google's
// verification file, which the edge serves on the host. Then the box adds
// the property to their Search Console, submits the sitemap, and twice a
// day reads the searches, pages and index status back.

const (
	gPullEvery    = 12 * time.Hour
	gInspectDaily = 20 // pages per host per day sent to URL Inspection
	// An answer stands a week for a page Google has indexed and a day for
	// one it hasn't: on a new site those are the pages that change.
	gReinspect       = 7 * 24 * time.Hour
	gReinspectNotYet = 24 * time.Hour
	gVerifyFor       = 24 * time.Hour // keep trying while DNS reaches Google
)

// Google property states.
const (
	GVerifying = "verifying"
	GVerified  = "verified"
	GFailed    = "failed"
)

// gOAuth is the kind of connection the box keeps: a person's refresh token.
// A stored connection of any other kind (the service account keys of
// earlier versions) is no connection: someone connects again.
const gOAuth = "oauth"

// googleConn is the stored connection.
type googleConn struct {
	Kind     string    `json:"kind,omitempty"`
	Sealed   []byte    `json:"sealed"`   // the refresh token
	Email    string    `json:"email"`    // the Google account
	ClientID string    `json:"clientId"` // the OAuth app that got it (gsignin.id)
	At       time.Time `json:"at"`
	By       string    `json:"by,omitempty"`
	// Error is why Google refused the connection or its calls (removed in
	// the Google account, an API turned off), since ErrorAt; cleared by the
	// next call that works.
	Error   string    `json:"error,omitempty"`
	ErrorAt time.Time `json:"errorAt,omitzero"`
}

// gprop is one Search Console property the box looks after.
type gprop struct {
	Prop       string    `json:"prop"` // sc-domain:example.com or https://shop.example.com/
	Identifier string    `json:"identifier"`
	Method     string    `json:"method"` // DNS_TXT or FILE
	Host       string    `json:"host,omitempty"`
	Token      string    `json:"token,omitempty"`
	State      string    `json:"state"`
	Detail     string    `json:"detail,omitempty"`
	Tries      int       `json:"tries,omitempty"`
	Since      time.Time `json:"since"`
	Next       time.Time `json:"next,omitzero"`
	VerifiedAt time.Time `json:"verifiedAt,omitzero"`
	Added      bool      `json:"added,omitempty"`
	// Proved: the connected account holds its own proof (its TXT record or
	// file), so it is a verified owner in its own right. An account that was
	// only added as an owner by another one loses the property when that
	// one goes; the box gives it its own proof.
	Proved   bool              `json:"proved,omitempty"`
	Sitemaps map[string]string `json:"sitemaps,omitempty"` // host → sitemap submitted
	Children map[string]bool   `json:"children,omitempty"` // child sitemaps of an index, submitted
}

// GoogleHost is what Google says about one address.
type GoogleHost struct {
	State    string     `json:"state" enum:"not_connected,verifying,verified,failed" doc:"not_connected: nobody has connected Google on the box (Settings › Search engines)"`
	Property string     `json:"property,omitempty" doc:"The Search Console property: sc-domain:example.com covers every name under it"`
	Detail   string     `json:"detail,omitempty"`
	Error    string     `json:"error,omitempty" doc:"Why the box could not read Google's data lately (the connection was removed, an API turned off, a lost permission)"`
	PulledAt *time.Time `json:"pulledAt,omitempty" doc:"When the search data below was read"`
	// Last 28 days, web search, this address only.
	From        string       `json:"from,omitempty" doc:"The first of the 28 days the numbers below cover (Google's days run on Pacific time)"`
	To          string       `json:"to,omitempty" doc:"The last of them, the day of the read: Google is still filling in its last 2 to 3 days, so these numbers grow"`
	Complete    string       `json:"complete,omitempty" doc:"The last day Google had finished counting at the read; search report stops there, so its numbers are lower"`
	Clicks      int          `json:"clicks"`
	Impressions int          `json:"impressions"`
	CTR         float64      `json:"ctr"`
	Position    float64      `json:"position" doc:"Average position (1 is the top)"`
	Daily       []GDay       `json:"daily,omitempty"`
	Sitemap     *GSitemap    `json:"sitemap,omitempty" doc:"The sitemap the box submitted (once, when the address was verified; again only when someone asks with search ping) and what Google did with it"`
	Queries     []GTop       `json:"queries,omitempty" doc:"Searches it showed up for, most clicks first"`
	Pages       []GTop       `json:"pages,omitempty"`
	Index       *GIndexCount `json:"index,omitempty" doc:"What URL Inspection said about the pages checked so far (about 20 a day)"`
}

// GDay is one day's search totals.
type GDay struct {
	Date        string `json:"date"`
	Clicks      int    `json:"clicks"`
	Impressions int    `json:"impressions"`
}

// GTop is one query or page with its totals.
type GTop struct {
	Key         string  `json:"key"`
	Clicks      int     `json:"clicks"`
	Impressions int     `json:"impressions"`
	Position    float64 `json:"position"`
}

// GIndexCount sums the URL Inspection answers.
type GIndexCount struct {
	Checked    int       `json:"checked"`
	Indexed    int       `json:"indexed"`
	NotIndexed []GNotYet `json:"notIndexed,omitempty" doc:"Pages Google has not indexed, with its reason"`
}

// GNotYet is a page Google has not indexed.
type GNotYet struct {
	URL      string `json:"url"`
	Coverage string `json:"coverage"`
	At       string `json:"at"`
}

type gdata struct {
	At          time.Time               `json:"at"`
	From        string                  `json:"from,omitempty"` // the days the totals cover
	To          string                  `json:"to,omitempty"`
	Error       string                  `json:"error,omitempty"`
	TriedAt     time.Time               `json:"triedAt,omitzero"` // the last read that failed
	Clicks      int                     `json:"clicks"`
	Impressions int                     `json:"impressions"`
	CTR         float64                 `json:"ctr"`
	Position    float64                 `json:"position"`
	Daily       []GDay                  `json:"daily,omitempty"`
	Sitemap     *GSitemap               `json:"sitemap,omitempty"`
	Queries     []GTop                  `json:"queries,omitempty"`
	Pages       []GTop                  `json:"pages,omitempty"`
	Inspected   map[string]gInspectSeen `json:"inspected,omitempty"`
	InspectDay  string                  `json:"inspectDay,omitempty"`
	InspectUsed int                     `json:"inspectUsed,omitempty"`
	// The history store: the oldest day it holds without a gap, whether that
	// reaches back as far as Google keeps, and the last time it was read.
	HistFrom string    `json:"histFrom,omitempty"`
	HistDone bool      `json:"histDone,omitempty"`
	HistAt   time.Time `json:"histAt,omitzero"`
	// Incomplete: the first day Google was still filling in at the last
	// read; comparisons stop the day before.
	Incomplete string `json:"incomplete,omitempty"`
}

type gInspectSeen struct {
	At       time.Time `json:"at"`
	Verdict  string    `json:"verdict"`
	Coverage string    `json:"coverage"`
}

// stands is how long the answer holds before the page is asked about again.
func (s gInspectSeen) stands() time.Duration {
	if s.Verdict == "PASS" {
		return gReinspect
	}
	return gReinspectNotYet
}

// googleConn is the connection, or nil without one.
func (m *Module) googleConn(ctx context.Context) (*googleConn, error) {
	c, err := m.storedGoogle(ctx)
	if c == nil || c.Kind != gOAuth {
		return nil, err
	}
	return c, nil
}

// storedGoogle is what is stored, an earlier version's key included.
func (m *Module) storedGoogle(ctx context.Context) (*googleConn, error) {
	raw, ok, err := m.p.DB.KVGet(ctx, kvNS, "google")
	if err != nil || !ok {
		return nil, err
	}
	var c googleConn
	return &c, json.Unmarshal(raw, &c)
}

func (m *Module) newGClient(refresh string) *gclient {
	return &gclient{refresh: refresh, signin: m.signin, http: m.client, base: m.googleBase}
}

// gclientFor returns the client for the stored connection (cached while it
// is the same).
func (m *Module) gclientFor(ctx context.Context) (*gclient, *googleConn, error) {
	c, err := m.googleConn(ctx)
	if err != nil || c == nil {
		return nil, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gc != nil && m.gcAt.Equal(c.At) {
		return m.gc, c, nil
	}
	if m.p.Secrets == nil {
		return nil, nil, errors.New("the box's secrets key is not available")
	}
	raw, err := m.p.Secrets.Unseal(c.Sealed)
	if err != nil {
		return nil, nil, err
	}
	m.gc, m.gcAt = m.newGClient(string(raw)), c.At
	return m.gc, c, nil
}

// connectGoogle checks a refresh token by signing in and asking both APIs,
// then stores it sealed. Every property is looked at again as this person:
// one they own stays verified, another gets their proof. What the box read
// from Google stays: it is the same whoever reads it.
func (m *Module) connectGoogle(ctx context.Context, refresh, email, by string) (*googleConn, error) {
	g := m.newGClient(refresh)
	app, err := m.signin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := g.sites(ctx); err != nil {
		return nil, apiOff(err, "Google Search Console API", "searchconsole.googleapis.com", app.project())
	}
	// Any domain gets a token; Google refuses only when the API is off.
	if _, err := g.verificationToken(ctx, gsite{Type: "INET_DOMAIN", Identifier: "example.com"}, "DNS_TXT"); err != nil {
		return nil, apiOff(err, "Site Verification API", "siteverification.googleapis.com", app.project())
	}
	if m.p.Secrets == nil {
		return nil, errors.New("the box's secrets key is not available")
	}
	sealed, err := m.p.Secrets.Seal([]byte(refresh))
	if err != nil {
		return nil, err
	}
	c := &googleConn{Kind: gOAuth, Sealed: sealed, Email: strings.ToLower(strings.TrimSpace(email)), ClientID: app.id(), At: m.now().UTC(), By: by}
	b, _ := json.Marshal(c)
	if err := m.p.DB.KVPut(ctx, kvNS, "google", b); err != nil {
		return nil, err
	}
	m.mu.Lock()
	props, _ := m.gprops(ctx)
	for _, gp := range props {
		*gp = gprop{Prop: gp.Prop, Identifier: gp.Identifier, Method: gp.Method, Host: gp.Host, State: GVerifying, Since: c.At, Sitemaps: gp.Sitemaps}
		_ = m.saveGprop(ctx, gp)
	}
	m.gc = nil
	m.mu.Unlock()
	_ = m.p.DB.KVDelete(ctx, kvNS, "google-try")
	_ = m.p.RefreshRoutes(ctx) // the last account's verification files go
	m.poke()
	return c, nil
}

// apiOff explains a refusal at connect time: the API is off in the Google
// Cloud project of the box's Google keys (project "" is ShipTiffin's app,
// which the box's owner can't change).
func apiOff(err error, name, service, project string) error {
	var ge *GoogleError
	if errors.As(err, &ge) && ge.Status == 403 && strings.HasPrefix(ge.Message, addressRefused) {
		return errors.New("Google signed you in, but its API refuses calls from this server's address, so the box can't reach your Search Console from here (" + ge.Message + ")")
	}
	if errors.As(err, &ge) && ge.Status == 403 && !strings.HasPrefix(ge.Message, "sign-in refused") {
		if project == "" {
			return errors.New("Google signed you in, but refuses the " + name + " to ShipTiffin's app. Write to hello@shiptiffin.com (" + ge.Message + ")")
		}
		where := "https://console.cloud.google.com/apis/library/" + service + "?project=" + project
		return errors.New("Google signed you in, but the " + name + " is off in the Google Cloud project of the box's Google keys. Turn it on at " + where + ", wait a minute and connect again (" + ge.Message + ")")
	}
	return err
}

// noteGoogle records whether Google took the box's calls: an auth or
// permission refusal is kept on the connection (Settings, the box's
// checks); a call that works clears it.
func (m *Module) noteGoogle(ctx context.Context, err error) {
	c, _ := m.googleConn(ctx)
	if c == nil {
		return
	}
	msg := ""
	if err != nil {
		var ge *GoogleError
		if !errors.As(err, &ge) || (ge.Status != 401 && ge.Status != 403 && !strings.HasPrefix(ge.Message, "sign-in refused")) {
			return // a network blip or a 5xx: not the connection's fault
		}
		msg = err.Error()
	}
	if c.Error == msg {
		return
	}
	c.Error = msg
	c.ErrorAt = time.Time{}
	if msg != "" {
		c.ErrorAt = m.now().UTC()
	}
	b, _ := json.Marshal(c)
	_ = m.p.DB.KVPut(ctx, kvNS, "google", b)
}

// disconnectGoogle forgets the connection, its refresh token and what was
// read with it. It doesn't revoke at Google: that would end everything the
// person granted the app, another box's connection and their sign-ins
// included. The token is gone from the box, so the access can't be used;
// the person removes the app in their Google account to end the grant.
func (m *Module) disconnectGoogle(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	all, err := m.p.DB.KVList(ctx, kvNS)
	if err != nil {
		return err
	}
	for k := range all {
		if k == "google" || k == "google-try" || strings.HasPrefix(k, "gprop/") || strings.HasPrefix(k, "gdata/") {
			_ = m.p.DB.KVDelete(ctx, kvNS, k)
		}
	}
	if m.hist != nil {
		if err := m.hist.forgetGoogle(ctx); err != nil {
			return err
		}
	}
	m.gc = nil
	return nil
}

func (m *Module) gprops(ctx context.Context) (map[string]*gprop, error) {
	all, err := m.p.DB.KVList(ctx, kvNS)
	if err != nil {
		return nil, err
	}
	out := map[string]*gprop{}
	for k, raw := range all {
		if prop, ok := strings.CutPrefix(k, "gprop/"); ok {
			var gp gprop
			if json.Unmarshal(raw, &gp) == nil {
				out[prop] = &gp
			}
		}
	}
	return out, nil
}

func (m *Module) saveGprop(ctx context.Context, gp *gprop) error {
	b, _ := json.Marshal(gp)
	return m.p.DB.KVPut(ctx, kvNS, "gprop/"+gp.Prop, b)
}

func (m *Module) gdataFor(ctx context.Context, host string) *gdata {
	raw, ok, err := m.p.DB.KVGet(ctx, kvNS, "gdata/"+host)
	if err != nil || !ok {
		return nil
	}
	var d gdata
	if json.Unmarshal(raw, &d) != nil {
		return nil
	}
	return &d
}

// saveGdata stores what a pass read. An answer someone's search inspect
// stored meanwhile (newer than d) is kept.
func (m *Module) saveGdata(ctx context.Context, host string, d *gdata) {
	m.gdMu.Lock()
	defer m.gdMu.Unlock()
	if cur := m.gdataFor(ctx, host); cur != nil {
		for u, s := range cur.Inspected {
			if s.At.After(d.At) && s.At.After(d.Inspected[u].At) {
				if d.Inspected == nil {
					d.Inspected = map[string]gInspectSeen{}
				}
				d.Inspected[u] = s
			}
		}
	}
	m.putGdata(ctx, host, d)
}

func (m *Module) putGdata(ctx context.Context, host string, d *gdata) {
	b, _ := json.Marshal(d)
	_ = m.p.DB.KVPut(ctx, kvNS, "gdata/"+host, b)
}

// noteInspection keeps the answer to a search inspect as inspectSome keeps
// its own, so status and the report show it at once and the page waits its
// turn from now. key is the page as the sitemap spells it.
func (m *Module) noteInspection(ctx context.Context, host, key string, r *GInspection) {
	m.gdMu.Lock()
	defer m.gdMu.Unlock()
	d := m.gdataFor(ctx, host)
	if d == nil {
		d = &gdata{}
	}
	if d.Inspected == nil {
		d.Inspected = map[string]gInspectSeen{}
	}
	d.Inspected[key] = gInspectSeen{At: m.now(), Verdict: r.Verdict, Coverage: r.Coverage}
	m.putGdata(ctx, host, d)
}

// propFor is the property that covers host: the registrable domain's
// Domain property when a connected DNS provider holds its zone, else a
// URL-prefix property for the host alone.
func (m *Module) propFor(ctx context.Context, host string) gprop {
	apex, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err == nil && m.dnsAppender() != nil && m.p.DNS.Manages(ctx, apex) {
		return gprop{Prop: "sc-domain:" + apex, Identifier: apex, Method: "DNS_TXT"}
	}
	return gprop{Prop: "https://" + host + "/", Identifier: "https://" + host + "/", Method: "FILE", Host: host}
}

func (m *Module) dnsAppender() platform.DNSAppender {
	if m.p == nil || m.p.DNS == nil {
		return nil
	}
	a, _ := m.p.DNS.(platform.DNSAppender)
	return a
}

// googlePass verifies new properties, submits sitemaps and pulls data.
func (m *Module) googlePass(ctx context.Context, findable []string) {
	g, conn, err := m.gclientFor(ctx)
	if err != nil {
		m.p.Log.Warn("search: google connection", "err", err)
		return
	}
	if g == nil {
		return
	}
	if _, err := g.accessToken(ctx); err != nil {
		m.noteGoogle(ctx, err)
		return
	}
	now := m.now()
	m.mu.Lock()
	props, err := m.gprops(ctx)
	m.mu.Unlock()
	if err != nil {
		return
	}
	hostsOf := map[string][]string{}
	for _, h := range findable {
		want := m.propFor(ctx, h)
		gp := props[want.Prop]
		if gp == nil {
			gp = &want
			gp.State, gp.Since = GVerifying, now
			props[gp.Prop] = gp
			m.mu.Lock()
			_ = m.saveGprop(ctx, gp)
			m.mu.Unlock()
		}
		hostsOf[gp.Prop] = append(hostsOf[gp.Prop], h)
	}
	for prop, gp := range props {
		if ctx.Err() != nil {
			return
		}
		if len(hostsOf[prop]) == 0 {
			continue // no findable address under it now; kept for when one comes back
		}
		switch gp.State {
		case GVerifying:
			if now.Before(gp.Next) {
				continue
			}
			m.verifyStep(ctx, g, conn, gp, now)
		case GFailed:
			if now.Before(gp.Next) {
				continue
			}
			gp.State, gp.Tries = GVerifying, 0
			m.verifyStep(ctx, g, conn, gp, now)
		case GVerified:
			// Owned already, but through someone else's proof: add its own.
			if !gp.Proved && !now.Before(gp.Next) {
				m.verifyStep(ctx, g, conn, gp, now)
			}
		}
		if gp.State == GVerified {
			m.afterVerified(ctx, g, gp, hostsOf[prop], now)
		}
		m.mu.Lock()
		_ = m.saveGprop(ctx, gp)
		m.mu.Unlock()
	}
}

// verifyStep moves a property one step towards verified with the
// account's own proof: get the token, publish it, ask Google to check. A
// site the account owns already counts as verified at once, so its data
// shows without waiting, and gets the proof in the passes after: while it
// waits it stays verified, whatever Google answers.
func (m *Module) verifyStep(ctx context.Context, g *gclient, conn *googleConn, gp *gprop, now time.Time) {
	site := gsite{Type: "INET_DOMAIN", Identifier: gp.Identifier}
	if gp.Method == "FILE" {
		site.Type = "SITE"
	}
	owned := gp.State == GVerified
	// stall: a step that didn't work. An owned property keeps its state and
	// tries again later; another fails as before.
	stall := func(why string, wait time.Duration) {
		if owned {
			gp.Next = now.Add(wait)
			return
		}
		m.gfail(gp, now, why)
	}
	if gp.Token == "" {
		if !owned {
			if mine, err := g.owns(ctx, site); err != nil {
				gp.Detail, gp.Next = "Google could not be asked: "+err.Error(), now.Add(time.Minute)
				return
			} else if mine {
				gp.State, gp.VerifiedAt, gp.Tries, gp.Next = GVerified, now, 0, time.Time{}
				gp.Detail = "Verified: " + conn.Email + " owns it in Search Console already."
				return
			}
		}
		tok, err := g.verificationToken(ctx, site, gp.Method)
		if err != nil {
			stall("Google gave no verification token: "+err.Error(), time.Hour)
			return
		}
		gp.Token = tok
		if gp.Method == "DNS_TXT" {
			rec := dnskit.Record{Type: "TXT", Name: gp.Identifier, Value: tok}
			if err := m.dnsAppender().AddRecords(ctx, []dnskit.Record{rec}, "search"); err != nil {
				gp.Token = ""
				stall("The TXT record could not be added: "+err.Error(), time.Hour)
				return
			}
			if !owned {
				gp.Detail = "Added Google's TXT record to " + gp.Identifier + "; waiting for Google to see it."
			}
		} else {
			if !owned {
				gp.Detail = "Serving Google's verification file on " + gp.Host + "; waiting for Google to read it."
			}
			if err := m.p.RefreshRoutes(ctx); err != nil {
				m.p.Log.Warn("search: routes", "err", err)
			}
		}
		gp.Next = now.Add(15 * time.Second)
		return
	}
	err := g.verify(ctx, site, gp.Method)
	if err != nil {
		gp.Tries++
		wait := time.Duration(min(gp.Tries, 30)) * 30 * time.Second
		if owned {
			gp.Next = now.Add(wait)
			return
		}
		if now.Sub(gp.Since) > gVerifyFor {
			m.gfail(gp, now, "Google still can't see the proof after a day: "+err.Error())
			return
		}
		gp.Next = now.Add(wait)
		if gp.Method == "DNS_TXT" {
			gp.Detail = "Waiting for Google to see the TXT record on " + gp.Identifier + " (tried " + itoa(gp.Tries) + " times)."
		} else {
			gp.Detail = "Waiting for Google to read the verification file on " + gp.Host + " (tried " + itoa(gp.Tries) + " times)."
		}
		return
	}
	gp.State, gp.Proved, gp.Tries, gp.Next, gp.Detail = GVerified, true, 0, time.Time{}, "Verified."
	if gp.VerifiedAt.IsZero() {
		gp.VerifiedAt = now
	}
}

func (m *Module) gfail(gp *gprop, now time.Time, why string) {
	gp.State, gp.Detail, gp.Next = GFailed, why, now.Add(time.Hour)
}

// afterVerified adds the property, submits each host's sitemap and pulls
// the search data when it is due.
func (m *Module) afterVerified(ctx context.Context, g *gclient, gp *gprop, hosts []string, now time.Time) {
	if !gp.Added {
		if err := g.addSite(ctx, gp.Prop); err != nil {
			gp.Detail = "Verified, but adding it to your Search Console failed: " + err.Error()
			return
		}
		gp.Added = true
	}
	if gp.Sitemaps == nil {
		gp.Sitemaps = map[string]string{}
	}
	for _, h := range hosts {
		// The sitemap goes to Google once; after that only when someone asks
		// (search ping). Google reads a submitted sitemap again by itself.
		r, _ := m.record(ctx, h)
		if r != nil && r.Checks.Robots.OK && r.Checks.Sitemap.OK && r.Checks.Sitemap.URL != "" {
			if gp.Sitemaps[h] == "" {
				if err := g.submitSitemap(ctx, gp.Prop, r.Checks.Sitemap.URL); err == nil {
					gp.Sitemaps[h] = r.Checks.Sitemap.URL
				}
			}
			// An index's children too, each once (a new one when the site
			// grows): Google often reads an index and finds no pages in it.
			submitChildren(ctx, g, gp, r.Checks.Sitemap.Children, false)
		}
		d := m.gdataFor(ctx, h)
		switch {
		case d == nil || now.Sub(d.At) >= gPullEvery && (d.Error == "" || now.Sub(d.TriedAt) >= time.Hour):
			m.pull(ctx, g, gp.Prop, h, gp.Sitemaps[h], d, now)
		case m.hist != nil && !d.HistDone && d.Error == "" && now.Sub(d.HistAt) >= time.Hour:
			// The history is still filling (or a read failed): carry on now
			// rather than at the next pull.
			m.pullHistory(ctx, g, gp.Prop, h, d, now)
			m.saveGdata(ctx, h, d)
		}
	}
}

// submitChildren submits an index's child sitemaps: the ones not sent yet,
// or all of them when again is set (someone asked).
func submitChildren(ctx context.Context, g *gclient, gp *gprop, children []string, again bool) {
	if gp.Children == nil {
		gp.Children = map[string]bool{}
	}
	for _, c := range children {
		if gp.Children[c] && !again {
			continue
		}
		if err := g.submitSitemap(ctx, gp.Prop, c); err == nil {
			gp.Children[c] = true
		}
	}
}

// resubmitSitemap sends a host's sitemap to Google again (someone asked)
// and reads back its status. Nothing happens without a verified property.
func (m *Module) resubmitSitemap(ctx context.Context, host string) error {
	g, _, err := m.gclientFor(ctx)
	if err != nil || g == nil {
		return err
	}
	r, _ := m.record(ctx, host)
	if r == nil || !r.Checks.Robots.OK || !r.Checks.Sitemap.OK || r.Checks.Sitemap.URL == "" {
		return nil
	}
	want := m.propFor(ctx, host)
	m.mu.Lock()
	props, err := m.gprops(ctx)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	gp := props[want.Prop]
	if gp == nil || gp.State != GVerified {
		return nil
	}
	feed := r.Checks.Sitemap.URL
	if err := g.submitSitemap(ctx, gp.Prop, feed); err != nil {
		return err
	}
	if gp.Sitemaps == nil {
		gp.Sitemaps = map[string]string{}
	}
	gp.Sitemaps[host] = feed
	submitChildren(ctx, g, gp, r.Checks.Sitemap.Children, true)
	m.mu.Lock()
	_ = m.saveGprop(ctx, gp)
	m.mu.Unlock()
	d := m.gdataFor(ctx, host)
	if d == nil {
		d = &gdata{}
	}
	if sm, err := g.sitemapStatus(ctx, gp.Prop, feed); err == nil {
		d.Sitemap = sm
		m.saveGdata(ctx, host, d)
	}
	return nil
}

// pull reads 28 days of web search for one host, and asks URL Inspection
// about a few pages.
func (m *Module) pull(ctx context.Context, g *gclient, prop, host, sitemap string, old *gdata, now time.Time) {
	d := &gdata{At: now}
	if old != nil {
		d.Inspected, d.InspectDay, d.InspectUsed, d.Sitemap = old.Inspected, old.InspectDay, old.InspectUsed, old.Sitemap
		d.HistFrom, d.HistDone, d.HistAt, d.Incomplete = old.HistFrom, old.HistDone, old.HistAt, old.Incomplete
	}
	if sitemap != "" {
		if sm, err := g.sitemapStatus(ctx, prop, sitemap); err == nil {
			// Google may report an index as read with no pages in it while
			// its children, submitted on their own, list them all.
			if r, _ := m.record(ctx, host); sm.Pages == 0 && r != nil {
				for _, c := range r.Checks.Sitemap.Children {
					if cs, err := g.sitemapStatus(ctx, prop, c); err == nil {
						sm.Pages += cs.Pages
						sm.Errors += cs.Errors
						sm.Warnings += cs.Warnings
					}
				}
			}
			d.Sitemap = sm
		}
	}
	from, to := now.AddDate(0, 0, -27), now
	d.From, d.To = from.Format(time.DateOnly), to.Format(time.DateOnly)
	filter := hostFilter(host)
	if rows, err := g.query(ctx, prop, from, to, []string{"date"}, filter, 100); err == nil {
		var pos, impr float64
		for _, r := range rows {
			d.Daily = append(d.Daily, GDay{Date: r.Keys[0], Clicks: int(r.Clicks), Impressions: int(r.Impressions)})
			d.Clicks += int(r.Clicks)
			d.Impressions += int(r.Impressions)
			pos += r.Position * r.Impressions
			impr += r.Impressions
		}
		if impr > 0 {
			d.Position = round1(pos / impr)
			d.CTR = round3(float64(d.Clicks) / impr)
		}
	} else {
		m.noteGoogle(ctx, err)
		if old == nil {
			old = &gdata{}
		}
		old.Error, old.TriedAt = "Google's search data could not be read: "+err.Error(), now
		m.saveGdata(ctx, host, old) // keep what was there; try at the next pass (old.At stays)
		return
	}
	m.noteGoogle(ctx, nil)
	// Google ranks by clicks alone, so with few clicks its first rows are
	// ties in its own order: take more and rank by impressions too.
	top := func(dim string) []GTop {
		rows, err := g.query(ctx, prop, from, to, []string{dim}, filter, 1000)
		if err != nil {
			return nil
		}
		var out []GTop
		for _, r := range rows {
			k := r.Keys[0]
			if dim == "page" {
				k = strings.TrimPrefix(k, "https://"+host)
			}
			out = append(out, GTop{Key: k, Clicks: int(r.Clicks), Impressions: int(r.Impressions), Position: round1(r.Position)})
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Clicks != out[j].Clicks {
				return out[i].Clicks > out[j].Clicks
			}
			if out[i].Impressions != out[j].Impressions {
				return out[i].Impressions > out[j].Impressions
			}
			return out[i].Key < out[j].Key
		})
		return out[:min(len(out), 10)]
	}
	d.Queries, d.Pages = top("query"), top("page")
	m.inspectSome(ctx, g, prop, host, d, now)
	m.pullHistory(ctx, g, prop, host, d, now)
	m.saveGdata(ctx, host, d)
}

// hostFilter keeps a property's search data to one host's pages.
func hostFilter(host string) map[string]any {
	return map[string]any{"dimension": "page", "operator": "includingRegex", "expression": "^https://" + regexpQuote(host) + "/"}
}

const (
	gRecentDays = 10    // read again at every pull: Google revises its last few days
	gChunkDays  = 30    // the history fills a month per read, newest first
	gHistRows   = 25000 // rows per request, Google's most
	gHistPages  = 4     // requests per month and dimension, at most
)

// pullHistory stores the host's searches day by day: the last few days at
// every pull, and, until the store reaches as far back as Google keeps (16
// months), each month before what it holds. A read that fails stops it; the
// next pass carries on from there.
func (m *Module) pullHistory(ctx context.Context, g *gclient, prop, host string, d *gdata, now time.Time) {
	if m.hist == nil {
		return
	}
	d.HistAt = now
	r, err := m.record(ctx, host)
	if err != nil || r == nil {
		return // not looked at yet: the next pass has it
	}
	day := func(t time.Time) string { return t.UTC().Format(time.DateOnly) }
	from := now.AddDate(0, 0, 1-gRecentDays)
	inc, err := m.pullRange(ctx, g, r.Project, prop, host, from, now)
	if err != nil {
		m.p.Log.Warn("search: google history", "host", host, "err", err)
		return
	}
	d.Incomplete = inc
	if d.HistFrom == "" || d.HistFrom > day(from) {
		d.HistFrom = day(from)
	}
	floor := now.Add(-histKeep)
	for !d.HistDone && ctx.Err() == nil {
		first, err := time.Parse(time.DateOnly, d.HistFrom)
		if err != nil {
			d.HistFrom = day(from)
			return
		}
		end := first.AddDate(0, 0, -1)
		if end.Before(floor) {
			d.HistDone = true
			return
		}
		start := end.AddDate(0, 0, 1-gChunkDays)
		if start.Before(floor) {
			start = floor
		}
		if _, err := m.pullRange(ctx, g, r.Project, prop, host, start, end); err != nil {
			m.p.Log.Warn("search: google history", "host", host, "err", err)
			return
		}
		d.HistFrom = day(start)
	}
}

// pullRange reads one host's days, queries and pages from..to and replaces
// what the store holds for those days. It returns the first day Google is
// still filling in, when Google says.
func (m *Module) pullRange(ctx context.Context, g *gclient, project, prop, host string, from, to time.Time) (string, error) {
	filter := hostFilter(host)
	var sets [3][]gscRow
	var incomplete string
	for i, dims := range [][]string{{"date"}, {"date", "query"}, {"date", "page"}} {
		rows, inc, err := gscRows(ctx, g, prop, from, to, dims, filter)
		if err != nil {
			return "", err
		}
		sets[i] = rows
		if i == 0 {
			incomplete = inc
		}
	}
	return incomplete, m.hist.putGSC(ctx, project, host, from.UTC().Format(time.DateOnly), to.UTC().Format(time.DateOnly), sets[0], sets[1], sets[2])
}

func gscRows(ctx context.Context, g *gclient, prop string, from, to time.Time, dims []string, filter map[string]any) ([]gscRow, string, error) {
	var out []gscRow
	var incomplete string
	for page := range gHistPages {
		rows, inc, err := g.queryAt(ctx, prop, from, to, dims, filter, gHistRows, page*gHistRows)
		if err != nil {
			return nil, "", err
		}
		if page == 0 {
			incomplete = inc
		}
		for _, r := range rows {
			if len(r.Keys) < len(dims) {
				continue
			}
			x := gscRow{Day: r.Keys[0], Clicks: int(r.Clicks), Impression: int(r.Impressions), Pos: r.Position * r.Impressions}
			if len(dims) > 1 {
				x.Key = r.Keys[1]
			}
			out = append(out, x)
		}
		if len(rows) < gHistRows {
			break
		}
	}
	return out, incomplete, nil
}

// inspectSome asks URL Inspection about up to gInspectDaily pages a day:
// pages never asked about first, then the oldest answers.
func (m *Module) inspectSome(ctx context.Context, g *gclient, prop, host string, d *gdata, now time.Time) {
	day := now.UTC().Format(time.DateOnly)
	if d.InspectDay != day {
		d.InspectDay, d.InspectUsed = day, 0
	}
	if d.Inspected == nil {
		d.Inspected = map[string]gInspectSeen{}
	}
	pages := m.snapshot(ctx, host)
	urls := sortedKeys(pages)
	if len(urls) == 0 {
		urls = []string{"https://" + host + "/"}
	}
	for u := range d.Inspected {
		if _, ok := pages[u]; !ok && len(pages) > 0 {
			delete(d.Inspected, u) // gone from the sitemap
		}
	}
	sort.SliceStable(urls, func(i, j int) bool { return d.Inspected[urls[i]].At.Before(d.Inspected[urls[j]].At) })
	for _, u := range urls {
		if d.InspectUsed >= gInspectDaily || ctx.Err() != nil {
			return
		}
		if seen, ok := d.Inspected[u]; ok && now.Sub(seen.At) < seen.stands() {
			continue
		}
		r, err := g.inspect(ctx, prop, u)
		d.InspectUsed++
		if err != nil {
			return
		}
		d.Inspected[u] = gInspectSeen{At: now, Verdict: r.Verdict, Coverage: r.Coverage}
	}
}

// googleHost is the Google part of a host's status.
func (m *Module) googleHost(ctx context.Context, host string) *GoogleHost {
	conn, _ := m.googleConn(ctx)
	if conn == nil {
		return &GoogleHost{State: "not_connected"}
	}
	want := m.propFor(ctx, host)
	m.mu.Lock()
	props, _ := m.gprops(ctx)
	m.mu.Unlock()
	gp := props[want.Prop]
	if gp == nil {
		return &GoogleHost{State: GVerifying, Property: want.Prop, Detail: "Starting in a moment."}
	}
	out := &GoogleHost{State: gp.State, Property: gp.Prop, Detail: gp.Detail, Error: conn.Error}
	if d := m.gdataFor(ctx, host); d != nil {
		if out.Error == "" {
			out.Error = d.Error
		}
		if !d.At.IsZero() {
			at := d.At
			out.PulledAt = &at
		}
		out.Clicks, out.Impressions, out.CTR, out.Position = d.Clicks, d.Impressions, d.CTR, d.Position
		if out.From, out.To = d.From, d.To; d.To != "" {
			out.Complete = completeAt(d).Format(time.DateOnly)
		}
		out.Daily, out.Queries, out.Pages, out.Sitemap = d.Daily, d.Queries, d.Pages, d.Sitemap
		if len(d.Inspected) > 0 {
			ic := &GIndexCount{}
			for u, s := range d.Inspected {
				ic.Checked++
				if s.Verdict == "PASS" {
					ic.Indexed++
				} else {
					ic.NotIndexed = append(ic.NotIndexed, GNotYet{URL: u, Coverage: s.Coverage, At: s.At.Format(time.RFC3339)})
				}
			}
			sort.Slice(ic.NotIndexed, func(i, j int) bool { return ic.NotIndexed[i].URL < ic.NotIndexed[j].URL })
			if len(ic.NotIndexed) > 20 {
				ic.NotIndexed = ic.NotIndexed[:20]
			}
			out.Index = ic
		}
	}
	return out
}

// googleRoutes serve Google's verification files on hosts verified by FILE.
func (m *Module) googleRoutes(ctx context.Context) []edge.Route {
	if m.p == nil || m.p.DB == nil {
		return nil
	}
	props, err := m.gprops(ctx)
	if err != nil {
		return nil
	}
	var out []edge.Route
	for _, gp := range props {
		if gp.Method == "FILE" && gp.Token != "" && gp.Host != "" {
			out = append(out, edge.Route{Host: gp.Host, PathPrefix: "/" + gp.Token, Body: "google-site-verification: " + gp.Token})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}

func regexpQuote(s string) string {
	return strings.NewReplacer(".", `\.`, "-", `\-`).Replace(s)
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }
func round3(f float64) float64 { return float64(int(f*1000+0.5)) / 1000 }

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
