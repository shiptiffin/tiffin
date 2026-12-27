package analytics

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/analytics/enrich"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Hit is one raw observation before enrichment. IP and UA are used to
// derive the visitor hash, country and device, then dropped.
type Hit struct {
	At       time.Time
	Project  string
	App      string
	Kind     string // pageview | event
	Name     string
	URL      string // full URL, or a path with Host set
	Host     string
	Referrer string
	IP       string
	UA       string
	Props    map[string]any
	Src      string // edge | script | server
	GPC      bool   // the browser sent Global Privacy Control: not counted
	// Lang is whether the request carried Accept-Language, as every
	// browser's requests do. Edge and script hits without it are bots.
	Lang bool
	// FirstVisit is the first-visit cookie's id the edge named, if any.
	FirstVisit string
	// Experiments is the versions the edge gave the visitor (edgelog.Entry).
	Experiments string
	// NotBrowser is why the edge saw that the request did not come from a
	// browser (edge hits only; see edgeNotBrowser), or "".
	NotBrowser string
}

// SessionIdle ends a session after this much inactivity.
const SessionIdle = 30 * time.Minute

type sessKey struct {
	project, app string
	visitor      int64
}

type sess struct {
	id    int64
	last  time.Time
	touch Touch
	// The last page view: one page reported twice, by the edge and by the
	// script, is one view.
	page, pageSrc string
	pageAt        time.Time
}

// again reports whether a page view is the last one told by the other
// source. A script that changes the address and then loads the page after
// all (Astro's router, when it can't swap it in) makes both speak.
func (s *sess) again(ev *Event) bool {
	d := ev.TS.Sub(s.pageAt).Abs()
	was := s.page == ev.Path && s.pageSrc != ev.Src && d <= 2*time.Second
	s.page, s.pageSrc, s.pageAt = ev.Path, ev.Src, ev.TS
	return was
}

// visKey is a visitor of a project, on any of its apps.
type visKey struct {
	project string
	visitor int64
}

// Touch is where a visit came from: its first hit's source, campaign tags
// and page. Attribution saves it with an account that signs up during the
// visit.
type Touch struct {
	ID          int64     `json:"-"` // its row in people.touches, once it has one
	Session     int64     `json:"session,omitempty"`
	At          time.Time `json:"at"`
	Source      string    `json:"source"`
	RefHost     string    `json:"refHost"`
	UTMSource   string    `json:"utmSource"`
	UTMMedium   string    `json:"utmMedium"`
	UTMCampaign string    `json:"utmCampaign"`
	Landing     string    `json:"landing"`
	Country     string    `json:"country"`
}

func touchOf(e *Event) Touch {
	return Touch{Session: e.Session, At: e.TS, Source: e.RefSource, RefHost: e.RefHost, UTMSource: e.UTMSource,
		UTMMedium: e.UTMMedium, UTMCampaign: e.UTMCamp, Landing: e.Path, Country: e.Country}
}

// Stats count what the pipeline did since start.
type Stats struct {
	Accepted int64 `json:"accepted"`
	Bots     int64 `json:"bots" doc:"Hits dropped as bots, crawlers, monitors, scripts, cloud servers, referrer spam, or page requests no browser sends (HTTP/1.x, an HTTP library's Accept-Encoding, a link followed from a page never loaded)"`
	OptedOut int64 `json:"optedOut" doc:"Hits not counted because the browser sent Global Privacy Control"`
	Invalid  int64 `json:"invalid"`
	Buffered int   `json:"buffered"`
	Failed   int64 `json:"failed" doc:"Events lost because the store refused them, or because the store fell so far behind that the buffer was full"`
}

// Buffer limits: past them, new events are dropped (and counted as
// failed) instead of growing the box's memory while the store is slow.
const (
	maxBufferedEvents = 100000
	maxBufferedBytes  = 64 << 20
)

// size approximates an event's memory.
func (e *Event) size() int {
	return 160 + len(e.Project) + len(e.App) + len(e.Name) + len(e.Host) + len(e.Path) + len(e.RefSource) + len(e.RefHost) +
		len(e.UTMSource) + len(e.UTMMedium) + len(e.UTMCamp) + len(e.Props) + len(e.Person)
}

// Pipeline enriches hits, assigns visitors and sessions, buffers events and
// writes them to the store in batches (every second or 1000 events), one
// batch at a time. It also feeds the realtime view.
type Pipeline struct {
	Store  Store
	Bots   *enrich.Bots
	Agents *enrich.Agents
	Geo    *enrich.Geo
	RT     *Realtime
	Now    func() time.Time
	// Own reports whether a referrer URL is a page of project: moving
	// between a project's apps and hosts is not a referral. Optional.
	Own func(ctx context.Context, project, ref string) bool
	// Settings returns a project's settings: without attribution, campaign
	// tags are dropped. Optional (nil keeps them).
	Settings func(ctx context.Context, project string) Settings
	// Checkout notes a visitor coming back from a payment provider's
	// checkout with its session id (attribution only). Optional.
	Checkout func(project, checkoutID string, touch Touch, at time.Time)
	// FirstVisit keeps where a visit came from under the first-visit
	// cookie's id; the first one kept wins. Optional.
	FirstVisit func(project, id string, touch Touch)

	mu       sync.Mutex
	buf      []Event
	bufBytes int
	away     bool // the last flush failed because the database is down
	sessions map[sessKey]*sess
	latest   map[visKey]*sess   // each visitor's latest visit on any app of the project
	dirty    map[[3]string]bool // project, app, day with stored events needing a rollup
	gone     map[string]bool    // projects whose analytics was deleted: their hits are dropped
	salts    map[string][]byte  // day -> visitor salt, the last few days
	stats    Stats
	flushMu  sync.Mutex  // one flush (or deletion) at a time
	flushing atomic.Bool // a flush started by a full buffer is running
}

func (pl *Pipeline) now() time.Time {
	if pl.Now != nil {
		return pl.Now()
	}
	return time.Now()
}

// Stats returns counters.
func (pl *Pipeline) Stats() Stats {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	s := pl.stats
	s.Buffered = len(pl.buf)
	return s
}

// visitor is the visitor's hash for day: one per person and project, so a
// person on two apps of a project is one visitor of the project.
func (pl *Pipeline) visitor(ctx context.Context, day, project, ip, ua string) int64 {
	if ip == "" && ua == "" {
		return 0
	}
	salt, err := pl.salt(ctx, day)
	if err != nil {
		return 0
	}
	m := hmac.New(sha256.New, salt)
	m.Write([]byte(project + "\x00" + ip + "\x00" + ua))
	v := int64(binary.BigEndian.Uint64(m.Sum(nil)[:8]) >> 1)
	if v == 0 {
		v = 1
	}
	return v
}

// salt is the store's salt for day, cached: one fewer query per hit.
func (pl *Pipeline) salt(ctx context.Context, day string) ([]byte, error) {
	pl.mu.Lock()
	salt, ok := pl.salts[day]
	pl.mu.Unlock()
	if ok {
		return salt, nil
	}
	salt, err := pl.Store.Salt(ctx, day)
	if err != nil {
		return nil, err
	}
	pl.mu.Lock()
	if pl.salts == nil {
		pl.salts = map[string][]byte{}
	}
	pl.salts[day] = salt
	old := dayOf(pl.now().Add(-48 * time.Hour))
	for d := range pl.salts { // the store forgets salts after two days; so does the cache
		if d < old {
			delete(pl.salts, d)
		}
	}
	pl.mu.Unlock()
	return salt, nil
}

func randID() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int64(binary.BigEndian.Uint64(b[:]) >> 1)
}

// Add processes one hit. It returns false (and why) when the hit is dropped.
func (pl *Pipeline) Add(ctx context.Context, h Hit) (bool, string) {
	if h.At.IsZero() {
		h.At = pl.now()
	}
	h.At = h.At.UTC()
	if h.GPC {
		pl.mu.Lock()
		pl.stats.OptedOut++
		pl.mu.Unlock()
		return false, "global privacy control"
	}
	if why := pl.bot(h); why != "" {
		pl.mu.Lock()
		pl.stats.Bots++
		pl.mu.Unlock()
		return false, why
	}
	page := enrich.ParsePage(h.URL, h.Host)
	var set Settings
	if pl.Settings != nil {
		set = pl.Settings(ctx, h.Project)
		if !set.Campaigns {
			page.UTM = map[string]string{} // Basic analytics keeps no campaign tags
		}
	} else {
		set = Settings{Campaigns: true}
	}
	if !page.Valid && h.Kind == "pageview" {
		pl.mu.Lock()
		pl.stats.Invalid++
		pl.mu.Unlock()
		return false, "invalid url"
	}
	day := dayOf(h.At)
	vis := pl.visitor(ctx, day, h.Project, h.IP, h.UA)
	var before int64 // the visitor's hash yesterday, in the first half hour of a day
	if vis != 0 && h.At.Sub(h.At.Truncate(24*time.Hour)) < SessionIdle {
		before = pl.visitor(ctx, dayOf(h.At.AddDate(0, 0, -1)), h.Project, h.IP, h.UA)
	}
	if pl.Own != nil && h.Referrer != "" && pl.Own(ctx, h.Project, h.Referrer) {
		h.Referrer = ""
	}
	src, refHost := enrich.Referrer(h.Referrer, page.Host, page.UTM)
	ag := enrich.Agent{}
	if h.UA != "" {
		ag = pl.Agents.Parse(h.UA)
	}
	ev := Event{TS: h.At, Project: h.Project, App: h.App, Kind: h.Kind, Name: h.Name, Host: page.Host, Path: page.Path,
		RefSource: src, RefHost: refHost, UTMSource: page.UTM["utm_source"], UTMMedium: page.UTM["utm_medium"], UTMCamp: page.UTM["utm_campaign"],
		Country: pl.Geo.Country(h.IP), Browser: ag.Browser, OS: ag.OS, Device: ag.Device, Visitor: vis, Src: h.Src, Given: given(h.Experiments)}
	if ev.Kind == "pageview" {
		ev.Name = "pageview"
	}
	if len(h.Props) > 0 {
		clean := map[string]any{}
		for k, v := range h.Props {
			if len(clean) >= 30 || len(k) > 64 {
				continue
			}
			switch x := v.(type) {
			case string:
				// Addresses lose what a page's own address loses.
				if strings.HasPrefix(x, "/") || h.Name == "$click" && k == "to" {
					x = enrich.RedactPath(x)
				} else if strings.HasPrefix(x, "https://") || strings.HasPrefix(x, "http://") {
					x = enrich.StripQuery(x)
				}
				if len(x) > 500 {
					x = x[:500]
				}
				clean[k] = x
			case float64, bool, int, int64:
				clean[k] = x
			}
		}
		b, _ := json.Marshal(clean)
		ev.Props = string(b)
	}
	pl.mu.Lock()
	if pl.gone[h.Project] {
		pl.mu.Unlock()
		return false, "analytics is off for this project"
	}
	if len(pl.buf) >= maxBufferedEvents || pl.bufBytes+ev.size() > maxBufferedBytes {
		pl.stats.Failed++
		pl.mu.Unlock()
		return false, "the store is behind; try again shortly"
	}
	twice := false
	if vis == 0 {
		// No IP and no user agent (a server event): nothing links it to
		// other hits, so it is a visitor and a visit of its own.
		ev.Visitor, ev.Session = randID(), randID()
	} else {
		if pl.sessions == nil {
			pl.sessions = map[sessKey]*sess{}
		}
		k := sessKey{h.Project, h.App, vis}
		s := pl.sessions[k]
		if (s == nil || h.At.Sub(s.last) > SessionIdle) && before != 0 {
			// Hashes change at midnight UTC; a visit going on then
			// continues under the new day's hash.
			bk := sessKey{h.Project, h.App, before}
			if b := pl.sessions[bk]; b != nil && h.At.Sub(b.last) <= SessionIdle {
				s = b
				pl.sessions[k] = b
				delete(pl.sessions, bk)
			}
		}
		if s == nil || h.At.Sub(s.last) > SessionIdle {
			s = &sess{id: randID()}
			pl.sessions[k] = s
			ev.Session = s.id
			s.touch = touchOf(&ev)
			if l := pl.latest[visKey{h.Project, vis}]; l != nil && h.At.Sub(l.last) <= SessionIdle {
				// Moving on to another app of the project: still the same
				// visit for attribution, which came from where that one did.
				s.touch = l.touch
			}
		}
		if h.At.After(s.last) {
			s.last = h.At
		}
		ev.Session = s.id
		twice = ev.Kind == "pageview" && s.again(&ev)
		if pl.latest == nil {
			pl.latest = map[visKey]*sess{}
		}
		pl.latest[visKey{h.Project, vis}] = s
	}
	var back, first Touch
	firstID := ""
	if h.FirstVisit != "" && set.FirstVisitCookie != "" && set.FirstVisitCookie != "off" && pl.FirstVisit != nil && ev.Kind == "pageview" && vis != 0 {
		if s := pl.latest[visKey{h.Project, vis}]; s != nil {
			firstID, first = h.FirstVisit, s.touch
			first.Session = 0
			ev.Person = h.FirstVisit
		}
	}
	checkout := ""
	if set.Attribution && pl.Checkout != nil && ev.Kind == "pageview" {
		if id := page.CheckoutID; id != "" {
			checkout, back = id, Touch{Session: ev.Session}
			if s := pl.latest[visKey{h.Project, vis}]; vis != 0 && s != nil {
				back = s.touch
			}
		}
	}
	if !twice {
		pl.buf = append(pl.buf, ev)
		pl.bufBytes += ev.size()
		pl.stats.Accepted++
	}
	full := len(pl.buf) >= 1000
	pl.mu.Unlock()
	if checkout != "" {
		pl.Checkout(h.Project, checkout, back, h.At)
	}
	if firstID != "" {
		pl.FirstVisit(h.Project, firstID, first)
	}
	if pl.RT != nil && ev.Kind != kindAuto && !twice {
		pl.RT.Add(ev)
	}
	// One early flush at a time: a flood must not stack up goroutines
	// waiting for the store.
	if full && pl.flushing.CompareAndSwap(false, true) {
		go func() {
			defer pl.flushing.Store(false)
			_ = pl.Flush(context.WithoutCancel(ctx))
		}()
	}
	return true, ""
}

// bot returns why a hit is not a person, or "".
func (pl *Pipeline) bot(h Hit) string {
	switch {
	case (h.Src != "server" || h.UA != "") && pl.Bots.IsBot(h.UA):
		return "bot"
	case h.Src != "server" && !h.Lang:
		return "bot: no Accept-Language"
	case h.IP != "" && enrich.Datacenter(h.IP):
		return "bot: cloud server IP"
	case h.Referrer != "" && enrich.SpamReferrer(h.Referrer):
		return "referrer spam"
	case h.NotBrowser != "":
		return h.NotBrowser
	}
	return ""
}

// Flush writes buffered events. On failure they stay buffered (capped).
func (pl *Pipeline) Flush(ctx context.Context) error {
	pl.flushMu.Lock()
	defer pl.flushMu.Unlock()
	return pl.flush(ctx)
}

func (pl *Pipeline) flush(ctx context.Context) error {
	pl.mu.Lock()
	batch, bytes := pl.buf, pl.bufBytes
	pl.buf, pl.bufBytes = nil, 0
	pl.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	if err := pl.Store.Insert(ctx, batch); err != nil {
		pl.mu.Lock()
		pl.away = errors.Is(err, platform.ErrDatabaseStarting)
		if len(pl.buf)+len(batch) <= maxBufferedEvents && pl.bufBytes+bytes <= maxBufferedBytes {
			pl.buf = append(batch, pl.buf...)
			pl.bufBytes += bytes
		} else {
			pl.stats.Failed += int64(len(batch))
		}
		pl.mu.Unlock()
		return err
	}
	// The days are dirty once their events are stored: marked earlier, a
	// rollup could run before the event it was for is in the store.
	pl.mu.Lock()
	pl.away = false
	if pl.dirty == nil {
		pl.dirty = map[[3]string]bool{}
	}
	for i := range batch {
		pl.dirty[[3]string{batch[i].Project, batch[i].App, dayOf(batch[i].TS)}] = true
	}
	pl.mu.Unlock()
	return nil
}

// Away says that what is buffered can't be stored for now: the database is
// down. Who can wait before adding more, does.
func (pl *Pipeline) Away() bool {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	return pl.away && len(pl.buf) > 0
}

// Forget drops everything pending for project (buffered events, days to
// roll up, sessions, realtime) after any flush or rollup in progress, and drops its
// hits from now on, until Revive. Call it before deleting the project's
// stored data, so nothing pending writes it back.
func (pl *Pipeline) Forget(project string) {
	pl.flushMu.Lock()
	defer pl.flushMu.Unlock()
	pl.mu.Lock()
	if pl.gone == nil {
		pl.gone = map[string]bool{}
	}
	pl.gone[project] = true
	keep, bytes := pl.buf[:0], 0
	for _, e := range pl.buf {
		if e.Project != project {
			keep = append(keep, e)
			bytes += e.size()
		}
	}
	clear(pl.buf[len(keep):])
	pl.buf, pl.bufBytes = keep, bytes
	for k := range pl.dirty {
		if k[0] == project {
			delete(pl.dirty, k)
		}
	}
	for k := range pl.sessions {
		if k.project == project {
			delete(pl.sessions, k)
		}
	}
	for k := range pl.latest {
		if k.project == project {
			delete(pl.latest, k)
		}
	}
	pl.mu.Unlock()
	if pl.RT != nil {
		pl.RT.Forget(project)
	}
}

// Revive accepts project's hits again (analytics was turned back on).
func (pl *Pipeline) Revive(project string) {
	pl.mu.Lock()
	delete(pl.gone, project)
	pl.mu.Unlock()
}

// RollupDirty flushes and recomputes the rollups of every day that got
// events since the last call.
func (pl *Pipeline) RollupDirty(ctx context.Context) error {
	pl.flushMu.Lock() // a deletion waits for the rollups too
	defer pl.flushMu.Unlock()
	if err := pl.flush(ctx); err != nil {
		return err
	}
	pl.mu.Lock()
	days := make([][3]string, 0, len(pl.dirty))
	for k := range pl.dirty {
		days = append(days, k)
	}
	pl.dirty = nil
	pl.mu.Unlock()
	for i, k := range days {
		if err := pl.Store.Rollup(ctx, k[0], k[1], k[2]); err != nil {
			// This day and every one not reached yet stay due.
			pl.mu.Lock()
			if pl.dirty == nil {
				pl.dirty = map[[3]string]bool{}
			}
			for _, k := range days[i:] {
				if !pl.gone[k[0]] {
					pl.dirty[k] = true
				}
			}
			pl.mu.Unlock()
			return err
		}
	}
	return nil
}

// Restore rebuilds sessions and the realtime view from recent events after
// a restart. What came in since is known already.
func (pl *Pipeline) Restore(ctx context.Context, restart time.Time) error {
	evs, err := pl.Store.Recent(ctx, pl.now().Add(-time.Hour))
	if err != nil {
		return err
	}
	evs = slices.DeleteFunc(evs, func(e Event) bool { return e.TS.After(restart) })
	pl.mu.Lock()
	if pl.sessions == nil {
		pl.sessions = map[sessKey]*sess{}
	}
	if pl.latest == nil {
		pl.latest = map[visKey]*sess{}
	}
	for _, e := range evs { // oldest first: a visit's first event is its touch
		if e.Visitor == 0 || e.Session == 0 {
			continue
		}
		k := sessKey{e.Project, e.App, e.Visitor}
		s := pl.sessions[k]
		if s != nil && s.last.After(e.TS) {
			continue // seen since: a restore that had to wait for the database
		}
		if s == nil || s.id != e.Session {
			s = &sess{id: e.Session, touch: touchOf(&e)}
			pl.sessions[k] = s
		}
		if e.TS.After(s.last) {
			s.last = e.TS
		}
		pl.latest[visKey{e.Project, e.Visitor}] = s
	}
	pl.mu.Unlock()
	if pl.RT != nil {
		for _, e := range evs {
			pl.RT.Add(e)
		}
	}
	return nil
}

// Prune forgets idle sessions.
func (pl *Pipeline) Prune() {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	cut := pl.now().Add(-SessionIdle)
	for k, s := range pl.sessions {
		if s.last.Before(cut) {
			delete(pl.sessions, k)
		}
	}
	for k, s := range pl.latest {
		if s.last.Before(cut) {
			delete(pl.latest, k)
		}
	}
}

// Visit returns the visit going on now for the person behind ip and ua on
// any app of project, and where it came from. Sign-ups join it this way:
// the account gets the visit's source.
func (pl *Pipeline) Visit(ctx context.Context, project, ip, ua string, at time.Time) (Touch, bool) {
	_, t, ok := pl.going(ctx, project, ip, ua, at)
	return t, ok
}

// going is the visit going on now for the person behind ip and ua: its id,
// and where it came from.
func (pl *Pipeline) going(ctx context.Context, project, ip, ua string, at time.Time) (int64, Touch, bool) {
	if at.IsZero() {
		at = pl.now()
	}
	at = at.UTC()
	vis := pl.visitor(ctx, dayOf(at), project, ip, ua)
	if vis == 0 {
		return 0, Touch{}, false
	}
	keys := []visKey{{project, vis}}
	if at.Sub(at.Truncate(24*time.Hour)) < SessionIdle {
		if b := pl.visitor(ctx, dayOf(at.AddDate(0, 0, -1)), project, ip, ua); b != 0 {
			keys = append(keys, visKey{project, b})
		}
	}
	pl.mu.Lock()
	defer pl.mu.Unlock()
	for _, k := range keys {
		if s := pl.latest[k]; s != nil && at.Sub(s.last) <= SessionIdle {
			return s.id, s.touch, true
		}
	}
	return 0, Touch{}, false
}

// Run flushes every second, rolls up every 10 seconds and prunes sessions.
func (pl *Pipeline) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = pl.RollupDirty(fctx)
			cancel()
			return
		case <-t.C:
		}
		n++
		_ = pl.Flush(ctx)
		if n%10 == 0 {
			_ = pl.RollupDirty(ctx)
		}
		if n%60 == 0 {
			pl.Prune()
			if pl.RT != nil {
				pl.RT.Sweep(pl.now())
			}
		}
	}
}

// ---- realtime ----

const rtMinutes = 60

type rtMinute struct {
	minute    int64
	pageviews int64
	events    int64
	visitors  map[int64]struct{}
	pages     map[string]int64
	refs      map[string]int64
	countries map[string]int64
}

// Realtime keeps the last hour per app in memory, minute by minute. It is
// what "right now" reads, so dashboards never touch the event store. Each
// minute counts at most maxRTVisitors visitors and maxRTKeys pages and
// sources (the rest of the pages count as "(other)"), and Sweep frees
// minutes that left the window, so a flood cannot grow it without bound.
type Realtime struct {
	mu   sync.Mutex
	apps map[[2]string]*[rtMinutes]rtMinute
}

// Realtime limits per app and minute.
const (
	maxRTVisitors = 5000
	maxRTKeys     = 500
)

// Add records one event.
func (r *Realtime) Add(e Event) {
	min := e.TS.Unix() / 60
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.apps == nil {
		r.apps = map[[2]string]*[rtMinutes]rtMinute{}
	}
	k := [2]string{e.Project, e.App}
	ring := r.apps[k]
	if ring == nil {
		ring = &[rtMinutes]rtMinute{}
		r.apps[k] = ring
	}
	b := &ring[min%rtMinutes]
	if b.minute != min {
		if b.minute > min {
			return // older than the window
		}
		*b = rtMinute{minute: min, visitors: map[int64]struct{}{}, pages: map[string]int64{}, refs: map[string]int64{}, countries: map[string]int64{}}
	}
	if e.Kind == "event" {
		b.events++
		return
	}
	b.pageviews++
	if e.Visitor != 0 && len(b.visitors) < maxRTVisitors {
		b.visitors[e.Visitor] = struct{}{}
	}
	bump(b.pages, e.Path)
	if e.RefSource != "" {
		bump(b.refs, e.RefSource)
	}
	if e.Country != "" {
		bump(b.countries, e.Country)
	}
}

// bump counts k in m, or "(other)" once m holds maxRTKeys keys.
func bump(m map[string]int64, k string) {
	if _, ok := m[k]; !ok && len(m) >= maxRTKeys {
		k = "(other)"
	}
	m[k]++
}

// Sweep frees the minutes that left the window, and apps with none left.
func (r *Realtime) Sweep(now time.Time) {
	oldest := now.Unix()/60 - rtMinutes + 1
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, ring := range r.apps {
		live := false
		for i := range ring {
			if ring[i].minute < oldest {
				ring[i] = rtMinute{}
			} else {
				live = true
			}
		}
		if !live {
			delete(r.apps, k)
		}
	}
}

// Forget drops a project's realtime view.
func (r *Realtime) Forget(project string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k := range r.apps {
		if k[0] == project {
			delete(r.apps, k)
		}
	}
}

// RealtimeView is "right now" for one app or a whole project.
type RealtimeView struct {
	Project      string        `json:"project"`
	App          string        `json:"app,omitempty"`
	At           time.Time     `json:"at"`
	VisitorsNow  int           `json:"visitorsNow" doc:"Distinct visitors in the last 5 minutes"`
	Visitors30m  int           `json:"visitors30m" doc:"Distinct visitors in the last 30 minutes"`
	Pageviews30m int64         `json:"pageviews30m"`
	Events30m    int64         `json:"events30m" doc:"Custom events in the last 30 minutes"`
	PerMinute    []MinutePoint `json:"perMinute" doc:"The last 30 minutes, oldest first"`
	TopPages     []RTCount     `json:"topPages"`
	TopSources   []RTCount     `json:"topSources"`
	TopCountries []RTCount     `json:"topCountries"`
}

// MinutePoint is one minute of realtime.
type MinutePoint struct {
	T         time.Time `json:"t"`
	Pageviews int64     `json:"pageviews"`
	Visitors  int       `json:"visitors"`
}

// View aggregates the last 30 minutes for project (and app, if set).
func (r *Realtime) View(project, app string, now time.Time) RealtimeView {
	v := RealtimeView{Project: project, App: app, At: now.UTC(), PerMinute: []MinutePoint{}}
	cur := now.Unix() / 60
	vis5, vis30 := map[int64]struct{}{}, map[int64]struct{}{}
	pages, refs, countries := map[string]int64{}, map[string]int64{}, map[string]int64{}
	per := make([]MinutePoint, 30)
	r.mu.Lock()
	for k, ring := range r.apps {
		if k[0] != project || (app != "" && k[1] != app) {
			continue
		}
		for i := int64(0); i < 30; i++ {
			min := cur - i
			b := &ring[((min%rtMinutes)+rtMinutes)%rtMinutes]
			if b.minute != min {
				continue
			}
			idx := 29 - i
			per[idx].Pageviews += b.pageviews
			v.Pageviews30m += b.pageviews
			v.Events30m += b.events
			for id := range b.visitors {
				vis30[id] = struct{}{}
				if i < 5 {
					vis5[id] = struct{}{}
				}
			}
			per[idx].Visitors += len(b.visitors)
			for p, n := range b.pages {
				pages[p] += n
			}
			for p, n := range b.refs {
				refs[p] += n
			}
			for p, n := range b.countries {
				countries[p] += n
			}
		}
	}
	r.mu.Unlock()
	for i := range per {
		per[i].T = time.Unix((cur-int64(29-i))*60, 0).UTC()
	}
	v.PerMinute = per
	v.VisitorsNow, v.Visitors30m = len(vis5), len(vis30)
	v.TopPages, v.TopSources, v.TopCountries = topN(pages, 10), topN(refs, 10), topN(countries, 10)
	return v
}

// RTCount is one realtime breakdown row.
type RTCount struct {
	Value     string `json:"value"`
	Pageviews int64  `json:"pageviews"`
}

func topN(m map[string]int64, n int) []RTCount {
	out := make([]RTCount, 0, len(m))
	for k, v := range m {
		out = append(out, RTCount{Value: k, Pageviews: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pageviews != out[j].Pageviews {
			return out[i].Pageviews > out[j].Pageviews
		}
		return strings.Compare(out[i].Value, out[j].Value) < 0
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}
