// Package hooks is the box's inbound webhook inbox. Senders (GitHub,
// Resend and Clerk through Standard Webhooks, Stripe, anything that signs
// with an HMAC) POST to /_tiffin/hooks/<source>. The box checks the
// signature, stores the event once (deduped by the sender's event id) and
// answers 200 at once. It then routes the event to a project and delivers
// it to the app's path through the queue module: signed with the
// project's signing secret, retried with backoff, dead-lettered,
// replayable. The inbox (an SQLite file, 30 days) is the source of truth:
// unrouted events are kept and can be routed again after a config change.
//
// A project source is a hook with verify in a project's config
// (hooks: { github: { verify: "github", path: "/api/github/" } }); it is
// named <project>.<hook> and always goes to its project. A shared source
// belongs to the box (tiffin hooks sources create): one Stripe endpoint for
// many apps, say. Projects take their share with a hook naming it as
// source, by routing key (Stripe: metadata.app, found by following the
// event's objects; others: a JSON path) or a Stripe products list.
package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/backup"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// ListenAddr is the ingress's own listener, which the edge sends app
// hosts' /_tiffin/hooks/ to.
const ListenAddr = "127.0.0.1:7092"

const dataDir = "/var/lib/tiffin/hooks"

var mod = &Module{}

func init() {
	platform.Register(mod)
	backup.Include("hooks", dataDir)
}

// Module implements the hooks module.
type Module struct {
	p       *platform.Platform
	st      *store
	now     func() time.Time
	wake    chan struct{}
	taking  chan struct{} // wakes the consumers' worker
	inline  bool          // tests: route and deliver in the request
	deliver hookDeliverer // tests: a fake queue

	stMu sync.Mutex // source state read-modify-writes

	clMu     sync.Mutex
	claimsBy map[string][]claim
	claimsAt time.Time

	listenErr atomic.Value
}

func (*Module) Name() string { return "hooks" }

// Order starts it after the queue (30), which delivers its events.
func (*Module) Order() int { return 32 }

// Start opens the inbox, listens for the edge and starts the worker.
func (m *Module) Start(ctx context.Context, p *platform.Platform) error {
	root := p.DataRoot
	if root == "" {
		root = "/var/lib/tiffin"
	}
	st, err := openStore(filepath.Join(root, "hooks", "hooks.db"))
	if err != nil {
		return err
	}
	m.setup(p, st)
	m.listenErr.Store("")
	ln, err := net.Listen("tcp", ListenAddr)
	if err != nil {
		m.listenErr.Store(err.Error())
		p.Log.Error("hooks listen", "addr", ListenAddr, "err", err)
	} else {
		srv := &http.Server{Handler: m, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
		go func() { _ = srv.Serve(ln) }()
		go func() { <-ctx.Done(); _ = srv.Close() }()
	}
	go m.loop(ctx)
	go m.takeLoop(ctx)
	return nil
}

func (m *Module) setup(p *platform.Platform, st *store) {
	m.p, m.st = p, st
	if m.now == nil {
		m.now = time.Now
	}
	m.wake, m.taking = make(chan struct{}, 1), make(chan struct{}, 1)
	m.forgetClaims()
}

func (m *Module) kick() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// loop routes pending events, follows deliveries, reconciles Stripe
// sources and purges old events.
func (m *Module) loop(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	var synced, reconciled, purged time.Time
	for {
		m.drain(ctx)
		now := m.now()
		if now.Sub(synced) >= 30*time.Second {
			synced = now
			if recs, err := m.st.inFlight(ctx, now, 500); err == nil {
				m.sync(ctx, recs)
			}
		}
		if now.Sub(reconciled) >= time.Minute {
			reconciled = now
			m.reconcileAll(ctx)
		}
		if now.Sub(purged) >= time.Hour {
			purged = now
			_ = m.st.purge(ctx, now)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-tick.C:
		}
	}
}

// drain processes the pending events whose turn has come.
func (m *Module) drain(ctx context.Context) {
	for range 20 {
		recs, err := m.st.due(ctx, m.now(), 50)
		if err != nil || len(recs) == 0 {
			return
		}
		for _, rec := range recs {
			pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			m.process(pctx, rec)
			cancel()
		}
	}
}

// Routes send /_tiffin/hooks/ on every app host to the ingress (the
// dashboard host has it from the box's own server).
func (m *Module) Routes(ctx context.Context, p *platform.Platform) ([]edge.Route, error) {
	return []edge.Route{{PathPrefix: strings.TrimSuffix(IngressPath, "/"), Upstream: ListenAddr}}, nil
}

// URL is where senders post a source's events.
func URL(p *platform.Platform, source string) string {
	return strings.TrimSuffix(p.PublicURL, "/") + IngressPath + source
}

// Kinds: hooks are read from the desired state when events arrive, so a
// change only clears what was read.
func (*Module) Kinds() []string { return []string{change.KindHook} }

func (m *Module) Reconcile(ctx context.Context, p *platform.Platform, project, address string, spec json.RawMessage) error {
	m.forgetClaims()
	return nil
}

// ProjectDeleted forgets the project's own sources: their secrets and events.
func (m *Module) ProjectDeleted(ctx context.Context, p *platform.Platform, project string) error {
	m.forgetClaims()
	all, err := p.DB.KVList(ctx, nsSources)
	if err != nil {
		return err
	}
	if err := p.DB.KVDelete(ctx, nsPayments, project); err != nil {
		return err
	}
	for name := range all {
		if strings.HasPrefix(name, project+".") {
			if err := p.DB.KVDelete(ctx, nsSources, name); err != nil {
				return err
			}
			if m.st != nil {
				if err := m.st.forget(ctx, name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// desiredHooks are the hooks in a desired state.
func desiredHooks(desired map[string]change.Resource) map[string]manifest.Hook {
	out := map[string]manifest.Hook{}
	for addr, r := range desired {
		if change.Kind(addr) != change.KindHook {
			continue
		}
		var h manifest.Hook
		if json.Unmarshal(r.Spec, &h) == nil {
			out[change.Name(addr)] = h
		}
	}
	return out
}

// CheckPlan refuses two projects claiming the same routing key (or the same
// Stripe product) on one shared source, and two hooks of one project
// claiming the same key: an event goes to one project.
func (m *Module) CheckPlan(ctx context.Context, p *platform.Platform, project string, desired map[string]change.Resource) error {
	hs := desiredHooks(desired)
	if len(hs) == 0 {
		return nil
	}
	if m.p == nil {
		m.p = p
	}
	others, err := m.loadClaims(ctx)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(hs))
	for n := range hs {
		names = append(names, n)
	}
	sort.Strings(names)
	type taken struct{ source, key string }
	mine := map[taken]string{}
	for _, name := range names {
		h := hs[name]
		if h.Source == "" {
			continue
		}
		keys := []string{matchOf(project, h)}
		keys = append(keys, h.Products...)
		for i, key := range keys {
			what := fmt.Sprintf("match %q", key)
			if i > 0 {
				what = fmt.Sprintf("product %q", key)
			}
			if other, ok := mine[taken{h.Source, key}]; ok {
				return problem(fmt.Sprintf("hooks %q and %q both take %s on source %q: an event goes to one hook", other, name, what, h.Source))
			}
			mine[taken{h.Source, key}] = name
			for _, cl := range others[h.Source] {
				if cl.Project == project {
					continue
				}
				if cl.Match == key || (i > 0 && slices.Contains(cl.Products, key)) {
					return problem(fmt.Sprintf("hook %q takes %s on source %q, which project %q already takes (its hook %q): set a different match on one of them",
						name, what, h.Source, cl.Project, cl.Hook))
				}
			}
		}
	}
	return nil
}

func problem(detail string) error {
	pr := api.NewProblem(http.StatusUnprocessableEntity, "hook_taken", detail)
	pr.Hint = "tiffin hooks sources list shows each source and the projects taking its events"
	return pr
}

// PlanWarnings say what a hook still needs: a shared source that does not
// exist yet, a signing secret for a source of the project's own.
func (m *Module) PlanWarnings(ctx context.Context, p *platform.Platform, project string, plan *change.Plan, desired map[string]change.Resource) []string {
	if p.DB == nil {
		return nil
	}
	hs := desiredHooks(desired)
	names := make([]string, 0, len(hs))
	for n := range hs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, name := range names {
		h := hs[name]
		if h.Source != "" {
			b, ok, err := p.DB.KVGet(ctx, nsSources, h.Source)
			var st sourceState
			if err == nil && (!ok || json.Unmarshal(b, &st) != nil || !st.Shared) {
				out = append(out, fmt.Sprintf("hook %q takes events from source %q, which does not exist yet: tiffin hooks sources create %s", name, h.Source, h.Source))
			}
			continue
		}
		full := project + "." + name
		b, ok, err := p.DB.KVGet(ctx, nsSources, full)
		var st sourceState
		if err == nil && (!ok || json.Unmarshal(b, &st) != nil || len(st.Secret) == 0) {
			out = append(out, fmt.Sprintf("hook %q has no signing secret yet: until tiffin hooks sources set-secret %s, events sent to %s are refused (senders retry)",
				name, full, URL(p, full)))
		}
	}
	return out
}

// Checks report the ingress listener.
func (m *Module) Checks(ctx context.Context, p *platform.Platform) []platform.Check {
	if m.st == nil {
		return nil
	}
	if e, _ := m.listenErr.Load().(string); e != "" {
		return []platform.Check{{Name: "hooks.ingress", OK: false, Detail: e}}
	}
	return []platform.Check{{Name: "hooks.ingress", OK: true}}
}

// StripeKey is the Stripe API key a project's Stripe events come with: its
// own Stripe source's, else that of a shared Stripe source it takes events
// from. Analytics reads revenue with it.
func StripeKey(ctx context.Context, project string) (key, source string, ok bool) {
	m := mod
	if m.p == nil {
		return "", "", false
	}
	hs, err := m.projectHooks(ctx, project)
	if err != nil {
		return "", "", false
	}
	names := make([]string, 0, len(hs))
	for n := range hs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, pass := range []bool{false, true} {
		for _, name := range names {
			h := hs[name]
			var src string
			switch {
			case !pass && h.Verify == manifest.VerifyStripe:
				src = project + "." + name
			case pass && h.Source != "":
				src = h.Source
			default:
				continue
			}
			s, err := m.lookup(ctx, src)
			if err != nil || s.Verify != manifest.VerifyStripe {
				continue
			}
			if k, ok := m.apiKey(s.st); ok {
				return k, src, true
			}
		}
	}
	return "", "", false
}

// HasStripe reports whether a project takes Stripe events at all (from a
// source of its own or a shared one), with or without an API key.
func HasStripe(ctx context.Context, project string) (source string, ok bool) {
	m := mod
	if m.p == nil {
		return "", false
	}
	hs, err := m.projectHooks(ctx, project)
	if err != nil {
		return "", false
	}
	names := make([]string, 0, len(hs))
	for n := range hs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		h := hs[name]
		src := h.Source
		if h.Verify != "" {
			src = project + "." + name
		}
		if s, err := m.lookup(ctx, src); err == nil && s.Verify == manifest.VerifyStripe {
			return src, true
		}
	}
	return "", false
}

// Owns reports whether a Stripe object belongs to project on source: on
// a shared source, whether an event of eventType about it would be routed
// to the project (with the same lookups). Analytics' import of past
// payments reads a whole account, which other apps may share.
func Owns(ctx context.Context, source, project, eventType string, object json.RawMessage) (bool, error) {
	m := mod
	if m.p == nil || m.st == nil {
		return false, errors.New("the webhook inbox is not running")
	}
	src, err := m.lookup(ctx, source)
	if err != nil {
		return false, err
	}
	if !src.Shared {
		return src.Project == project, nil
	}
	body, err := json.Marshal(map[string]any{"type": eventType, "data": map[string]json.RawMessage{"object": object}})
	if err != nil {
		return false, err
	}
	rec := &record{Source: source, Body: body}
	if _, err := m.route(ctx, rec); err != nil {
		return false, err
	}
	return rec.Project == project, nil
}
