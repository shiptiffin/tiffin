// Package payments sells things on a project's site. The project says what is
// for sale (services.payments.offers); the box makes the products and the
// checkout in Stripe, keeps the orders, emails buyers a way back in, and
// answers the one question the site has: has this person paid?
//
// An order is the whole record of a sale: what it opens, for whom, until
// when. Whatever happens at Stripe (an event, the buyer coming back, our own
// check) leads to settle, which reads Stripe afresh and writes the order as
// it now is, so events may come late, twice, out of order or not at all.
//
// Orders are in the platform database (sql/009_payments.sql), out of the
// app's reach: restoring the app's own data to yesterday undoes no sale.
// Stripe accounts are the hooks module's shared Stripe sources
// (hooks/payments.go).
package payments

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/auth"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/observe"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/platform"
)

const (
	port = "7094"
	addr = "127.0.0.1:" + port

	// basePath is the visitors' side, on every app host.
	basePath = "/_tiffin/pay"
	kvNS     = "payments"
)

var mod = &Module{}

func init() {
	platform.Register(mod)
	hooks.Subscribe("payments", mod.event)
	hooks.SoldTo = mod.soldTo
}

// Module implements payments.
type Module struct {
	p       *platform.Platform
	store   *store
	sites   *edgelog.Sites
	now     func() time.Time
	limit   sitepage.Limiter
	kick    chan struct{}
	listErr atomic.Value

	busy   locks
	catMu  sync.Mutex
	secret atomic.Value // []byte: what app keys are made with
	fullMu sync.Mutex
	full   map[string]time.Time // keys that may do everything, and when they were asked

	// Replaced in tests.
	who  func(ctx context.Context, project string, h http.Header, host string) (user, error)
	addr func(ctx context.Context, project, id string) (string, error) // an account's verified address
	mail func(ctx context.Context, project string, msg email.Message) error
	tell func(ctx context.Context, project, app, path string, body json.RawMessage) error
}

// user is who is signed in to a project's site.
type user struct {
	ID       string
	Email    string
	Verified bool
}

func (*Module) Name() string { return "payments" }
func (*Module) Order() int   { return 38 }

func (m *Module) setup(p *platform.Platform, st *store) {
	m.p, m.store, m.now = p, st, time.Now
	m.sites = &edgelog.Sites{DB: p.DB, Domain: p.AppsDomain()}
	m.kick = make(chan struct{}, 1)
	m.who, m.addr = m.signedIn, m.verifiedAddr
	m.mail = func(ctx context.Context, project string, msg email.Message) error {
		_, err := email.Send(ctx, p, project, msg)
		return err
	}
	m.tell = m.tellApp
	m.limit.Reset(m.now())
}

// Start serves buyers and apps, and keeps orders up to date.
func (m *Module) Start(ctx context.Context, p *platform.Platform) error {
	m.setup(p, &store{platdb.Of()})
	m.listErr.Store("")
	for _, a := range observe.ListenAddrs(ctx, p, port) {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			m.listErr.Store(err.Error())
			p.Log.Error("payments listen", "addr", a, "err", err)
			continue
		}
		srv := &http.Server{Handler: m.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
		go func() { _ = srv.Serve(ln) }()
		go func() { <-ctx.Done(); _ = srv.Close() }()
	}
	go m.upkeep(ctx)
	return nil
}

// Routes puts the buyers' side on every app host.
func (m *Module) Routes(context.Context, *platform.Platform) ([]edge.Route, error) {
	return []edge.Route{{PathPrefix: basePath, Upstream: addr}}, nil
}

// Checks reports whether buyers can reach the payment pages.
func (m *Module) Checks(context.Context, *platform.Platform) []platform.Check {
	if m.p == nil {
		return nil
	}
	e, _ := m.listErr.Load().(string)
	return []platform.Check{{Name: "payments", OK: e == "", Detail: e}}
}

// spec is a project's payments section (nil: it sells nothing).
func (m *Module) spec(ctx context.Context, project string) (*manifest.Payments, error) {
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return nil, err
	}
	r, ok := res[change.KindService+"/payments"]
	if !ok {
		return nil, nil
	}
	var s manifest.Payments
	if err := json.Unmarshal(r.Spec, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// Kinds: the payments section is a service.
func (*Module) Kinds() []string { return []string{change.KindService + "/payments"} }

// Reconcile settles which Stripe account the project sells through and makes
// its products there. A Stripe that can't be reached doesn't hold up the
// change: the first checkout makes what is missing.
func (m *Module) Reconcile(ctx context.Context, p *platform.Platform, project, address string, spec json.RawMessage) error {
	if address != change.KindService+"/payments" || m.p == nil {
		return nil
	}
	if spec == nil {
		all, err := p.DB.KVList(ctx, kvNS)
		for k := range all {
			if err == nil && strings.HasPrefix(k, catalogKey(project, "")) {
				err = p.DB.KVDelete(ctx, kvNS, k)
			}
		}
		return err
	}
	var s manifest.Payments
	if err := json.Unmarshal(spec, &s); err != nil {
		return err
	}
	a, err := hooks.SettleAccount(ctx, project, s.Account, s.Test)
	if err != nil {
		return noAccount(err, s.Account, s.Test)
	}
	if _, err := m.catalog(ctx, project, &s, a); err != nil {
		return fmt.Errorf("make the offers in Stripe: %w", err)
	}
	m.p.Solved(ctx, m.problem(project, "catalog", "", ""))
	return nil
}

func noAccount(err error, name string, test bool) error {
	if !errors.Is(err, hooks.ErrNoAccount) {
		return err
	}
	what, flag := "a Stripe account", ""
	if name != "" {
		what, flag = "Stripe account "+name, " --name "+name
	}
	if test {
		what += " in test mode (its key starts with rk_test_ or sk_test_)"
	}
	return fmt.Errorf("connect %s first: tiffin payments connect%s: %w", what, flag, err)
}

// PlanWarnings say whose money moves: whether real cards are charged, through
// which account, and what is not connected yet.
func (m *Module) PlanWarnings(ctx context.Context, p *platform.Platform, project string, plan *change.Plan, desired map[string]change.Resource) []string {
	r, ok := desired[change.KindService+"/payments"]
	if !ok || plan == nil {
		return nil
	}
	touched := false
	for _, o := range plan.Ops {
		touched = touched || o.Address == change.KindService+"/payments"
	}
	var s manifest.Payments
	if !touched || json.Unmarshal(r.Spec, &s) != nil {
		return nil
	}
	a, err := hooks.PeekAccount(ctx, project, s.Account, s.Test)
	if err != nil {
		return []string{"payments: " + noAccount(err, s.Account, s.Test).Error()}
	}
	keys := make([]string, 0, len(s.Offers))
	for k, o := range s.Offers {
		keys = append(keys, k+" ("+o.Price+")")
	}
	sort.Strings(keys)
	how := "REAL cards are charged"
	if !a.Live {
		how = "test mode, no real card is charged"
	}
	out := []string{fmt.Sprintf("payments: sells %s through Stripe account %q: %s", strings.Join(keys, ", "), strings.TrimSuffix(a.Source, hooks.TestSuffix), how)}
	if l := m.lacks(ctx, a); l != nil {
		out = append(out, "payments: "+lacking(l))
	}
	return out
}

// EstimateLoss says what deleting a project means for people who bought.
func (m *Module) EstimateLoss(ctx context.Context, _ *platform.Platform, project string, op change.Op) (*change.Loss, error) {
	if op.Address != change.KindProject || op.Action != change.Delete || m.store == nil {
		return nil, nil
	}
	paid, subs, err := m.store.counts(ctx, project)
	if err != nil || paid == 0 {
		return nil, err
	}
	text := fmt.Sprintf("%d paid orders", paid)
	if subs > 0 {
		text += fmt.Sprintf(" · %d subscriptions that Stripe goes on charging until you cancel them there", subs)
	}
	return &change.Loss{Summary: text}, nil
}

// ---- the app's key ----

// Env gives the project's apps the address and key hasPaid() asks with.
func (m *Module) Env(ctx context.Context, p *platform.Platform, project, _ string) (map[string]string, error) {
	if m.p == nil {
		return nil, nil
	}
	s, err := m.spec(ctx, project)
	if err != nil || s == nil {
		return nil, err
	}
	key, err := m.appKey(ctx, project)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"TIFFIN_PAYMENTS_URL": "http://" + net.JoinHostPort(observe.AppHost(ctx, p), port) + "/v1",
		"TIFFIN_PAYMENTS_KEY": key,
	}, nil
}

func (m *Module) boxSecret(ctx context.Context) ([]byte, error) {
	if b, ok := m.secret.Load().([]byte); ok {
		return b, nil
	}
	m.catMu.Lock()
	defer m.catMu.Unlock()
	sealed, ok, err := m.p.DB.KVGet(ctx, kvNS, "secret")
	if err != nil {
		return nil, err
	}
	var plain []byte
	if ok {
		plain, err = m.p.Secrets.Unseal(sealed)
	} else {
		plain = make([]byte, 32)
		_, _ = rand.Read(plain)
		if sealed, err = m.p.Secrets.Seal(plain); err == nil {
			err = m.p.DB.KVPut(ctx, kvNS, "secret", sealed)
		}
	}
	if err != nil {
		return nil, err
	}
	m.secret.Store(plain)
	return plain, nil
}

// appKey is "tpk_<project>_<mac>": whoever has it is that project's app.
func (m *Module) appKey(ctx context.Context, project string) (string, error) {
	uid, err := m.p.DB.ProjectUID(ctx, project)
	if err != nil {
		return "", err
	}
	secret, err := m.boxSecret(ctx)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("payments app key:" + uid))
	return "tpk_" + project + "_" + hex.EncodeToString(h.Sum(nil))[:48], nil
}

// projectOf is the project whose key a request from an app carries.
func (m *Module) projectOf(r *http.Request) (string, bool) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	rest, ok := strings.CutPrefix(key, "tpk_")
	i := strings.LastIndexByte(rest, '_')
	if !ok || i <= 0 {
		return "", false
	}
	want, err := m.appKey(r.Context(), rest[:i])
	return rest[:i], err == nil && hmac.Equal([]byte(want), []byte(key))
}

// ---- who is asking ----

var engineURL = "http://" + auth.EngineAddr

// verifiedAddr is the address of one of the project's accounts, if it is verified.
func (m *Module) verifiedAddr(ctx context.Context, project, id string) (string, error) {
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return "", err
	}
	if _, ok := res[change.KindService+"/auth"]; !ok {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return auth.VerifiedEmail(ctx, project, id)
}

// signedIn asks the project's sign-in who a request's cookies belong to.
func (m *Module) signedIn(ctx context.Context, project string, h http.Header, host string) (user, error) {
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return user{}, err
	}
	if _, ok := res[change.KindService+"/auth"]; !ok || h.Get("Cookie") == "" && h.Get("Authorization") == "" {
		return user{}, nil
	}
	hosts, err := auth.WebHosts(ctx, m.p, project)
	if err != nil || len(hosts) == 0 {
		return user{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, engineURL+"/api/auth/get-session", nil)
	if err != nil {
		return user{}, err
	}
	if host == "" {
		host = hosts[0].Host
	}
	req.Header.Set("X-Tiffin-Host", host)
	req.Header.Set("X-Tiffin-Auth-Host", hosts[0].Host)
	for _, k := range []string{"Cookie", "Authorization"} {
		if v := h.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return user{}, fmt.Errorf("ask sign-in: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return user{}, fmt.Errorf("sign-in answered %d", resp.StatusCode)
	}
	var s *struct {
		User struct {
			ID            string `json:"id"`
			Email         string `json:"email"`
			EmailVerified bool   `json:"emailVerified"`
		} `json:"user"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&s) != nil || s == nil {
		return user{}, nil
	}
	return user{ID: s.User.ID, Email: cleanEmail(s.User.Email), Verified: s.User.EmailVerified}, nil
}

func (m *Module) problem(project, group, title, detail string) platform.Problem {
	return platform.Problem{Project: project, Source: "webhook", Group: "payments/" + group, Title: title, Where: "payments", Detail: detail}
}
