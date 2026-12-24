// Package analytics is the Tiffin analytics module: first-party,
// cookieless web analytics for every app on the box.
//
// Pageviews come from the edge's access log, so they need no JavaScript and
// cannot be blocked. The ~1.6 KB tracker (t.<domain>/script.js) adds
// single-page navigations, custom events, outbound clicks and downloads;
// server code adds events with @shiptiffin/sdk/analytics track(). Visitors are a
// daily-salted hash of project, IP and user agent: no cookies, no storage,
// and raw IPs and user agents are never stored.
//
// Storage today: one SQLite file (/var/lib/tiffin/analytics/analytics.db)
// with raw events and daily rollups, behind the Store interface; realtime
// is an in-memory minute ring rebuilt from the store on start.
package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/analytics/enrich"
	"github.com/shiptiffin/tiffin/internal/mod/auth"
	"github.com/shiptiffin/tiffin/internal/mod/backup"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/observe"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/mod/observe/logtail"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
)

func init() {
	m := &Module{}
	platform.Register(m)
	backup.Include("analytics", dataDir)
	auth.AnalyticsSink = m.authSink
	hooks.Subscribe("analytics", m.hookEvent) // Stripe events, for revenue
}

// Module implements the analytics module.
type Module struct {
	p        *platform.Platform
	store    Store
	pipe     *Pipeline
	rt       *Realtime
	sites    *edgelog.Sites
	geo      *enrich.Geo
	vit      *Vitals
	attr     records
	settings settingsCache
	recent   *recent // who requested what lately, for the edge's bot check
	started  atomic.Bool
	opened   chan struct{} // closed when started
	failed   atomic.Value  // why it did not start
	pending  pending
	listErr  atomic.Value
}

func (*Module) Name() string { return "analytics" }
func (*Module) Order() int   { return 35 }

// DB-IP Lite country database (CC-BY-4.0, "IP Geolocation by DB-IP",
// https://db-ip.com), pinned through the immutable npm package that
// republishes it monthly. Bump version and checksum together.
const (
	geoVersion = "2.3.2026060120"
	geoURL     = "https://registry.npmjs.org/@ip-location-db/dbip-country-mmdb/-/dbip-country-mmdb-" + geoVersion + ".tgz"
	geoSHA     = "5340f28d08f4e666473e0c5dc1c40d9db457ad00603d1f725fb4d8621c624239"
	dataDir    = "/var/lib/tiffin/analytics"
)

func geoPath(root string) string {
	return filepath.Join(root, "analytics", "dbip-country-"+geoVersion+".mmdb")
}

// Provision downloads the pinned country database. Analytics works without
// it (countries show as unknown), so a failed download is reported, not fatal.
func (m *Module) Provision(ctx context.Context, s *platform.System) error {
	dest := geoPath("/var/lib/tiffin")
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return err
	}
	archive, err := s.Fetch(ctx, geoURL, geoSHA)
	if err != nil {
		s.Log("analytics: country database not downloaded (countries will show as unknown): " + err.Error())
		return nil
	}
	tmp, err := os.MkdirTemp(s.CacheDir, "dbip-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := s.Untar(ctx, archive, tmp, 1); err != nil {
		return err
	}
	return os.Rename(filepath.Join(tmp, "dbip-country.mmdb"), dest)
}

// Start listens for clicks and opens the rest in the background (begin):
// Postgres may be down, or the data still has to move to it, and the box must
// start all the same.
func (m *Module) Start(ctx context.Context, p *platform.Platform) error {
	root := p.DataRoot
	if root == "" {
		root = "/var/lib/tiffin"
	}
	geo, _ := enrich.OpenGeo(geoPath(root))
	m.base(p, geo)
	if geo.Loaded() { // "New sign-in" emails name the country a sign-in came from
		api.SetLocator(func(ip string) string { return enrich.CountryName(geo.Country(ip)) })
	}
	m.listErr.Store("")
	h := m.hold(m.collectorHandler())
	for _, addr := range observe.ListenAddrs(ctx, p, CollectorPort) {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			m.listErr.Store(err.Error())
			p.Log.Error("analytics collector listen", "addr", addr, "err", err)
			continue
		}
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
		go func() { _ = srv.Serve(ln) }()
		go func() { <-ctx.Done(); _ = srv.Close() }()
	}
	edge.SetFirstVisitSource(m.firstVisitHosts)
	edge.SetPageScriptsSource("analytics", m.pageScriptHosts)
	go m.begin(ctx, root)
	return nil
}

// begin opens the stores and starts what writes to them.
func (m *Module) begin(ctx context.Context, root string) {
	st, attr, moved, err := m.open(ctx, root, platdb.Of())
	if err != nil {
		if ctx.Err() == nil {
			m.failed.Store(err.Error())
			m.p.Log.Error("analytics: did not start", "err", err)
			close(m.opened) // who waits learns why
		}
		return
	}
	m.use(st, attr)
	opened := time.Now()
	err = m.pipe.Restore(ctx, opened)
	if err != nil && !errors.Is(err, platform.ErrDatabaseStarting) { // then: once it answers, below
		m.p.Log.Error("analytics restore", "err", err)
	}
	if err != nil {
		go m.restoreLater(ctx, opened)
	}
	m.started.Store(true)
	close(m.opened)
	go m.pipe.Run(ctx)
	go m.vit.Run(ctx)
	go m.laterLoop(ctx)
	go m.follow(ctx, root)
	go m.retentionLoop(ctx)
	m.importAgain(ctx, moved)
}

// restoreLater picks up the visits going on once the database answers. One
// that went on meanwhile counts as two.
func (m *Module) restoreLater(ctx context.Context, opened time.Time) {
	for ctx.Err() == nil {
		if err := m.pipe.Restore(ctx, opened); !errors.Is(err, platform.ErrDatabaseStarting) {
			if err != nil && ctx.Err() == nil {
				m.p.Log.Error("analytics restore", "err", err)
			}
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// follow reads page views from the edge's access log. While they can't be
// stored it stops reading: the log keeps them, and the place in it is saved.
func (m *Module) follow(ctx context.Context, root string) {
	p := m.p
	skipped := false // stopping in an outage: the lines left are for the next start
	tl := &logtail.Tailer{Path: filepath.Join(root, "logs", "access.log"), FromStart: true,
		Load: func() (logtail.Position, bool) {
			b, ok, err := p.DB.KVGet(ctx, "analytics", "access-log")
			var pos logtail.Position
			if err != nil || !ok || json.Unmarshal(b, &pos) != nil {
				return pos, false
			}
			return pos, true
		},
		Save: func(pos logtail.Position) {
			// Only past what is stored: a restart reads the rest again.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if skipped || m.pipe.Flush(ctx) != nil {
				return
			}
			b, _ := json.Marshal(pos)
			_ = p.DB.KVPut(ctx, "analytics", "access-log", b)
		},
		Line: func(line []byte) {
			for m.pipe.Away() {
				select {
				case <-ctx.Done():
					skipped = true
					return
				case <-time.After(200 * time.Millisecond):
				}
			}
			if skipped {
				return
			}
			m.handleEdge(ctx, line)
		}}
	tl.Run(ctx)
}

// base sets what needs no store.
func (m *Module) base(p *platform.Platform, geo *enrich.Geo) {
	m.p, m.geo = p, geo
	m.rt = &Realtime{}
	m.recent = &recent{}
	m.sites = &edgelog.Sites{DB: p.DB, Domain: p.AppsDomain()}
	m.settings = settingsCache{load: m.loadSettings}
	m.opened = make(chan struct{})
}

// use sets the stores and what writes to them.
func (m *Module) use(st Store, attr records) {
	m.store, m.attr = st, attr
	m.pipe = &Pipeline{Store: st, Bots: enrich.NewBots(), Agents: enrich.NewAgents(), Geo: m.geo, RT: m.rt, Own: m.ownPage,
		Settings: m.Settings, Checkout: m.noteCheckout, FirstVisit: m.noteFirstVisit}
	m.vit = &Vitals{Store: st}
}

// setup is all of it at once: for a shadow, and tests.
func (m *Module) setup(p *platform.Platform, st Store, geo *enrich.Geo) {
	attr := m.attr
	if pg, ok := st.(*pgStore); ok {
		attr = newPGRecords(pg.db, m.stripeLive)
	} else if attr == nil {
		attr, _ = openAttrStore(":memory:")
	}
	m.base(p, geo)
	m.use(st, attr)
	m.started.Store(true)
	close(m.opened)
}

// running is nil once the stores are open.
func (m *Module) running() error {
	switch {
	case m.started.Load():
		return nil
	case m.p == nil:
		p := api.NewProblem(409, "precondition", "analytics runs on a Tiffin box; this server was started without --box")
		p.Hint = "use a box: tiffin up"
		return p
	}
	if e, _ := m.failed.Load().(string); e != "" {
		return errors.New("analytics did not start: " + e)
	}
	return platform.ErrDatabaseStarting
}

// wait waits for the stores to open: a moment, but for the start in which the
// data moves, or in which Postgres is down.
func (m *Module) wait(ctx context.Context) error {
	if m.started.Load() || m.p == nil {
		return m.running()
	}
	select {
	case <-m.opened:
	case <-ctx.Done():
	}
	return m.running()
}

// hold keeps what is sent to the collector waiting until it can be stored.
func (m *Module) hold(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if err := m.wait(r.Context()); err != nil {
				reply(w, http.StatusServiceUnavailable, map[string]string{"error": "analytics is starting"})
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

// retentionLoop deletes raw events past each project's retention daily.
func (m *Module) retentionLoop(ctx context.Context) {
	for {
		m.applyRetention(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
	}
}

func (m *Module) applyRetention(ctx context.Context) {
	note := func(project, what string, err error) {
		if err != nil && ctx.Err() == nil && !errors.Is(err, platform.ErrDatabaseStarting) { // then: the next round
			m.p.Log.Error("analytics: deleting what is past its time", "project", project, "what", what, "err", err)
		}
	}
	note("", "visitor salts", m.store.ForgetSalts(ctx, time.Now().Add(-48*time.Hour)))
	note("", "checkout returns and first visits", m.attr.purge(ctx, time.Now()))
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		note("", "projects", err)
		return
	}
	for _, pr := range projects {
		days := 365 // analytics is off: what it collected still ages out
		if spec, ok := m.spec(ctx, pr); ok {
			days = spec.RetentionDays
		}
		_, err := m.store.Purge(ctx, pr, time.Now().AddDate(0, 0, -days))
		note(pr, "events", err)
		note(pr, "links between visits", m.store.ForgetPeople(ctx, pr, "", time.Now().Add(-firstVisitKeep)))
		note(pr, "people, attribution being off", m.forgetWhenOff(ctx, pr, time.Now()))
	}
}

// peopleKeep is how long what links visits, sign-ups and payments to people
// stays once attribution is off, in case that was a mistake. After it they go:
// the privacy text says they are deleted when we stop collecting them. The
// payments themselves stay.
const peopleKeep = 30 * 24 * time.Hour

// offNS is the KV namespace of when each project's attribution went off.
const offNS = "analytics-off"

func (m *Module) forgetWhenOff(ctx context.Context, project string, now time.Time) error {
	if m.Settings(ctx, project).Attribution {
		return m.p.DB.KVDelete(ctx, offNS, project)
	}
	b, ok, err := m.p.DB.KVGet(ctx, offNS, project)
	if err != nil {
		return err
	}
	since, err := time.Parse(time.RFC3339, string(b))
	if !ok || err != nil {
		return m.p.DB.KVPut(ctx, offNS, project, []byte(now.UTC().Format(time.RFC3339)))
	}
	if now.Sub(since) < peopleKeep {
		return nil
	}
	if err := m.attr.deletePeople(ctx, project); err != nil {
		return err
	}
	if err := m.attr.forgetUser(ctx, project, ""); err != nil {
		return err
	}
	return m.store.ForgetPeople(ctx, project, "", time.Time{})
}

type serviceSpec struct {
	ExcludedEvents []string                  `json:"excludedEvents,omitempty"`
	RetentionDays  int                       `json:"retentionDays"`
	Funnel         *manifest.AnalyticsFunnel `json:"funnel,omitempty"`
}

func (m *Module) spec(ctx context.Context, project string) (serviceSpec, bool) {
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return serviceSpec{}, false
	}
	r, ok := res[change.KindService+"/analytics"]
	if !ok {
		return serviceSpec{}, false
	}
	var s serviceSpec
	_ = json.Unmarshal(r.Spec, &s)
	if s.RetentionDays <= 0 {
		s.RetentionDays = 365
	}
	return s, true
}

// Kinds: analytics is enabled per project with services.analytics.
func (*Module) Kinds() []string { return []string{"service/analytics"} }

// Reconcile enables analytics (and applies retention) or, when the service
// is removed, stops collecting.
func (m *Module) Reconcile(ctx context.Context, p *platform.Platform, project, address string, spec json.RawMessage) error {
	if err := m.wait(ctx); err != nil {
		return err
	}
	m.sites.Invalidate()
	if spec == nil {
		// Off: nothing more is collected. What was stays for its retention;
		// deleting it is an action of its own (deleteData).
		m.settings.forget(project)
		m.pipe.Forget(project)
		m.vit.Forget(project)
		m.sweepSoon()
		return m.forgetWhenOff(ctx, project, time.Now())
	}
	set := parseSettings(spec)
	m.settings.set(project, set)
	if !set.Attribution {
		m.sweepSoon() // off, or turned off: Stripe is disconnected
	}
	if err := m.forgetWhenOff(ctx, project, time.Now()); err != nil {
		return err
	}
	m.pipe.Revive(project)
	m.vit.Revive(project)
	var s serviceSpec
	if err := json.Unmarshal(spec, &s); err != nil {
		return fmt.Errorf("analytics spec: %w", err)
	}
	if s.RetentionDays <= 0 {
		s.RetentionDays = 365
	}
	_, err := m.store.Purge(ctx, project, time.Now().AddDate(0, 0, -s.RetentionDays))
	return err
}

// The parts of a project's data deleteData deletes.
const (
	deleteAll    = "all"
	deletePeople = "people" // sign-up sources, checkout returns, who is behind a visit
	deleteSales  = "sales"  // payments, refunds and subscriptions
)

// deleteData deletes what analytics collected about a project, whether it
// is on or off. A project with analytics on starts again from nothing.
func (m *Module) deleteData(ctx context.Context, project, what string) error {
	if what == deleteAll {
		if err := m.deleteProject(ctx, project); err != nil {
			return err
		}
		if _, ok := m.spec(ctx, project); ok {
			m.pipe.Revive(project)
			m.vit.Revive(project)
		}
		return nil
	}
	if what == deleteSales {
		return m.attr.deleteSales(ctx, project)
	}
	if err := m.attr.deletePeople(ctx, project); err != nil {
		return err
	}
	return m.store.ForgetPeople(ctx, project, "", time.Time{})
}

// deleteProject deletes a project's analytics data, after dropping what
// is pending for it: a buffered event or a flush in flight must not write
// it back.
func (m *Module) deleteProject(ctx context.Context, project string) error {
	if m.pipe != nil {
		m.pipe.Forget(project)
	}
	if m.vit != nil {
		m.vit.Forget(project)
	}
	if m.attr != nil {
		if err := m.attr.deleteProject(ctx, project); err != nil {
			return err
		}
		m.sweepSoon()
	}
	if m.p != nil {
		if err := m.p.DB.KVDelete(ctx, offNS, project); err != nil {
			return err
		}
	}
	return m.store.DeleteProject(ctx, project)
}

// noteCheckout keeps a buyer's visit coming back from Stripe Checkout, for
// the payment to join (attribution only; the pipeline checks).
func (m *Module) noteCheckout(project, id string, t Touch, at time.Time) {
	if err := m.later(context.Background(), "a checkout return", project, func(ctx context.Context) error { return m.attr.putCheckout(ctx, project, id, t, at) }); err != nil && m.p != nil {
		m.p.Log.Error("analytics checkout return", "project", project, "err", err)
	}
}

// Routes publishes the collector (script, beacons) at t.<domain>, and
// VitalsPath on every app host.
func (m *Module) Routes(ctx context.Context, p *platform.Platform) ([]edge.Route, error) {
	routes := []edge.Route{{Host: p.Host("t"), Upstream: CollectorAddr}, {PathPrefix: VitalsPath, Upstream: CollectorAddr}}
	for _, pre := range appPaths {
		routes = append(routes, edge.Route{PathPrefix: pre, Upstream: CollectorAddr})
	}
	return routes, nil
}

// ScriptURL is the public URL of the tracker.
func ScriptURL(p *platform.Platform) string { return p.URL(p.Host("t")) + "/script.js" }

// Env gives apps of projects with analytics the track() endpoint and key.
func (m *Module) Env(ctx context.Context, p *platform.Platform, project, app string) (map[string]string, error) {
	if m.p == nil {
		return nil, nil
	}
	if err := m.wait(ctx); err != nil {
		return nil, err
	}
	if _, ok := m.spec(ctx, project); !ok {
		return nil, nil
	}
	key, err := m.store.Key(ctx, project, app)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"TIFFIN_ANALYTICS_URL":    "http://" + net.JoinHostPort(observe.AppHost(ctx, p), CollectorPort),
		"TIFFIN_ANALYTICS_KEY":    key,
		"TIFFIN_ANALYTICS_SCRIPT": ScriptURL(p),
	}, nil
}

// Checks reports the collector and the country database.
func (m *Module) Checks(ctx context.Context, p *platform.Platform) []platform.Check {
	if err := m.running(); err != nil {
		if m.p == nil {
			return nil
		}
		e, _ := m.failed.Load().(string)
		return []platform.Check{{Name: "analytics.collector", OK: e == "", Detail: err.Error()}}
	}
	out := []platform.Check{}
	if e, _ := m.listErr.Load().(string); e != "" {
		out = append(out, platform.Check{Name: "analytics.collector", OK: false, Detail: e})
	} else {
		st := m.pipe.Stats()
		out = append(out, platform.Check{Name: "analytics.collector", OK: st.Failed == 0,
			Detail: fmt.Sprintf("%d events accepted, %d bots dropped, %d not counted for Global Privacy Control, %d lost since start", st.Accepted, st.Bots, st.OptedOut, st.Failed)})
	}
	if m.geo.Loaded() {
		out = append(out, platform.Check{Name: "analytics.geoip", OK: true, Detail: "DB-IP Lite " + geoVersion})
	} else {
		out = append(out, platform.Check{Name: "analytics.geoip", OK: true, Detail: "no country database: countries show as unknown (re-run tiffin up to download it)"})
	}
	if b, ok, err := m.p.DB.KVGet(ctx, switchNS, "last"); err == nil && ok {
		var r Switch
		if json.Unmarshal(b, &r) == nil {
			out = append(out, platform.Check{Name: "analytics.postgres", OK: true, Detail: r.detail()})
		}
	}
	return out
}
