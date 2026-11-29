package analytics

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// A connection from before hooks (its own key and webhook endpoint) moves
// to the project's Stripe hook on connect: the endpoint goes, the revenue
// imported and the product choice stay. Stripe still posting to the old
// receiver is told it moved.
func TestStripeLegacyConnection(t *testing.T) {
	h := newRevHarness(t)
	ctx := context.Background()
	applyManifest(t, h.db, `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{"attribution":{}}}}`)
	key := "rk_" + "test_" + "fake0000000000000000000005678"
	f := newFakeStripe(t, key)
	f.put(stCh("ch_1", 2000, "usd", "", "", days(3), "txn_1", nil), stBT("txn_1", 2000, "usd"))
	if c := h.call("POST", "/v1/analytics/stripe", map[string]string{"project": "shop"}, nil); c != 200 {
		t.Fatalf("connect %d", c)
	}
	// Make it look like one made before hooks.
	sealed, _ := h.p.Secrets.Seal([]byte(key))
	f.endpoints["we_old"] = map[string]any{"id": "we_old", "url": "https://shop.box.test/_tiffin/stripe"}
	if err := h.m.updateStripeConn(ctx, "shop", func(c *stripeConn) bool {
		c.Source, c.Key, c.KeyHint, c.EndpointID, c.Secret, c.URL, c.Products = "", sealed, "rk_test_…5678", "we_old", sealed, "https://shop.box.test/_tiffin/stripe", []string{"prod_x"}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	var st StripeStatus
	h.call("GET", "/v1/analytics/stripe?project=shop", nil, &st)
	if len(st.Warnings) != 1 || !strings.Contains(st.Warnings[0], "predates hooks") {
		t.Fatalf("legacy status %+v", st)
	}
	delete(f.objects, "ch_1") // the import does not bring it back: it is kept
	if c := h.call("POST", "/v1/analytics/stripe", map[string]string{"project": "shop"}, &st); c != 200 || len(st.Warnings) != 0 || st.Source != "pay" {
		t.Fatalf("reconnect %d %+v", c, st)
	}
	if len(f.endpoints) != 0 {
		t.Fatal("the old webhook endpoint was not deleted")
	}
	c, _ := h.m.stripeConn(ctx, "shop")
	if c.legacy() || c.Source != "pay" || len(c.Products) != 1 {
		t.Fatalf("after reconnect %+v", c)
	}
	if p, _ := h.m.attr.getPayment(ctx, "shop", "ch_1"); p == nil {
		t.Fatal("revenue imported before hooks was lost")
	}
	res, err := http.Post(h.coll.URL+stripePath, "application/json", strings.NewReader(`{"id":"evt_1"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusGone {
		t.Fatalf("old receiver: %d", res.StatusCode)
	}
}

// End to end: Stripe posts to the project's own source, the hooks module
// verifies, stores and routes the event, and revenue records the payment.
func TestRevenueFromHooks(t *testing.T) {
	h := newRevHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	applyManifest(t, h.db, `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{"attribution":{}}},"hooks":{"stripe":{"verify":"stripe"}}}`)
	key := "rk_" + "test_" + "fake0000000000000000000004321"
	f := newFakeStripe(t, key)
	stripeKeyOf, hasStripe, stripeOwns = hooks.StripeKey, hooks.HasStripe, hooks.Owns
	for _, x := range platform.Modules() {
		if x.Name() == "hooks" {
			if err := x.(platform.Starter).Start(ctx, h.p); err != nil {
				t.Fatal(err)
			}
		}
	}
	h.call("PUT", "/v1/hooks/sources/shop.stripe/secret", map[string]string{"value": "whsec_shop"}, nil)
	if c := h.call("PUT", "/v1/hooks/sources/shop.stripe/key", map[string]string{"value": key}, nil); c != 200 {
		t.Fatalf("set key %d", c)
	}
	var st StripeStatus
	if c := h.call("POST", "/v1/analytics/stripe", map[string]string{"project": "shop"}, &st); c != 200 || st.Source != "shop.stripe" || st.Backfill.State != "done" {
		t.Fatalf("connect %d %+v", c, st)
	}

	f.put(stCh("ch_9", 4200, "usd", "", "pi_9", time.Now(), "txn_9", nil), stBT("txn_9", 4200, "usd"))
	body := event("evt_9", "checkout.session.completed", stSessionObj("cs_9", "payment", "pi_9", "", "", "u_alice", time.Now()), time.Now())
	mac := hmac.New(sha256.New, []byte("whsec_shop"))
	now := time.Now()
	fmt.Fprintf(mac, "%d.%s", now.Unix(), body)
	in := httptest.NewServer(hooks.Handler())
	t.Cleanup(in.Close)
	req, _ := http.NewRequest("POST", in.URL+hooks.IngressPath+"shop.stripe", strings.NewReader(string(body)))
	req.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", now.Unix(), hex.EncodeToString(mac.Sum(nil))))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("hooks ingress: %d", res.StatusCode)
	}
	// The payment is stored first and matched to its account a moment later.
	deadline := time.Now().Add(10 * time.Second)
	for {
		p, _ := h.m.attr.getPayment(ctx, "shop", "ch_9")
		if p != nil && p.UserID != "" {
			if p.AccountAmount != 4200 || p.Checkout != "cs_9" || p.UserID != "u_alice" {
				t.Fatalf("payment %+v", p)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the routed event was not recorded as matched revenue: %+v", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
