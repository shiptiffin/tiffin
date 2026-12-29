package payments

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func (f *fixture) as(id, email string) *browser {
	f.users[id] = user{"u_" + id, email, true}
	b := f.browser()
	b.cookies["session"] = id
	return b
}

func (f *fixture) bought(b *browser, offer, email string) (*Order, string) {
	f.t.Helper()
	s, _ := b.buy(offer)
	f.st.pay(s, email, "")
	b.back(s)
	l := f.orders()
	return l[len(l)-1], s
}

func (f *fixture) settle(o *Order) *Order {
	f.t.Helper()
	o, err := f.m.settle(context.Background(), "shop", o.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return o
}

// What an account buys stays with it when another signs in on the same browser.
func TestSharedBrowser(t *testing.T) {
	f := selling(t)
	b := f.as("ann", "ann@example.com")
	f.bought(b, "yearly", "ann@example.com")
	f.eq("ann", b.has(), "pro")
	delete(b.cookies, "session")
	f.eq("signed out", b.has(), "")
	f.users["zed"] = user{"u_zed", "zed@example.com", true}
	b.cookies["session"] = "zed"
	f.eq("zed", b.has(), "")
	if w := b.do("GET", basePath+"/manage", nil); strings.Contains(w.Header().Get("Location"), "billing.stripe") {
		t.Fatalf("zed got to ann's billing page: %s", w.Header().Get("Location"))
	}
}

// Two subscriptions of one customer keep their money apart, and one whose
// dispute is lost is cancelled.
func TestTwoSubscriptions(t *testing.T) {
	f := selling(t)
	if err := f.apply(strings.Replace(shop, `"offers":{`, `"offers":{"news":{"price":"5 USD / month"},`, 1)); err != nil {
		t.Fatal(err)
	}
	b := f.as("ann", "ann@example.com")
	year, _ := f.bought(b, "yearly", "ann@example.com")
	f.pass(time.Hour)
	news, _ := f.bought(b, "news", "ann@example.com")
	if year.Customer == "" || year.Customer != news.Customer {
		t.Fatalf("customers %q, %q", year.Customer, news.Customer)
	}
	if o := f.must("POST", "/v1/projects/shop/payments/orders/"+year.ID+"/refund", obj{"amount": 1000}); o["refunded"] != 1000.0 {
		t.Fatalf("%v", o)
	}
	if n := f.settle(news); n.Refunded != 0 {
		t.Fatalf("news has %d back", n.Refunded)
	}
	f.st.mu.Lock()
	for _, c := range f.st.objs {
		if c["_kind"] == "ch" && c["amount"] == int64(500) {
			c["disputed"] = true
			f.st.put("rk_live_aaa", "dp", obj{"charge": c["id"], "status": "lost"})
		}
	}
	f.st.mu.Unlock()
	f.settle(year)
	f.settle(news)
	f.eq("only the disputed one is closed", b.has(), "pro")
	f.eq("news", f.st.str(news.Subscription, "status"), "canceled")
	f.eq("yearly", f.st.str(year.Subscription, "status"), "active")
}

// Checkouts that could not be made don't keep the others from being checked.
func TestFailedCheckouts(t *testing.T) {
	f := selling(t)
	down := func(v bool) { f.st.mu.Lock(); f.st.down = v; f.st.mu.Unlock() }
	down(true)
	for range 50 {
		f.browser().do("POST", basePath+"/book", url.Values{})
		f.m.limit.reset(f.now())
	}
	down(false)
	f.pass(time.Minute)
	b := f.browser()
	s, _ := b.buy("book")
	f.st.pay(s, "c@example.com", "")
	for range 4 {
		f.pass(10 * time.Minute)
		f.m.checkAll(context.Background())
	}
	f.eq("paid, with no event", b.has(), "book")
	f.pass(40 * time.Minute)
	f.m.checkAll(context.Background())
	expired := 0
	for _, o := range f.orders() {
		if o.Status == "expired" && o.nextCheck == nil {
			expired++
		}
	}
	if expired != 50 {
		t.Fatalf("%d of 50 are given up", expired)
	}
}

func TestOneTrialForAGuest(t *testing.T) {
	f := selling(t)
	b := f.browser()
	for i, want := range []string{"7", ""} {
		s, _ := b.buy("monthly")
		if got := f.st.form[s].Get("subscription_data[trial_period_days]"); got != want {
			t.Fatalf("subscription %d: a trial of %q days", i, got)
		}
		f.st.pay(s, "ann@example.com", "")
		b.back(s)
		f.st.set(f.st.str(s, "subscription"), "status", "canceled")
		l := f.orders()
		f.settle(l[len(l)-1])
	}
}

// The site hears of every end, also one that only time brought.
func TestEndsAreTold(t *testing.T) {
	f := selling(t)
	b := f.browser()
	o, _ := f.bought(b, "yearly", "ann@example.com")
	f.st.set(o.Subscription, "cancel_at_period_end", true)
	f.settle(o)
	f.eq("cancelled", f.tells(), "paid:yearly changed:yearly:cancel")
	f.pass(32 * 24 * time.Hour)
	f.st.set(o.Subscription, "status", "canceled")
	f.settle(o)
	f.settle(o)
	f.eq("its end", f.tells(), "ended:yearly:cancel")

	f.bought(f.browser(), "pack", "c@example.com")
	f.tells()
	for range 91 {
		f.pass(24 * time.Hour)
		f.m.checkAll(context.Background())
	}
	f.eq("a pass", f.tells(), "ended:pack:time")

	f.must("POST", "/v1/projects/shop/payments/orders", obj{"offer": "pack", "email": "d@example.com"})
	f.pass(91 * 24 * time.Hour)
	f.m.checkAll(context.Background())
	f.eq("one given by hand", f.tells(), "paid:pack:hand ended:pack:time")
}

// Nobody is sold a thing again while the bank is still paying for it.
func TestClearing(t *testing.T) {
	f := selling(t)
	b := f.browser()
	s, _ := b.buy("book")
	f.st.pay(s, "d@example.com", "bank")
	b.back(s)
	for _, d := range []time.Duration{0, 25 * time.Hour} {
		f.pass(d)
		w := b.do("POST", basePath+"/all", url.Values{"back": {"/other"}})
		if !strings.Contains(w.Body.String(), "/done?") {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		if _, to := b.buy("book"); !strings.Contains(to, basePath+"/done") {
			t.Fatalf("after %s: sent to %s", d, to)
		}
	}
	if n := len(f.orders()); n != 1 {
		t.Fatalf("%d orders", n)
	}
	f.st.set(f.st.str(s, "payment_intent"), "status", "requires_payment_method")
	if w := b.back(s); !strings.Contains(w.Body.String(), "go through") {
		t.Fatalf("%s", w.Body.String())
	}
	if _, to := b.buy("book"); !strings.Contains(to, "checkout.stripe.test") {
		t.Fatalf("after it failed: %s", to)
	}
}

// News of what was sold through the account a project had before.
func TestMovedAccount(t *testing.T) {
	f := selling(t)
	f.must("POST", "/v1/payments/accounts", obj{"name": "studio", "key": "rk_live_bbb000000000000"})
	b := f.browser()
	_, s := f.bought(b, "book", "a@example.com")
	m := f.as("m", "m@example.com")
	f.bought(m, "yearly", "m@example.com")
	if err := f.apply(strings.Replace(shop, `"payments":{`, `"payments":{"account":"studio",`, 1)); err != nil {
		t.Fatal(err)
	}
	ch := f.st.str(f.st.str(s, "payment_intent"), "latest_charge")
	f.st.set(ch, "amount_refunded", int64(1900))
	f.send(live, liveSecret, "charge.refunded", f.st.set(ch))
	f.eventually("the refund", func() bool { return b.has() == "" })

	if _, to := m.buy("monthly"); !strings.Contains(to, "billing.stripe") {
		t.Fatalf("a member of the old account is sent to %s", to)
	}
	for id, q := range f.st.form {
		if f.st.objs[id]["_kind"] == "bpc" && f.st.objs[id]["_of"] == "rk_live_aaa" && q.Has("features[subscription_update][enabled]") {
			t.Fatal("the old account was offered the new one's plans")
		}
	}
}

// A key that can't say whose it is replaces another only when it sees the
// box's own endpoint. A missing endpoint is a problem people are told.
func TestAccountKeys(t *testing.T) {
	f := selling(t)
	f.st.mu.Lock()
	f.st.mute = true
	f.st.mu.Unlock()
	if c, b := f.call("POST", "/v1/payments/accounts", obj{"key": "rk_live_bbb000000000000"}); c != 409 {
		t.Fatalf("%d %s", c, b)
	}
	f.must("POST", "/v1/payments/accounts", obj{"key": "rk_live_aaa222222222222"})
	problems := func() string {
		_, b := f.call("GET", "/v1/projects/shop/payments", nil)
		return string(b)
	}
	if strings.Contains(problems(), "no working webhook endpoint") {
		t.Fatal(problems())
	}
	f.st.mu.Lock()
	for _, o := range f.st.objs {
		if o["_kind"] == "we" {
			o["status"] = "disabled"
		}
	}
	f.st.mu.Unlock()
	if !strings.Contains(problems(), "no working webhook endpoint") {
		t.Fatal(problems())
	}
}

func TestPaidText(t *testing.T) {
	for want, o := range map[string]*Order{
		", $25 (renews every 3 months)": {Total: 2500, Currency: "usd", Every: "month", Count: 3},
		", $25 (renews every year)":     {Total: 2500, Currency: "usd", Every: "year", Count: 1},
		", $25":                         {Total: 2500, Currency: "usd"},
	} {
		if got := paidText(o); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
