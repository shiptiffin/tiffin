package analytics

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

// said is a query's rows as text, for tests that look at the tables themselves.
func said(t *testing.T, s Store, project, q string) string {
	t.Helper()
	var out []string
	if err := s.(*pgStore).db.In(context.Background(), project, func(tx platdb.Tx) error {
		rows, err := tx.Query(context.Background(), `SELECT row_to_json(x)::text FROM (`+q+`) AS x`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

func onlyPostgres(t *testing.T) {
	if !onPostgres {
		t.Skip("attribution.db doesn't keep this")
	}
}

// What was bought, at what price, how a subscription went, and disputes.
func TestWhatWasSold(t *testing.T) {
	onlyPostgres(t)
	h := newRevHarness(t)
	ctx := context.Background()
	applyManifest(t, h.db, `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{"attribution":{}}}}`)
	key := "rk_" + "test_" + "fake0000000000000000000001234"
	useStripeKey(t, key)
	f := newFakeStripe(t, key)
	price := map[string]any{"id": "price_once", "unit_amount": 1000, "currency": "usd", "product": map[string]any{"id": "prod_pack", "name": "Song pack"}}
	cs := stSessionObj("cs_1", "payment", "pi_1", "", "", "", days(2))
	cs["line_items"] = map[string]any{"object": "list", "has_more": false, "data": []any{map[string]any{"description": "Song pack", "quantity": 2, "amount_total": 1800, "price": price}}}
	in := stInvoiceObj("in_1", "subscription_create", "sub_1", days(3))
	in["lines"] = map[string]any{"data": []any{map[string]any{"description": "1 × Pro", "quantity": 1, "amount": 1500, "discount_amounts": []any{map[string]any{"amount": 300}},
		"pricing": map[string]any{"price_details": map[string]any{"price": "price_pro", "product": "prod_pro"}}}}}
	f.put(cs, in, stCh("ch_1", 1800, "usd", "", "pi_1", days(2), "txn_1", nil), stBT("txn_1", 1800, "usd"),
		stInvoicePay("inpay_1", "in_1", "pi_2", days(3)), stCh("ch_2", 1200, "usd", "cus_1", "pi_2", days(3), "txn_2", nil), stBT("txn_2", 1200, "usd"),
		stSub("sub_1", "cus_1", "active", "usd", 1500, "month"))
	if c := h.call("POST", "/v1/analytics/stripe", map[string]string{"project": "shop"}, nil); c != 200 && c != 202 {
		t.Fatalf("connect: %d", c)
	}
	for range 200 {
		if c, _ := h.m.stripeConn(ctx, "shop"); c != nil && c.Backfill.State != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	const lines = `SELECT p.external_id AS id, d.external_id AS product, d.name, r.external_id AS price, r.unit_amount, r.every, l.quantity, l.amount FROM sales.payment_lines l
		JOIN sales.payments p ON p.id = l.payment_id JOIN sales.products d ON d.id = l.product_id LEFT JOIN sales.prices r ON r.id = l.price_id ORDER BY 1`
	if got := said(t, h.m.store, "shop", lines); got != `{"id":"ch_1","product":"prod_pack","name":"Song pack","price":"price_once","unit_amount":1000,"every":"once","quantity":2,"amount":1800}
{"id":"ch_2","product":"prod_pro","name":"","price":"price_pro","unit_amount":null,"every":null,"quantity":1,"amount":1200}` {
		t.Fatalf("lines:\n%s", got)
	}
	if got := said(t, h.m.store, "shop", `SELECT provider, live FROM core.connections`); got != `{"provider":"stripe","live":false}` {
		t.Fatalf("connections: %s", got)
	}

	// The subscription goes past due and ends; late news from before that is history only.
	at := time.Now().Add(time.Minute).Truncate(time.Second)
	h.hook("shop", event("evt_1", "customer.subscription.updated", stSub("sub_1", "cus_1", "past_due", "usd", 1500, "month"), at.Add(time.Hour)))
	h.hook("shop", event("evt_2", "customer.subscription.updated", stSub("sub_1", "cus_1", "past_due", "usd", 1500, "month"), at.Add(90*time.Minute))) // no change
	h.hook("shop", event("evt_3", "customer.subscription.deleted", stSub("sub_1", "cus_1", "canceled", "usd", 1500, "month"), at.Add(2*time.Hour)))
	h.hook("shop", event("evt_4", "customer.subscription.updated", stSub("sub_1", "cus_1", "active", "usd", 2500, "month"), at))
	if got := said(t, h.m.store, "shop", `SELECT status, monthly FROM sales.subscription_changes ORDER BY at`); got != `{"status":"active","monthly":1500}
{"status":"active","monthly":2500}
{"status":"past_due","monthly":1500}
{"status":"canceled","monthly":1500}` {
		t.Fatalf("history:\n%s", got)
	}
	if got := said(t, h.m.store, "shop", `SELECT status, monthly FROM sales.subscriptions`); got != `{"status":"canceled","monthly":1500}` {
		t.Fatalf("subscription: %s", got)
	}

	// A dispute, told out of order; one about somebody else's payment is not ours.
	dp := func(id, charge, status string) map[string]any {
		return map[string]any{"id": id, "object": "dispute", "charge": charge, "amount": 1800, "currency": "usd", "reason": "fraudulent", "status": status, "created": at.Unix()}
	}
	h.hook("shop", event("evt_5", "charge.dispute.closed", dp("dp_1", "ch_1", "lost"), at.Add(time.Hour)))
	h.hook("shop", event("evt_6", "charge.dispute.created", dp("dp_1", "ch_1", "needs_response"), at))
	h.hook("shop", event("evt_7", "charge.dispute.created", dp("dp_2", "ch_other", "needs_response"), at))
	if got := said(t, h.m.store, "shop", `SELECT d.external_id AS id, p.external_id AS payment, d.status FROM sales.disputes d LEFT JOIN sales.payments p ON p.id = d.payment_id`); got != `{"id":"dp_1","payment":"ch_1","status":"lost"}` {
		t.Fatalf("disputes: %s", got)
	}
	if _, waiting, failed, _ := h.m.queue.eventStats(ctx, "shop"); waiting != 0 || failed != 0 {
		t.Fatalf("%d events waiting, %d failed", waiting, failed)
	}
}

// A refund told before its payment finds it, and a touch is kept once
// however many things credit it.
func TestRefundBeforeItsPayment(t *testing.T) {
	onlyPostgres(t)
	st, _ := openTestStore(t, "")
	r := openTestRecords(t, st)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Millisecond)
	pay := payment{Provider: providerStripe, Kind: kindPayment, At: at, Amount: 900, Currency: "usd", AccountAmount: 900, AccountCurrency: "usd", Status: "succeeded"}
	refund := pay
	refund.ID, refund.Kind, refund.Parent, refund.Amount, refund.AccountAmount = "re_1", kindRefund, "ch_1", -900, -900
	if _, err := r.putPayment(ctx, "shop", refund); err != nil {
		t.Fatal(err)
	}
	if err := r.putSignup(ctx, "shop", Signup{UserID: "u_1", At: at, Matched: "visit", Visit: Touch{Session: 5, At: at, Source: "Reddit", Landing: "/"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.putCheckout(ctx, "shop", "cs_1", Touch{Session: 5, At: at, Source: "Reddit", Landing: "/"}, at); err != nil {
		t.Fatal(err)
	}
	pay.ID = "ch_1"
	p, err := r.putPayment(ctx, "shop", pay)
	if err != nil {
		t.Fatal(err)
	}
	su, _ := r.signup(ctx, "shop", "u_1")
	p.UserID, p.MatchedBy, p.FirstFrom, p.First, p.LastFrom, p.Last = "u_1", "reference", "signup", su.Visit, "signup", su.Visit
	if err := r.setMatch(ctx, "shop", p); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.getPayment(ctx, "shop", "re_1"); got == nil || got.Amount != -900 || got.Parent != "ch_1" || got.UserID != "u_1" || got.Last.Source != "Reddit" {
		t.Fatalf("refund %+v", got)
	}
	if got := said(t, st, "shop", `SELECT count(*) FROM people.touches`); got != `{"count":1}` {
		t.Fatalf("touches %s", got)
	}
	// Another project sees none of it.
	if got, _ := r.payments(ctx, "blog", payQuery{Refunds: true}); len(got) != 0 {
		t.Fatalf("blog has %d payments", len(got))
	}
}

// Writing a batch again, after an answer that got lost, changes nothing.
func TestABatchWrittenTwiceCountsOnce(t *testing.T) {
	onlyPostgres(t)
	st, _ := openTestStore(t, "")
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Minute)
	evs := []Event{{TS: at, Project: "shop", App: "web", Kind: "pageview", Name: "pageview", Path: "/\x00a", Visitor: 1, Session: 1, Person: "ann"},
		{TS: at.Add(time.Second), Project: "shop", App: "web", Kind: "event", Name: "Buy", Path: "/", Visitor: 1, Session: 1, Props: `{"plan":"pro\u0000"}`},
		{TS: at, Project: "blog", App: "web", Kind: "pageview", Name: "pageview", Path: "/", Visitor: 1, Session: 1}}
	for range 2 {
		if err := st.Insert(ctx, evs); err != nil {
			t.Fatal(err)
		}
	}
	q := Query{Project: "shop", From: at.Add(-time.Hour), To: at.Add(time.Hour)}
	if v, pv, ev, err := st.Counts(ctx, q); err != nil || v != 1 || pv != 1 || ev != 1 {
		t.Fatalf("%d visitors, %d pages, %d events: %v", v, pv, ev, err)
	}
	if e, _ := st.CustomEvents(ctx, q, 10); len(e) != 1 || !slices.Equal(e[0].Props["plan"], []PropCount{{Value: "pro", Count: 1}}) {
		t.Fatalf("%+v", e)
	}
	if p, _ := st.People(ctx, "shop"); len(p) != 1 || p[0].Person != "ann" {
		t.Fatalf("people %+v", p)
	}
}
