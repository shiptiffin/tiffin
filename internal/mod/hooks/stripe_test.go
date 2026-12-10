package hooks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// fakeStripe answers the reads the resolver and the reconciler make, from
// objects in the documented shapes of stripeapi.Version.
type fakeStripe struct {
	mu      sync.Mutex
	t       *testing.T
	key     string
	objects map[string]map[string]any
	events  []map[string]any
	calls   []string
	deny    map[string]bool // paths refused with 403
	down    int             // answer this many requests with a 500
}

func newFakeStripe(t *testing.T, key string) *fakeStripe {
	f := &fakeStripe{t: t, key: key, objects: map[string]map[string]any{}, deny: map[string]bool{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	old := stripeapi.Base
	stripeapi.Base = srv.URL
	t.Cleanup(func() { stripeapi.Base = old })
	return f
}

func (f *fakeStripe) put(objs ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range objs {
		f.objects[o["id"].(string)] = o
	}
}

func (f *fakeStripe) reset() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.URL.Path)
	if r.Header.Get("Stripe-Version") != stripeapi.Version {
		f.t.Errorf("%s without Stripe-Version", r.URL.Path)
	}
	fail := func(status int, msg string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": msg}})
	}
	if f.down > 0 {
		f.down--
		fail(500, "An unknown error occurred")
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		fail(401, "Invalid API Key provided")
		return
	}
	if f.deny[r.URL.Path] {
		fail(403, "The provided key does not have the required permissions for this endpoint")
		return
	}
	q := r.URL.Query()
	send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	list := func(data []any) { send(map[string]any{"object": "list", "data": data, "has_more": false}) }
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
	switch {
	case r.URL.Path == "/v1/events":
		gte, _ := strconv.ParseInt(q.Get("created[gte]"), 10, 64)
		data := []any{}
		for _, e := range f.events {
			if e["created"].(int64) >= gte {
				data = append(data, e)
			}
		}
		list(data)
	case r.URL.Path == "/v1/invoice_payments":
		data := []any{}
		for _, o := range f.objects {
			pay, _ := o["payment"].(map[string]any)
			if o["object"] == "invoice_payment" && pay["payment_intent"] == q.Get("payment[payment_intent]") && q.Get("payment[type]") == "payment_intent" {
				data = append(data, o)
			}
		}
		list(data)
	case len(parts) == 4 && parts[0] == "checkout" && parts[3] == "line_items":
		items, _ := f.objects[parts[2]]["line_items_data"].([]any)
		list(append([]any{}, items...))
	case len(parts) == 2:
		o := f.objects[parts[1]]
		if o == nil {
			w.WriteHeader(404)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "resource_missing", "message": "No such object: " + parts[1]}})
			return
		}
		send(o)
	default:
		fail(404, "Unrecognized request URL")
	}
}

func stripeEvent(id, typ string, obj map[string]any, at time.Time) map[string]any {
	return map[string]any{"id": id, "object": "event", "api_version": stripeapi.Version, "type": typ, "created": at.Unix(),
		"livemode": false, "pending_webhooks": 1, "data": map[string]any{"object": obj}}
}

func meta(app string) map[string]any {
	if app == "" {
		return map[string]any{}
	}
	return map[string]any{"app": app}
}

// stripeSetup is a shared Stripe source "pay" with a key, taken by alpha
// (match: its slug), by beta (match "beta-app") and, by products, gamma.
func stripeSetup(t *testing.T) (*harness, *fakeStripe) {
	h := newHarness(t)
	f := newFakeStripe(t, "rk_test_routing0000")
	h.ok(http.MethodPost, "/v1/hooks/sources", map[string]string{"name": "pay", "verify": "stripe"}, nil)
	h.ok(http.MethodPut, "/v1/hooks/sources/pay/secret", map[string]string{"value": "whsec_pay"}, nil)
	if code := h.call(http.MethodPut, "/v1/hooks/sources/pay/key", map[string]string{"value": "rk_test_wrong00000"}, nil); code != 422 {
		t.Fatalf("a key Stripe refuses: %d", code)
	}
	var si SourceInfo
	h.ok(http.MethodPut, "/v1/hooks/sources/pay/key", map[string]string{"value": "rk_test_routing0000"}, &si)
	if si.Key != "rk_test_…0000" || si.KeyMode != "test" || si.Reconciler == nil || si.Reconciler.State != "pending" {
		t.Fatalf("key %+v", si)
	}
	h.apply(`{"project":"alpha","apps":{"web":{}},"hooks":{"stripe":{"source":"pay","path":"/api/stripe/"}}}`)
	h.apply(`{"project":"beta","apps":{"web":{}},"hooks":{"stripe":{"source":"pay","match":"beta-app","path":"/api/stripe/"}}}`)
	h.apply(`{"project":"gamma","apps":{"web":{}},"hooks":{"stripe":{"source":"pay","match":"gamma","products":["prod_g"],"path":"/stripe/"}}}`)
	f.reset()
	return h, f
}

func (h *harness) stripe(ev map[string]any) EventInfo {
	h.t.Helper()
	body, _ := json.Marshal(ev)
	hdr := http.Header{}
	hdr.Set("Stripe-Signature", signStripe(body, "whsec_pay", time.Now()))
	code, out := h.post("pay", body, hdr)
	if code != 200 {
		h.t.Fatalf("post %s: %d %v", ev["type"], code, out)
	}
	return h.event(out["id"].(string)).EventInfo
}

// Every row of the resolver, against a fake Stripe.
func TestStripeRouting(t *testing.T) {
	h, f := stripeSetup(t)
	now := time.Now()
	f.put(
		map[string]any{"id": "pi_tagged", "object": "payment_intent", "metadata": meta("alpha")},
		map[string]any{"id": "pi_sub", "object": "payment_intent", "metadata": meta("")},
		map[string]any{"id": "inpay_1", "object": "invoice_payment", "invoice": "in_sub", "status": "paid",
			"payment": map[string]any{"type": "payment_intent", "payment_intent": "pi_sub"}},
		map[string]any{"id": "in_sub", "object": "invoice", "metadata": meta(""),
			"parent": map[string]any{"type": "subscription_details", "subscription_details": map[string]any{"subscription": "sub_beta", "metadata": meta("")}}},
		map[string]any{"id": "sub_beta", "object": "subscription", "metadata": meta("beta-app")},
		map[string]any{"id": "pi_3ds", "object": "payment_intent", "metadata": meta(""), "payment_details": map[string]any{"order_reference": "in_sub"}},
		map[string]any{"id": "ch_nopi", "object": "charge", "metadata": meta(""), "payment_intent": "pi_tagged"},
		map[string]any{"id": "prod_a", "object": "product", "metadata": meta("alpha")},
		map[string]any{"id": "cs_lines", "object": "checkout.session", "line_items_data": []any{
			map[string]any{"id": "li_1", "object": "item", "price": map[string]any{"id": "price_g", "product": "prod_g"}}}},
	)
	for _, tc := range []struct {
		name, typ string
		obj       map[string]any
		project   string
		via       string
	}{
		{"checkout session", "checkout.session.completed",
			map[string]any{"id": "cs_1", "object": "checkout.session", "metadata": meta("alpha"), "payment_intent": "pi_x"}, "alpha", "metadata"},
		{"checkout session, tag on its PaymentIntent", "checkout.session.completed",
			map[string]any{"id": "cs_2", "object": "checkout.session", "metadata": meta(""), "payment_intent": "pi_tagged"}, "alpha", "payment_intent"},
		{"payment intent", "payment_intent.succeeded",
			map[string]any{"id": "pi_9", "object": "payment_intent", "metadata": meta("beta-app")}, "beta", "metadata"},
		{"charge with empty metadata takes its PaymentIntent's tag", "charge.succeeded",
			map[string]any{"id": "ch_1", "object": "charge", "metadata": meta(""), "payment_intent": "pi_tagged"}, "alpha", "payment_intent"},
		{"refunded charge of a subscription: PaymentIntent, invoice, subscription", "charge.refunded",
			map[string]any{"id": "ch_2", "object": "charge", "metadata": meta(""), "payment_intent": "pi_sub"}, "beta", "subscription"},
		{"subscription's first payment before the invoice is paid: the PaymentIntent's order reference", "payment_intent.requires_action",
			map[string]any{"id": "pi_3ds", "object": "payment_intent", "metadata": meta(""), "payment_details": map[string]any{"order_reference": "in_sub"}}, "beta", "subscription"},
		{"charge of that PaymentIntent", "charge.succeeded",
			map[string]any{"id": "ch_3ds", "object": "charge", "metadata": meta(""), "payment_intent": "pi_3ds"}, "beta", "subscription"},
		{"dispute", "charge.dispute.created",
			map[string]any{"id": "dp_1", "object": "dispute", "charge": "ch_2", "payment_intent": "pi_tagged"}, "alpha", "payment_intent"},
		{"refund by its charge", "refund.created",
			map[string]any{"id": "re_1", "object": "refund", "charge": "ch_nopi", "payment_intent": nil}, "alpha", "payment_intent"},
		{"subscription", "customer.subscription.updated",
			map[string]any{"id": "sub_2", "object": "subscription", "metadata": meta("beta-app")}, "beta", "metadata"},
		{"invoice with the subscription's metadata copied", "invoice.paid",
			map[string]any{"id": "in_1", "object": "invoice", "metadata": meta(""),
				"parent": map[string]any{"type": "subscription_details", "subscription_details": map[string]any{"subscription": "sub_x", "metadata": meta("alpha")}}},
			"alpha", "invoice.subscription_details"},
		{"invoice takes its subscription's tag", "invoice.payment_failed",
			map[string]any{"id": "in_2", "object": "invoice", "metadata": meta(""),
				"parent": map[string]any{"type": "subscription_details", "subscription_details": map[string]any{"subscription": "sub_beta", "metadata": meta("")}}},
			"beta", "subscription"},
		{"invoice payment", "invoice_payment.paid",
			map[string]any{"id": "inpay_2", "object": "invoice_payment", "invoice": "in_sub"}, "beta", "subscription"},
		{"product", "product.updated", map[string]any{"id": "prod_b", "object": "product", "metadata": meta("beta-app")}, "beta", "metadata"},
		{"price takes its product's tag", "price.updated",
			map[string]any{"id": "price_a", "object": "price", "metadata": meta(""), "product": "prod_a"}, "alpha", "product"},
		{"price in a products list", "price.created",
			map[string]any{"id": "price_g2", "object": "price", "metadata": meta(""), "product": "prod_g"}, "gamma", "products"},
		{"session whose line items are in a products list", "checkout.session.completed",
			map[string]any{"id": "cs_lines", "object": "checkout.session", "metadata": meta("")}, "gamma", "products"},
		{"any object's metadata.app", "customer.updated",
			map[string]any{"id": "cus_1", "object": "customer", "metadata": meta("alpha")}, "alpha", "metadata"},
		{"nothing to go by", "charge.succeeded",
			map[string]any{"id": "ch_3", "object": "charge", "metadata": meta(""), "payment_intent": "pi_missing"}, "", ""},
		{"a tag no project takes", "customer.created",
			map[string]any{"id": "cus_2", "object": "customer", "metadata": meta("nobody")}, "", "metadata"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := h.stripe(stripeEvent("evt_"+strings.ReplaceAll(tc.name, " ", "_"), tc.typ, tc.obj, now))
			if ev.Project != tc.project || ev.RouteVia != tc.via {
				t.Fatalf("routed to %q via %q (%s), want %q via %q", ev.Project, ev.RouteVia, ev.Error, tc.project, tc.via)
			}
			want := StatusQueued
			if tc.project == "" {
				want = StatusUnrouted
			}
			if ev.Status != want {
				t.Fatalf("status %s: %s", ev.Status, ev.Error)
			}
		})
	}
	// What objects were found tagged with is cached: another charge of the
	// subscription's PaymentIntent costs no lookups.
	f.reset()
	ev := h.stripe(stripeEvent("evt_again", "charge.succeeded", map[string]any{"id": "ch_4", "object": "charge", "metadata": meta(""), "payment_intent": "pi_sub"}, now))
	if ev.Project != "beta" || len(f.reset()) != 0 {
		t.Fatalf("cached: %+v", ev)
	}
	// The delivery carries the routing.
	ds := h.q.deliveries()
	last := ds[len(ds)-1]
	if last.project != "beta" || last.payload.Routing.Key != "beta-app" || last.payload.Provider != "stripe" || last.payload.EventID != "evt_again" || last.payload.Type != "charge.succeeded" {
		t.Fatalf("delivery %+v", last)
	}
	unrouted := h.events("pay", StatusUnrouted)
	if len(unrouted) != 2 {
		t.Fatalf("unrouted %+v", unrouted)
	}
}

// A lookup Stripe fails (a 500) keeps the event pending, tried again later.
func TestStripeRoutingRetries(t *testing.T) {
	h, f := stripeSetup(t)
	f.put(map[string]any{"id": "pi_tagged", "object": "payment_intent", "metadata": meta("alpha")})
	f.down = 1
	ev := h.stripe(stripeEvent("evt_down", "charge.succeeded", map[string]any{"id": "ch_1", "object": "charge", "payment_intent": "pi_tagged"}, time.Now()))
	if ev.Status != StatusPending || !strings.Contains(ev.Error, "unknown error") {
		t.Fatalf("pending %+v", ev)
	}
	// The worker's next pass (its turn moved to now).
	h.m.now = func() time.Time { return time.Now().Add(time.Hour) }
	h.m.drain(context.Background())
	if ev := h.event(ev.ID); ev.Status != StatusQueued || ev.Project != "alpha" {
		t.Fatalf("after retry %+v", ev)
	}
}

// A key without access to an object leaves a note on the unrouted event.
func TestStripeRoutingDenied(t *testing.T) {
	h, f := stripeSetup(t)
	f.deny["/v1/payment_intents/pi_1"] = true
	ev := h.stripe(stripeEvent("evt_denied", "charge.succeeded", map[string]any{"id": "ch_1", "object": "charge", "payment_intent": "pi_1"}, time.Now()))
	if ev.Status != StatusUnrouted || !strings.Contains(ev.Error, "required permissions") {
		t.Fatalf("denied %+v", ev)
	}
}

func TestReconciler(t *testing.T) {
	h, f := stripeSetup(t)
	now := time.Now()
	sent := stripeEvent("evt_sent", "checkout.session.completed", map[string]any{"id": "cs_1", "object": "checkout.session", "metadata": meta("alpha")}, now)
	missed := stripeEvent("evt_missed", "checkout.session.completed", map[string]any{"id": "cs_2", "object": "checkout.session", "metadata": meta("beta-app")}, now)
	old := stripeEvent("evt_old", "checkout.session.completed", map[string]any{"id": "cs_0", "object": "checkout.session", "metadata": meta("alpha")}, now.Add(-48*time.Hour))
	f.events = []map[string]any{missed, sent, old}
	h.stripe(sent)
	before := len(h.q.deliveries())

	src, err := h.m.lookup(context.Background(), "pay")
	if err != nil {
		t.Fatal(err)
	}
	if st := h.m.reconcile(context.Background(), src); st.State != ReconOK || st.Inserted != 1 {
		t.Fatalf("reconcile %+v", st)
	}
	ds := h.q.deliveries()
	if len(ds) != before+1 || ds[len(ds)-1].payload.EventID != "evt_missed" || ds[len(ds)-1].project != "beta" {
		t.Fatalf("deliveries %+v", ds[before:])
	}
	evs := h.events("pay", "")
	if len(evs) != 2 || evs[0].Origin != "reconcile" || evs[1].Origin != "push" {
		t.Fatalf("events %+v", evs)
	}
	// Run again: nothing new. Within 15 minutes reconcileAll skips it.
	src, _ = h.m.lookup(context.Background(), "pay")
	if st := h.m.reconcile(context.Background(), src); st.State != ReconOK || st.Inserted != 0 {
		t.Fatalf("again %+v", st)
	}
	f.reset()
	h.m.reconcileAll(context.Background())
	if calls := f.reset(); len(calls) != 0 {
		t.Fatalf("reconciled within 15 minutes: %v", calls)
	}

	// A key that may not list events: unavailable, said in status, no crash.
	f.deny["/v1/events"] = true
	src, _ = h.m.lookup(context.Background(), "pay")
	if st := h.m.reconcile(context.Background(), src); st.State != ReconUnavailable || !strings.Contains(st.Message, "Events: Read") {
		t.Fatalf("denied %+v", st)
	}
	var list []SourceInfo
	h.ok(http.MethodGet, "/v1/hooks/sources", nil, &list)
	if len(list) != 1 || list[0].Reconciler.State != ReconUnavailable || list[0].Counts[StatusQueued] != 2 {
		t.Fatalf("sources %+v", list)
	}
	// A key set without the permission says so at once.
	h.ok(http.MethodPut, "/v1/hooks/sources/pay/key", map[string]string{"value": "rk_test_routing0000"}, &list[0])
	if list[0].Reconciler.State != ReconUnavailable {
		t.Fatalf("set-key without Events: Read %+v", list[0].Reconciler)
	}
}

func TestStripeKey(t *testing.T) {
	h, _ := stripeSetup(t)
	ctx := context.Background()
	if key, src, ok := StripeKey(ctx, "beta"); !ok || key != "rk_test_routing0000" || src != "pay" {
		t.Fatalf("shared: %q %q %v", key, src, ok)
	}
	if _, _, ok := StripeKey(ctx, "nobody"); ok {
		t.Fatal("a project without Stripe hooks has a key")
	}
	// A project's own Stripe source with a key comes first.
	h.apply(`{"project":"beta","apps":{"web":{}},"hooks":{"own":{"verify":"stripe","path":"/s/"},"stripe":{"source":"pay","match":"beta-app"}}}`)
	if src, ok := HasStripe(ctx, "beta"); !ok || src != "beta.own" {
		t.Fatalf("has stripe: %q %v", src, ok)
	}
	if _, src, _ := StripeKey(ctx, "beta"); src != "pay" {
		t.Fatalf("own source without a key: %q", src)
	}
	h.ok(http.MethodPut, "/v1/hooks/sources/beta.own/key", map[string]string{"value": "rk_test_routing0000"}, nil)
	if _, src, _ := StripeKey(ctx, "beta"); src != "beta.own" {
		t.Fatalf("own source: %q", src)
	}
}

// The account's own events (a payout) stay unrouted without an alert; an
// untagged sale event alerts.
func TestStripeUnroutedAlerts(t *testing.T) {
	h, _ := stripeSetup(t)
	now := time.Now()
	before := alerts.count()
	for _, ev := range []map[string]any{
		stripeEvent("evt_payout", "payout.paid", map[string]any{"id": "po_1", "object": "payout"}, now),
		stripeEvent("evt_cap", "capability.updated", map[string]any{"id": "card_payments", "object": "capability"}, now),
		stripeEvent("evt_exp", "checkout.session.expired", map[string]any{"id": "cs_exp", "object": "checkout.session", "metadata": meta(""), "payment_link": "plink_1"}, now),
		// A tag no project takes, on events that are no sale.
		stripeEvent("evt_exp_tag", "checkout.session.expired", map[string]any{"id": "cs_exp2", "object": "checkout.session", "metadata": meta("alpha-pricecheck")}, now),
		stripeEvent("evt_prod", "product.created", map[string]any{"id": "prod_new", "object": "product", "metadata": meta("not-here-yet")}, now),
		stripeEvent("evt_pi_new", "payment_intent.created", map[string]any{"id": "pi_new", "object": "payment_intent", "metadata": meta("")}, now),
	} {
		if got := h.stripe(ev); got.Status != StatusUnrouted {
			t.Fatalf("%s: status %s", got.Type, got.Status)
		}
	}
	if alerts.count() != before {
		t.Fatal("an alert for the account's own events")
	}
	if got := h.stripe(stripeEvent("evt_sale", "charge.succeeded", map[string]any{"id": "ch_x", "object": "charge", "metadata": meta("")}, now)); got.Status != StatusUnrouted {
		t.Fatalf("sale: status %s", got.Status)
	}
	if alerts.count() != before+1 {
		t.Fatal("no alert for an untagged sale")
	}
}

// What the source's elsewhere list names (an app on another box by its tag,
// an older product by its id) stays unrouted, says so and raises no alert.
// A sale tagged for nobody still alerts.
func TestStripeHandledElsewhere(t *testing.T) {
	h, f := stripeSetup(t)
	now := time.Now()
	ctx := context.Background()
	if err := h.m.update(ctx, "pay", func(st *sourceState) error {
		st.Elsewhere, st.AlertedAt = []string{"other-box-app", "prod_old"}, nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.m.forgetClaims()
	f.put(map[string]any{"id": "sub_old", "object": "subscription", "metadata": meta(""),
		"items": map[string]any{"data": []any{map[string]any{"id": "si_1", "price": map[string]any{"id": "price_old", "product": "prod_old"}}}}})
	before := alerts.count()
	for _, ev := range []map[string]any{
		stripeEvent("evt_other", "checkout.session.completed", map[string]any{"id": "cs_o", "object": "checkout.session", "metadata": meta("other-box-app")}, now),
		stripeEvent("evt_old_inv", "invoice.paid", map[string]any{"id": "in_old", "object": "invoice", "metadata": meta(""),
			"parent": map[string]any{"type": "subscription_details", "subscription_details": map[string]any{"subscription": "sub_old", "metadata": meta("")}}}, now),
	} {
		got := h.stripe(ev)
		if got.Status != StatusUnrouted || got.RouteVia != viaElsewhere || !strings.Contains(got.Error, "outside this box") {
			t.Fatalf("%s: %+v", got.Type, got)
		}
	}
	if alerts.count() != before {
		t.Fatal("an alert for events handled elsewhere")
	}
	if got := h.stripe(stripeEvent("evt_typo", "checkout.session.completed", map[string]any{"id": "cs_t", "object": "checkout.session", "metadata": meta("alhpa")}, now)); got.RouteVia == viaElsewhere {
		t.Fatalf("typo: %+v", got)
	}
	if alerts.count() != before+1 {
		t.Fatal("no alert for a sale tagged for nobody")
	}
}
