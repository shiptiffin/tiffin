package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// Stripe accounts the payments module sells through. An account is a shared
// Stripe source: the same key, endpoint and inbox that apps' own Stripe hooks
// use. Its test mode is a source of its own beside it, "<name>-test". Every
// project that sells takes its share with a claim made here, which nobody
// writes in a config: sales are tagged with the project's permanent id.

const (
	// nsPayments: project -> the source it sells through, settled when it is
	// first applied, so that connecting another account moves nobody.
	nsPayments = "payments-accounts"
	// SaleTag begins metadata.app of what the box itself sells.
	SaleTag = "tiffin:"
	// TestSuffix ends the name of an account's test-mode source.
	TestSuffix = "-test"

	paymentsHook = "_payments"
	defaultKey   = "_default"
)

// SoldTo is the project with an order that a Stripe event names ("": none).
// The payments module sets it.
var SoldTo func(ctx context.Context, source string, event json.RawMessage) (project string, err error)

// Tag is the metadata.app of a project's sales.
func Tag(uid string) string { return SaleTag + uid }

// ErrNoAccount: no Stripe account is connected for this.
var ErrNoAccount = errors.New("no Stripe account is connected")

// StripeAccount is a connected account.
type StripeAccount struct {
	Source  string // the source's name
	Account string // acct_...
	Live    bool
	Key     string
}

func (m *Module) paymentsHook(ctx context.Context, project string, res map[string]change.Resource) (manifest.Hook, bool) {
	if _, ok := res[change.KindService+"/payments"]; !ok {
		return manifest.Hook{}, false
	}
	src, ok, err := m.p.DB.KVGet(ctx, nsPayments, project)
	if err != nil || !ok {
		return manifest.Hook{}, false
	}
	uid, err := m.p.DB.ProjectUID(ctx, project)
	if err != nil {
		return manifest.Hook{}, false
	}
	return manifest.Hook{Source: string(src), Match: Tag(uid)}, true
}

// AccountOf is the source a project sells through ("" before its first apply).
func AccountOf(ctx context.Context, project string) string {
	if mod.p == nil {
		return ""
	}
	b, _, _ := mod.p.DB.KVGet(ctx, nsPayments, project)
	return string(b)
}

// SellsThrough is the source of the account a project sells through ("": it
// sells nothing, or in Stripe's test mode).
func SellsThrough(ctx context.Context, project string) string {
	if mod.p == nil {
		return ""
	}
	hs, err := mod.projectHooks(ctx, project)
	if err != nil || strings.HasSuffix(hs[paymentsHook].Source, TestSuffix) {
		return ""
	}
	return hs[paymentsHook].Source
}

// SettleAccount decides which connected account a project sells through:
// the one its config names, else the one it has, else the box's first.
func SettleAccount(ctx context.Context, project, named string, test bool) (StripeAccount, error) {
	m := mod
	if m.p == nil {
		return StripeAccount{}, ErrNoAccount
	}
	name := named
	if name == "" {
		name = strings.TrimSuffix(AccountOf(ctx, project), TestSuffix)
	}
	if name == "" {
		b, _, err := m.p.DB.KVGet(ctx, nsPayments, defaultKey)
		if err != nil {
			return StripeAccount{}, err
		}
		name = string(b)
	}
	if name == "" {
		return StripeAccount{}, ErrNoAccount
	}
	if test {
		name += TestSuffix
	}
	a, err := Account(ctx, name)
	if err != nil {
		return StripeAccount{}, err
	}
	if AccountOf(ctx, project) != name {
		if err := m.p.DB.KVPut(ctx, nsPayments, project, []byte(name)); err != nil {
			return StripeAccount{}, err
		}
		m.forgetClaims()
	}
	return a, nil
}

// PeekAccount is SettleAccount without settling, for plans.
func PeekAccount(ctx context.Context, project, named string, test bool) (StripeAccount, error) {
	name := named
	if name == "" {
		name = strings.TrimSuffix(AccountOf(ctx, project), TestSuffix)
	}
	if name == "" && mod.p != nil {
		b, _, _ := mod.p.DB.KVGet(ctx, nsPayments, defaultKey)
		name = string(b)
	}
	if name == "" {
		return StripeAccount{}, ErrNoAccount
	}
	if test {
		name += TestSuffix
	}
	return Account(ctx, name)
}

// Account is a connected account by its source's name.
func Account(ctx context.Context, name string) (StripeAccount, error) {
	m := mod
	if m.p == nil {
		return StripeAccount{}, ErrNoAccount
	}
	s, err := m.lookup(ctx, name)
	if errors.Is(err, errNoSource) || err == nil && (!s.Shared || s.Verify != manifest.VerifyStripe) {
		return StripeAccount{}, ErrNoAccount
	}
	if err != nil {
		return StripeAccount{}, err
	}
	key, ok := m.apiKey(s.st)
	if !ok || len(s.st.Secret) == 0 {
		return StripeAccount{}, ErrNoAccount
	}
	return StripeAccount{Source: name, Account: s.st.Account, Live: s.st.KeyLive, Key: key}, nil
}

// Accounts lists the connected accounts and which is the box's first.
func Accounts(ctx context.Context) (all []StripeAccount, first string, err error) {
	m := mod
	if m.p == nil {
		return nil, "", nil
	}
	srcs, err := m.sources(ctx)
	if err != nil {
		return nil, "", err
	}
	for _, s := range srcs {
		if s.Shared {
			if a, err := Account(ctx, s.Name); err == nil {
				a.Key = s.st.KeyHint
				all = append(all, a)
			}
		}
	}
	b, _, err := m.p.DB.KVGet(ctx, nsPayments, defaultKey)
	return all, string(b), err
}

// SaleEvents are the Stripe events selling needs.
var SaleEvents = []string{
	"checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.async_payment_failed", "checkout.session.expired",
	"charge.succeeded", "charge.refunded", "charge.refund.updated", "charge.dispute.created", "charge.dispute.updated", "charge.dispute.closed",
	"invoice.paid", "invoice.payment_failed",
	"customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted",
}

// ConnectStripe keeps a Stripe key as an account to sell through, and makes
// the webhook endpoint in Stripe itself unless the source already has one.
// A source that is there keeps its secret, so nothing is set up again.
func ConnectStripe(ctx context.Context, name, key string) (StripeAccount, error) {
	m := mod
	if m.st == nil {
		return StripeAccount{}, api.NewProblem(http.StatusServiceUnavailable, "starting", "the webhook inbox is starting")
	}
	key = strings.TrimSpace(key)
	if !stripeapi.ValidKey(key) {
		return StripeAccount{}, api.NewProblem(422, "validation", "that is not a Stripe key: it starts with rk_live_, sk_live_, rk_test_ or sk_test_")
	}
	live := strings.Contains(key, "_live_")
	if !live {
		name += TestSuffix
	}
	c := stripeapi.New(key)
	var acct struct {
		ID string `json:"id"`
	}
	if err := c.Do(ctx, http.MethodGet, "/v1/account", nil, &acct); err != nil && !stripeapi.Denied(err) {
		return StripeAccount{}, err
	}
	old, had := m.state(ctx, name)
	if had && (!old.Shared || old.Verify != manifest.VerifyStripe) {
		return StripeAccount{}, api.NewProblem(http.StatusConflict, "exists", "source "+name+" is not a Stripe source: pick another name")
	}
	if had && old.Account != "" && acct.ID != "" && old.Account != acct.ID {
		p := api.NewProblem(http.StatusConflict, "conflict", name+" is Stripe account "+old.Account+", and this key belongs to "+acct.ID)
		p.Hint = "a new key must be for the same account; connect the other one under its own --name"
		return StripeAccount{}, p
	}
	if had && len(old.Key) > 0 && old.KeyLive != live {
		return StripeAccount{}, api.NewProblem(http.StatusConflict, "conflict", name+" holds a key of the other mode: pick another name")
	}
	if had && len(old.Key) > 0 && (acct.ID == "" || old.Account == "") {
		// The key can't say whose it is, or the source never knew. Only the
		// same account has the endpoint for this address.
		if on, err := endpointEvents(ctx, c, URL(m.p, name)); err != nil || on == nil {
			p := api.NewProblem(http.StatusConflict, "conflict", name+" has a key already, and nothing shows that this one is for the same Stripe account")
			p.Hint = "connect another account under its own --name; for a new key of the same one, let it read the account and its webhook endpoints"
			return StripeAccount{}, p
		}
	}
	secret, endpoint := "", old.Endpoint
	if len(old.Secret) == 0 {
		var err error
		if endpoint, secret, err = makeEndpoint(ctx, c, URL(m.p, name)); err != nil {
			return StripeAccount{}, err
		}
	}
	sealedKey, err := m.p.Secrets.Seal([]byte(key))
	if err != nil {
		return StripeAccount{}, err
	}
	var sealed []byte
	if secret != "" {
		if sealed, err = m.p.Secrets.Seal([]byte(secret)); err != nil {
			return StripeAccount{}, err
		}
	}
	now := m.now().UTC()
	if err := m.update(ctx, name, func(st *sourceState) error {
		if !st.Shared {
			*st = sourceState{Name: name, Shared: true, Verify: manifest.VerifyStripe, CreatedAt: now, CreatedBy: by(ctx)}
		}
		if sealed != nil {
			st.Secret, st.SecretAt, st.SecretBy, st.Endpoint = sealed, &now, by(ctx), endpoint
		}
		if acct.ID != "" {
			st.Account = acct.ID
		}
		st.Key, st.KeyHint, st.KeyLive, st.KeyAt, st.KeyBy = sealedKey, stripeapi.KeyHint(key), live, &now, by(ctx)
		return nil
	}); err != nil {
		return StripeAccount{}, err
	}
	base := strings.TrimSuffix(name, TestSuffix)
	if _, ok, err := m.p.DB.KVGet(ctx, nsPayments, defaultKey); err != nil {
		return StripeAccount{}, err
	} else if !ok {
		if err := m.p.DB.KVPut(ctx, nsPayments, defaultKey, []byte(base)); err != nil {
			return StripeAccount{}, err
		}
	}
	m.forgetClaims()
	m.audit(ctx, "payments.connect", name, map[string]any{"live": live, "account": acct.ID})
	return Account(ctx, name)
}

// makeEndpoint makes the webhook endpoint for url and gives its signing
// secret, which Stripe tells only now: one that is already there for the
// address (an earlier try) is replaced.
func makeEndpoint(ctx context.Context, c *stripeapi.Client, at string) (id, secret string, err error) {
	var old []string
	err = c.List(ctx, "/v1/webhook_endpoints", nil, func(raw json.RawMessage) error {
		var e struct{ ID, URL string }
		if json.Unmarshal(raw, &e) == nil && e.URL == at {
			old = append(old, e.ID)
		}
		return nil
	})
	var made struct{ ID, Secret string }
	if err == nil {
		q := url.Values{"url": {at}, "enabled_events[]": SaleEvents, "api_version": {stripeapi.Version}, "description": {"Payments on " + hostOf(at)}}
		err = c.Do(ctx, http.MethodPost, "/v1/webhook_endpoints", q, &made)
	}
	if err != nil {
		if stripeapi.Denied(err) {
			p := api.NewProblem(422, "precondition", "the key may not make webhook endpoints: "+err.Error())
			p.Hint = "in Stripe, give the key Webhook Endpoints: Write and connect again"
			return "", "", p
		}
		return "", "", err
	}
	for _, id := range old {
		_ = c.Do(ctx, http.MethodDelete, "/v1/webhook_endpoints/"+url.PathEscape(id), nil, nil)
	}
	return made.ID, made.Secret, nil
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return p.Hostname()
}

// EndpointProblem is what is wrong with the account's webhook endpoint in
// Stripe ("": nothing, or the key may not look).
func EndpointProblem(ctx context.Context, a StripeAccount) string {
	if mod.p == nil {
		return ""
	}
	at := URL(mod.p, a.Source)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	on, err := endpointEvents(ctx, stripeapi.New(a.Key), at)
	switch {
	case err != nil || slices.Contains(on, "*"):
		return ""
	case on == nil:
		return "Stripe has no working webhook endpoint for " + at + ", so refunds, renewals and cancellations are noticed up to a day late: turn it on in Stripe, or make it there"
	}
	var gaps []string
	for _, e := range SaleEvents {
		if !slices.Contains(on, e) {
			gaps = append(gaps, e)
		}
	}
	if gaps == nil {
		return ""
	}
	return "Stripe does not send " + strings.Join(gaps, ", ") + " to " + at + ": add them to that webhook endpoint in Stripe"
}

// endpointEvents are the events that the working endpoints for an address are
// sent (nil: there is none).
func endpointEvents(ctx context.Context, c *stripeapi.Client, at string) (on []string, err error) {
	err = c.List(ctx, "/v1/webhook_endpoints", nil, func(raw json.RawMessage) error {
		var e struct {
			URL    string   `json:"url"`
			Status string   `json:"status"`
			Events []string `json:"enabled_events"`
		}
		if json.Unmarshal(raw, &e) == nil && e.URL == at && e.Status == "enabled" {
			on = append(on, e.Events...)
		}
		return nil
	})
	return on, err
}

// UseForSales makes a shared Stripe source that has its key and secret the
// account projects sell through unless they name another.
func UseForSales(ctx context.Context, name string) error {
	a, err := Account(ctx, name)
	if errors.Is(err, ErrNoAccount) {
		p := api.NewProblem(http.StatusConflict, "precondition", name+" is not a shared Stripe source with a signing secret and an API key")
		p.Hint = "tiffin hooks sources list shows them"
		return p
	}
	if err != nil {
		return err
	}
	var acct struct {
		ID string `json:"id"`
	}
	if err := stripeapi.New(a.Key).Do(ctx, http.MethodGet, "/v1/account", nil, &acct); err == nil && acct.ID != "" {
		if err := mod.update(ctx, name, func(st *sourceState) error { st.Account = acct.ID; return nil }); err != nil {
			return err
		}
	}
	return mod.p.DB.KVPut(ctx, nsPayments, defaultKey, []byte(strings.TrimSuffix(name, TestSuffix)))
}
