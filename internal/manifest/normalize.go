package manifest

import (
	"slices"
	"strings"
	"unicode"
)

// Defaults applied by Normalize.
const (
	DefaultAppPath   = "."
	DefaultFramework = FrameworkBun
	DefaultRole      = RoleWeb
	DefaultInstances = 1
	// DefaultMemoryMB is an app's per-copy memory cap when it sets none: 0,
	// no per-copy cap (its copies share the project's memory).
	DefaultMemoryMB    = 0
	DefaultHealthcheck = "/"
	DefaultGitBranch   = "main"
	DefaultValkeyMemMB = 64
	// DefaultBucket is the private bucket every project has.
	DefaultBucket = "files"

	DefaultAnalyticsRetentionDays = 365
	DefaultCronPathPrefix         = "/cron/"

	DefaultQueuePathPrefix = "/queues/"
	DefaultRatePeriodSecs  = 60
	DefaultMaxAttempts     = 10
	DefaultLeaseSeconds    = 60
)

// DefaultAuthMethods is the Auth.Methods default.
var DefaultAuthMethods = []string{AuthEmail, AuthMagicLink}

// Normalize fills in defaults and canonicalizes values in place, returning m
// for chaining. It is idempotent. It does not validate: call Validate after.
//
//   - version 1; app path ".", framework "bun", role "web", instances 1,
//     memoryMB unset (no per-copy cap)
//   - an empty resources object is dropped (automatic)
//   - web apps that set no routes get [<project>] for the main app and
//     [<project>-<app>] for the others (see MainApp); workers get none
//   - app git: branch "main", previews "off", path without slashes at the ends
//   - builder "auto" is stored as absent; builder "static" becomes framework
//     "static"; dockerfile "Dockerfile" is stored as absent; output and
//     watch patterns are trimmed (watch keeps its order, without repeats)
//   - web, non-static apps get healthcheck "/"
//   - every project has Database, KV, Files, Email and Analytics: services
//     postgres, valkey, storage (with the private bucket "files"), email
//     and analytics are added when the config leaves them out, so removing
//     one from the config changes nothing (AlwaysOn)
//   - valkey maxMemoryMB 64
//   - postgres extensions are sorted and de-duplicated
//   - auth methods default to ["email", "magic-link"], sorted and de-duplicated
//     (auth organizations default to true when decoded from JSON)
//   - analytics retentionDays 365; attribution campaigns and signups true, firstVisitCookie off
//   - email from is left empty: the box resolves "<project>@<box domain>"
//   - cron path "/cron/<name>"
//   - queue path "/queues/<name>", ratePeriodSeconds 60 when rateLimit is
//     set, maxAttempts 10, leaseSeconds 60
//   - topic subscribers are sorted and de-duplicated
//   - route hostnames are lowercased and path prefixes lose trailing slashes
func Normalize(m *Manifest) *Manifest {
	normalize(m, nil)
	return m
}

// NormalizeOnBox is Normalize for a project the box may already run: onBox
// holds each app's routes on the box now, and an app that sets no routes
// keeps the address a default already gave it there (see MainApp). It
// returns the apps that keep their app name as their address, from before
// addresses were named after the project.
func NormalizeOnBox(m *Manifest, onBox map[string][]string) []string {
	return normalize(m, onBox)
}

func normalize(m *Manifest, onBox map[string][]string) []string {
	if m.Version == 0 {
		m.Version = Version
	}
	m.Title = CleanTitle(m.Title)
	for name, app := range m.Apps {
		if app.Path == "" {
			app.Path = DefaultAppPath
		}
		switch app.Builder {
		case BuilderAuto:
			app.Builder = "" // the default, stored as absent
		case BuilderStatic:
			// An alias for framework "static"; another framework is a conflict Validate reports.
			if app.Framework == "" || app.Framework == FrameworkStatic {
				app.Framework, app.Builder = FrameworkStatic, ""
			}
		}
		if app.Framework == "" {
			app.Framework = DefaultFramework
		}
		app.Dockerfile = strings.TrimPrefix(strings.TrimSpace(app.Dockerfile), "./")
		if app.Dockerfile == DefaultDockerfile {
			app.Dockerfile = "" // the default, stored as absent
		}
		app.Output = strings.Trim(strings.TrimPrefix(strings.TrimSpace(app.Output), "./"), "/")
		if len(app.Watch) > 0 {
			var watch []string
			for _, w := range app.Watch {
				w = strings.TrimSpace(w)
				if w != "" && !slices.Contains(watch, w) {
					watch = append(watch, w)
				}
			}
			app.Watch = watch
		} else {
			app.Watch = nil
		}
		if app.Role == "" {
			app.Role = DefaultRole
		}
		if app.Instances == 0 {
			app.Instances = DefaultInstances
		}
		if app.Role == RoleWeb {
			if app.Framework != FrameworkStatic && app.Healthcheck == "" {
				app.Healthcheck = DefaultHealthcheck
			}
		}
		if len(app.Routes) > 0 {
			routes := make([]string, len(app.Routes))
			for i, r := range app.Routes {
				routes[i] = normalizeRoute(r)
			}
			app.Routes = routes
		} else {
			app.Routes = nil
		}
		if len(app.Disk) > 0 {
			disk := make(Disk, len(app.Disk))
			for i, d := range app.Disk {
				disk[i] = DiskFolder{Path: d.Path, Size: canonicalSize(d.Size)}
			}
			app.Disk = disk
		}
		if g := app.Git; g != nil {
			gc := *g
			if gc.Branch == "" {
				gc.Branch = DefaultGitBranch
			}
			if gc.Previews == "" {
				gc.Previews = PreviewsOff
			}
			gc.Path = strings.Trim(gc.Path, "/")
			if gc.Path == "." {
				gc.Path = ""
			}
			app.Git = &gc
		}
		m.Apps[name] = app
	}
	older := defaultRoutes(m, onBox)
	if r := m.Resources; r != nil && *r == (Resources{}) {
		m.Resources = nil
	}
	alwaysOn(&m.Services)
	if v := m.Services.Valkey; v != nil && v.MaxMemoryMB == 0 {
		v.MaxMemoryMB = DefaultValkeyMemMB
	}
	if pg := m.Services.Postgres; pg != nil {
		exts := slices.Clone(pg.Extensions)
		slices.Sort(exts)
		exts = slices.Compact(exts)
		if len(exts) == 0 {
			exts = nil
		}
		pg.Extensions = exts
		if pg.Previews == PreviewDBBranch {
			pg.Previews = "" // the default, stored as absent
		}
	}
	if a := m.Services.Auth; a != nil {
		methods := slices.Clone(a.Methods)
		slices.Sort(methods)
		methods = slices.Compact(methods)
		if len(methods) == 0 {
			methods = slices.Clone(DefaultAuthMethods)
		}
		a.Methods = methods
	}
	if p := m.Services.Payments; p != nil {
		normalizePayments(p)
	}
	if r := m.Services.Mailroom; r != nil {
		normalizeMailroom(r)
	}
	if a := m.Services.Analytics; a != nil {
		if a.RetentionDays == 0 {
			a.RetentionDays = DefaultAnalyticsRetentionDays
		}
		slices.Sort(a.ExcludedEvents)
		if f := a.Funnel; f != nil {
			// Trim spaces but leave controls such as newlines for validation.
			f.Name = strings.TrimFunc(f.Name, func(r rune) bool { return unicode.Is(unicode.Zs, r) })
			// Order and repeats both matter in a funnel.
			for i, step := range f.Steps {
				f.Steps[i] = strings.TrimSpace(step)
			}
		}
		if at := a.Attribution; at != nil {
			yes := true
			if at.Campaigns == nil {
				at.Campaigns = &yes
			}
			if at.Signups == nil {
				at.Signups = &yes
			}
			if at.FirstVisitCookie == "" {
				at.FirstVisitCookie = FirstVisitOff
			}
		}
	}
	for name, c := range m.Crons {
		if c.Path == "" && c.URL == "" {
			c.Path = DefaultCronPathPrefix + name
		}
		m.Crons[name] = c
	}
	for name, q := range m.Queues {
		if q.Path == "" && q.URL == "" {
			q.Path = DefaultQueuePathPrefix + name
		}
		if q.RateLimit > 0 && q.RatePeriodSeconds == 0 {
			q.RatePeriodSeconds = DefaultRatePeriodSecs
		}
		if q.MaxAttempts == 0 {
			q.MaxAttempts = DefaultMaxAttempts
		}
		if q.LeaseSeconds == 0 {
			q.LeaseSeconds = DefaultLeaseSeconds
		}
		m.Queues[name] = q
	}
	for name, h := range m.Hooks {
		if h.Path != "" && h.App == "" {
			h.App = defaultHookApp(m.Apps)
		}
		if h.Verify == VerifyHMAC && h.Encoding == "" {
			h.Encoding = "hex"
		}
		prods := slices.Clone(h.Products)
		slices.Sort(prods)
		if prods = slices.Compact(prods); len(prods) == 0 {
			prods = nil
		}
		h.Products = prods
		m.Hooks[name] = h
	}
	for name, t := range m.Topics {
		subs := slices.Clone(t.Subscribers)
		slices.Sort(subs)
		subs = slices.Compact(subs)
		if len(subs) == 0 {
			subs = nil
		}
		t.Subscribers = subs
		m.Topics[name] = t
	}
	if len(m.Domains) > 0 {
		ds := make(map[string]Domain, len(m.Domains))
		for name, d := range m.Domains {
			ds[strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")] = d
		}
		m.Domains = ds
	} else {
		m.Domains = nil
	}
	return older
}

// AlwaysOn are the services every project has, whatever its config says:
// Database (postgres), KV (valkey), Files (storage, with the bucket
// DefaultBucket), Email and Analytics. An empty one costs next to nothing
// (a database and role in the shared cluster, an ACL user, a gateway
// account, an SMTP password, an analytics key) and runs no process of its
// own. Their data is emptied with "Delete all data", never by leaving them
// out of the config. Auth stays optional: it serves /api/auth on every app
// host, which would take that path from apps with their own sign-in.
var AlwaysOn = []string{"postgres", "valkey", "storage", "email", "analytics"}

func alwaysOn(s *Services) {
	if s.Postgres == nil {
		s.Postgres = &Postgres{}
	}
	if s.Valkey == nil {
		s.Valkey = &Valkey{}
	}
	if s.Storage == nil {
		s.Storage = &Storage{}
	}
	if _, ok := s.Storage.Buckets[DefaultBucket]; !ok {
		if s.Storage.Buckets == nil {
			s.Storage.Buckets = map[string]Bucket{}
		}
		s.Storage.Buckets[DefaultBucket] = Bucket{}
	}
	if s.Email == nil {
		s.Email = &Email{}
	}
	if s.Analytics == nil {
		s.Analytics = &Analytics{}
	}
}

// normalizeRoute lowercases the host part and strips trailing slashes from
// the path prefix: "Example.com/API/" -> "example.com/API".
func normalizeRoute(r string) string {
	host, path, hasPath := strings.Cut(r, "/")
	host = strings.ToLower(host)
	if !hasPath {
		return host
	}
	path = strings.TrimRight(path, "/")
	if path == "" {
		return host
	}
	return host + "/" + path
}

// defaultHookApp is the app a hook delivers to when it names none: the only
// app, else the one named "web" ("" when neither: validation says so).
func defaultHookApp(apps map[string]App) string {
	if len(apps) == 1 {
		for name := range apps {
			return name
		}
	}
	if _, ok := apps["web"]; ok {
		return "web"
	}
	return ""
}
