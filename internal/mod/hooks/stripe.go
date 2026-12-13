package hooks

// Routing a shared Stripe source's events. One Stripe account (one webhook
// endpoint) can serve many apps when each app tags what it creates with
// metadata.app. Not every event carries the tag itself (a charge does not
// carry its Checkout Session's metadata, a renewal invoice does not carry
// the subscription's), so the resolver follows the event's object to the
// object that does, with the source's Stripe API key:
//
//  1. checkout.session.*           the session's metadata (then its PaymentIntent or subscription)
//  2. payment_intent.*             its metadata
//  3. charge.*, charge.dispute.*   the PaymentIntent's metadata, then its invoice's subscription
//  4. refund.*                     its PaymentIntent (or its charge's)
//  5. customer.subscription.*      the subscription's metadata
//  6. invoice.*, invoice_payment.* invoice.parent.subscription_details.metadata, then the subscription
//  7. product.*, price.*           their metadata (a price: its own, then its product's)
//  8. any event                    data.object.metadata.app
//  9. a project's products list    a product or price id the event names
//
// Anything else is unrouted. What an object was found to be tagged with is
// cached (stripe_keys), so the next charge of a PaymentIntent or invoice of
// a subscription costs no lookups.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// metadataKey is the metadata field apps tag Stripe objects with.
const metadataKey = "app"

// resolver finds one event's routing key.
type resolver struct {
	c        *stripeapi.Client // nil: the source has no API key, only the event itself is read
	st       *store
	source   string
	products map[string]bool // product and price ids seen on the way
	notes    []string        // lookups that were refused or skipped
}

type obj = map[string]any

func newResolver(c *stripeapi.Client, st *store, source string) *resolver {
	return &resolver{c: c, st: st, source: source, products: map[string]bool{}}
}

// resolve gives the event's metadata.app and where it was found. err is
// only for a lookup worth trying again (Stripe unreachable, a 5xx, a 429).
func (r *resolver) resolve(ctx context.Context, body []byte) (key, via string, err error) {
	var ev struct {
		Type string `json:"type"`
		Data struct {
			Object obj `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &ev); err != nil || ev.Data.Object == nil {
		return "", "", nil
	}
	o := ev.Data.Object
	r.collect(o)
	if k := metaApp(o); k != "" {
		return k, "metadata", nil
	}
	t := ev.Type
	switch {
	case strings.HasPrefix(t, "checkout.session."):
		if k, v, err := r.follow(ctx, "payment_intent", idOf(o["payment_intent"]), r.paymentIntent); k != "" || err != nil {
			return k, v, err
		}
		if k, v, err := r.follow(ctx, "subscription", idOf(o["subscription"]), r.subscription); k != "" || err != nil {
			return k, v, err
		}
		if len(r.products) == 0 {
			return "", "", r.sessionLines(ctx, idOf(o["id"]))
		}
	case strings.HasPrefix(t, "payment_intent."):
		return r.invoiceOfPI(ctx, o)
	case strings.HasPrefix(t, "charge.dispute."), strings.HasPrefix(t, "refund."), strings.HasPrefix(t, "charge."):
		if pi := idOf(o["payment_intent"]); pi != "" {
			return r.follow(ctx, "payment_intent", pi, r.paymentIntent)
		}
		if ch := idOf(o["charge"]); ch != "" {
			return r.follow(ctx, "charge", ch, r.charge)
		}
	case strings.HasPrefix(t, "invoice_payment."):
		return r.follow(ctx, "invoice", idOf(o["invoice"]), r.invoice)
	case strings.HasPrefix(t, "invoice."):
		return r.invoiceKey(ctx, o)
	case strings.HasPrefix(t, "price."):
		return r.follow(ctx, "product", idOf(o["product"]), r.product)
	}
	return "", "", nil
}

// follow resolves the object with id (cached, else fetched with get).
func (r *resolver) follow(ctx context.Context, kind, id string, get func(context.Context, string) (string, string, error)) (string, string, error) {
	if id == "" {
		return "", "", nil
	}
	if k, via, ok := r.st.cachedKey(ctx, r.source, id); ok {
		return k, via, nil
	}
	k, via, err := get(ctx, id)
	if err != nil {
		return "", "", err
	}
	r.st.cacheKey(ctx, r.source, id, k, via)
	return k, via, nil
}

// fetch gets an object. A refusal (a 4xx: the key lacks a permission, the
// object is gone) is noted and gives nil; other failures are returned.
func (r *resolver) fetch(ctx context.Context, path string, q url.Values) (obj, error) {
	if r.c == nil {
		r.note("the source has no Stripe API key, so only the event itself was read")
		return nil, nil
	}
	var o obj
	err := r.c.Do(ctx, http.MethodGet, path, q, &o)
	var se *stripeapi.Error
	if errors.As(err, &se) && se.Status >= 400 && se.Status < 500 && se.Status != http.StatusTooManyRequests {
		r.note("GET " + path + ": " + se.Error())
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.collect(o)
	return o, nil
}

func (r *resolver) note(s string) {
	for _, n := range r.notes {
		if n == s {
			return
		}
	}
	r.notes = append(r.notes, s)
}

func (r *resolver) paymentIntent(ctx context.Context, id string) (string, string, error) {
	o, err := r.fetch(ctx, "/v1/payment_intents/"+url.PathEscape(id), nil)
	if o == nil || err != nil {
		return "", "", err
	}
	if k := metaApp(o); k != "" {
		return k, "payment_intent", nil
	}
	return r.invoiceOfPI(ctx, o)
}

// invoiceOfPI finds a PaymentIntent's invoice (it pays one: a subscription's)
// by its order reference, then through the invoice payments that name it,
// and resolves that.
func (r *resolver) invoiceOfPI(ctx context.Context, pi obj) (string, string, error) {
	if in := idOf(pi["invoice"]); in != "" { // older API versions name it
		return r.follow(ctx, "invoice", in, r.invoice)
	}
	id := idOf(pi["id"])
	if id == "" || r.c == nil {
		return "", "", nil
	}
	// Until the invoice is paid no invoice payment names the PaymentIntent
	// (a card that needs 3D Secure): Stripe puts the invoice's id in the
	// PaymentIntent's order reference from the start.
	pd, _ := pi["payment_details"].(obj)
	if ref, _ := pd["order_reference"].(string); strings.HasPrefix(ref, "in_") {
		if k, v, err := r.follow(ctx, "invoice", ref, r.invoice); k != "" || err != nil {
			return k, v, err
		}
	}
	list, err := r.fetch(ctx, "/v1/invoice_payments", url.Values{"payment[type]": {"payment_intent"}, "payment[payment_intent]": {id}, "limit": {"1"}})
	if list == nil || err != nil {
		return "", "", err
	}
	data, _ := list["data"].([]any)
	if len(data) == 0 {
		return "", "", nil
	}
	ip, _ := data[0].(obj)
	return r.follow(ctx, "invoice", idOf(ip["invoice"]), r.invoice)
}

func (r *resolver) charge(ctx context.Context, id string) (string, string, error) {
	o, err := r.fetch(ctx, "/v1/charges/"+url.PathEscape(id), nil)
	if o == nil || err != nil {
		return "", "", err
	}
	if k := metaApp(o); k != "" {
		return k, "charge", nil
	}
	return r.follow(ctx, "payment_intent", idOf(o["payment_intent"]), r.paymentIntent)
}

func (r *resolver) invoice(ctx context.Context, id string) (string, string, error) {
	o, err := r.fetch(ctx, "/v1/invoices/"+url.PathEscape(id), nil)
	if o == nil || err != nil {
		return "", "", err
	}
	return r.invoiceKey(ctx, o)
}

// invoiceKey reads an invoice's subscription tag: the copy of the
// subscription's metadata on the invoice, its own metadata, then the
// subscription itself.
func (r *resolver) invoiceKey(ctx context.Context, in obj) (string, string, error) {
	parent, _ := in["parent"].(obj)
	sd, _ := parent["subscription_details"].(obj)
	if k := metaApp(sd); k != "" {
		return k, "invoice.subscription_details", nil
	}
	if k := metaApp(in); k != "" {
		return k, "invoice", nil
	}
	sub := idOf(sd["subscription"])
	if sub == "" {
		sub = idOf(in["subscription"]) // older API versions
	}
	return r.follow(ctx, "subscription", sub, r.subscription)
}

func (r *resolver) subscription(ctx context.Context, id string) (string, string, error) {
	o, err := r.fetch(ctx, "/v1/subscriptions/"+url.PathEscape(id), nil)
	if o == nil || err != nil {
		return "", "", err
	}
	if k := metaApp(o); k != "" {
		return k, "subscription", nil
	}
	return "", "", nil
}

func (r *resolver) product(ctx context.Context, id string) (string, string, error) {
	o, err := r.fetch(ctx, "/v1/products/"+url.PathEscape(id), nil)
	if o == nil || err != nil {
		return "", "", err
	}
	if k := metaApp(o); k != "" {
		return k, "product", nil
	}
	return "", "", nil
}

// sessionLines reads a Checkout Session's line items for their products.
func (r *resolver) sessionLines(ctx context.Context, id string) error {
	if id == "" || r.c == nil {
		return nil
	}
	_, err := r.fetch(ctx, "/v1/checkout/sessions/"+url.PathEscape(id)+"/line_items", url.Values{"limit": {"100"}})
	return err
}

// collect notes the product and price ids an object names (a price, a
// subscription's items, an invoice's or a session's lines).
func (r *resolver) collect(v any) {
	switch x := v.(type) {
	case obj:
		for k, val := range x {
			if k == "metadata" {
				continue
			}
			if s, ok := val.(string); ok && (k == "id" || k == "price" || k == "product") && (strings.HasPrefix(s, "prod_") || strings.HasPrefix(s, "price_")) {
				r.products[s] = true
				continue
			}
			r.collect(val)
		}
	case []any:
		for _, val := range x {
			r.collect(val)
		}
	}
}

// productIDs are the product and price ids seen, sorted.
func (r *resolver) productIDs() []string {
	out := make([]string, 0, len(r.products))
	for id := range r.products {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func metaApp(o obj) string {
	md, _ := o["metadata"].(obj)
	s, _ := md[metadataKey].(string)
	return strings.TrimSpace(s)
}

// idOf reads an expandable field: an id, or an expanded object's id.
func idOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case obj:
		s, _ := x["id"].(string)
		return s
	}
	return ""
}
