package analytics

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// With attribution off, what ties visits, sign-ups and payments to people goes
// after 30 days; on again before that, it stays. Payments and visits stay.
func TestPeopleGoAMonthAfterAttribution(t *testing.T) {
	h := newRevHarness(t)
	ctx := context.Background()
	on := `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{"attribution":{}}}}`
	off := `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{}}}`
	applyManifest(t, h.db, on)
	at := time.Now().UTC().Add(-time.Hour)
	touch := Touch{Session: 5, At: at, Source: "Reddit", Landing: "/"}
	if err := h.m.store.Insert(ctx, []Event{{TS: at, Project: "shop", App: "web", Kind: "pageview", Name: "pageview", Path: "/", Visitor: 1, Session: 5, Person: "ann"}}); err != nil {
		t.Fatal(err)
	}
	_ = h.m.attr.putFirstVisit(ctx, "shop", "ann", touch)
	_ = h.m.attr.putSignup(ctx, "shop", Signup{UserID: "u_1", At: at, Matched: "visit", Visit: touch})
	p, err := h.m.attr.putPayment(ctx, "shop", payment{ID: "ch_1", Provider: providerStripe, Kind: kindPayment, At: at, Amount: 900, Currency: "usd",
		AccountAmount: 900, AccountCurrency: "usd", Status: "succeeded", RefUser: "u_1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.m.match(ctx, "shop", p, nil); err != nil {
		t.Fatal(err)
	}
	left := func() (people int, signup bool, user string) {
		t.Helper()
		ps, err := h.m.store.People(ctx, "shop")
		if err != nil {
			t.Fatal(err)
		}
		su, _ := h.m.attr.signup(ctx, "shop", "u_1")
		pay, err := h.m.attr.getPayment(ctx, "shop", "ch_1")
		if err != nil || pay == nil || pay.Amount != 900 || pay.Last.Source != "Reddit" {
			t.Fatalf("the payment went too: %+v %v", pay, err)
		}
		return len(ps), su != nil, pay.UserID
	}
	now := time.Now()
	step := func(manifest string, after time.Duration) {
		t.Helper()
		applyManifest(t, h.db, manifest)
		h.m.settings.forget("shop")
		if err := h.m.forgetWhenOff(ctx, "shop", now.Add(after)); err != nil {
			t.Fatal(err)
		}
	}
	const day = 24 * time.Hour
	step(off, 0)
	step(off, 29*day)
	step(on, 29*day) // a mistake, put right: the 30 days start again
	step(off, 40*day)
	step(off, 69*day)
	if n, su, user := left(); n != 1 || !su || user != "u_1" {
		t.Fatalf("too soon: %d people, sign-up %v, payment by %q", n, su, user)
	}
	step(off, 71*day)
	if n, su, user := left(); n != 0 || su || user != "" {
		t.Fatalf("after 30 days: %d people, sign-up %v, payment by %q", n, su, user)
	}
	if _, pv, _, _ := h.m.store.Counts(ctx, Query{Project: "shop", From: at.Add(-time.Hour), To: now}); pv != 1 {
		t.Fatalf("%d page views left", pv)
	}
}

type brokenVitals struct {
	Store
	broken bool
}

func (b *brokenVitals) AddVitals(ctx context.Context, rows []VitalCount) error {
	if b.broken {
		return errors.New("the database is away")
	}
	return b.Store.AddVitals(ctx, rows)
}

// Page speed measured while the store is away is written once it is back.
func TestVitalsOutliveAnOutage(t *testing.T) {
	st, err := openTestStore(t, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	b := &brokenVitals{Store: st, broken: true}
	day := dayOf(time.Now())
	v := &Vitals{Store: b, counts: map[vitalKey]int64{{"shop", "web", day, "/", "LCP", 10}: 3}}
	if err := v.Flush(t.Context()); err == nil {
		t.Fatal("no error")
	}
	b.broken = false
	if err := v.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Vitals(t.Context(), Query{Project: "shop", From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour)})
	if len(got) != 1 || got[0].N != 3 {
		t.Fatalf("%+v", got)
	}
}

// Buying again used to be called a renewal; what a subscription charged still is.
func TestRepeatPurchasesStopBeingRenewals(t *testing.T) {
	if onPostgres {
		t.Skip("attribution.db's own upgrade")
	}
	path := filepath.Join(t.TempDir(), "attribution.db")
	s, err := openAttrStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for id, p := range map[string]payment{"again": {}, "cycle": {BillingReason: "subscription_cycle"}, "sub": {Subscription: "sub_1"}, "told": {Renewal: true}} {
		p.ID, p.Provider, p.Kind, p.At, p.Currency, p.AccountCurrency, p.Status = id, providerStripe, kindRenewal, time.Now(), "usd", "usd", "succeeded"
		if _, err := s.putPayment(t.Context(), "shop", p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 2`); err != nil {
		t.Fatal(err)
	}
	s.close()
	if s, err = openAttrStore(path); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for id, want := range map[string]string{"again": kindPayment, "cycle": kindRenewal, "sub": kindRenewal, "told": kindRenewal} {
		if p, _ := s.getPayment(t.Context(), "shop", id); p.Kind != want {
			t.Errorf("%s is a %s", id, p.Kind)
		}
	}
}
