package payments

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

type obj = map[string]any

// fakeStripe is as much of Stripe as selling needs. A key names its account:
// rk_live_<acct>..., and objects are seen by their own account and mode only.
type fakeStripe struct {
	t    *testing.T
	mu   sync.Mutex
	n    int
	at   func() time.Time
	objs map[string]obj    // id -> object, with "_of": the account and mode
	once map[string]string // idempotency key -> id
	form map[string]url.Values
	down bool
	deny string // a path prefix the key may not write
	mute bool   // the key may not read its account

	noConsent bool // may not ask buyers whether they want emails
}

func newFakeStripe(t *testing.T, at func() time.Time) *fakeStripe {
	f := &fakeStripe{t: t, at: at, objs: map[string]obj{}, once: map[string]string{}, form: map[string]url.Values{}}
	srv := httptest.NewServer(f)
	old := stripeapi.Base
	stripeapi.Base = srv.URL
	t.Cleanup(func() { srv.Close(); stripeapi.Base = old })
	return f
}

func (f *fakeStripe) put(of, prefix string, o obj) obj {
	if o["id"] == nil {
		f.n++
		o["id"] = fmt.Sprintf("%s_%04d", prefix, f.n)
	}
	o["_of"], o["_kind"], o["_n"] = of, prefix, f.n
	o["livemode"] = strings.Contains(of, "_live_")
	if o["created"] == nil {
		o["created"] = f.at().Unix()
	}
	f.objs[o["id"].(string)] = o
	return o
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(obj{"error": obj{"code": code, "message": msg, "type": "invalid_request_error"}})
}

func (f *fakeStripe) list(of, kind string, ok func(obj) bool) obj {
	data := []obj{}
	for i := f.n; i >= 0; i-- {
		for _, o := range f.objs {
			if o["_n"] == i && o["_kind"] == kind && o["_of"] == of && ok(o) {
				data = append(data, o)
			}
		}
	}
	return obj{"object": "list", "data": data, "has_more": false}
}

func meta(q url.Values, prefix string) obj {
	out := obj{}
	for k := range q {
		if rest, ok := strings.CutPrefix(k, prefix+"["); ok {
			out[strings.TrimSuffix(rest, "]")] = q.Get(k)
		}
	}
	return out
}

func num(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		fail(w, 503, "", "down")
		return
	}
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	of := key[:min(len(key), 11)] // rk_live_aaa
	_ = r.ParseForm()
	q, path := r.Form, strings.TrimPrefix(r.URL.Path, "/v1/")
	if r.Method != "GET" && f.deny != "" && strings.HasPrefix(path, f.deny) {
		fail(w, 403, "", "The provided key does not have the required permissions")
		return
	}
	if r.Method == "POST" && (path == "products" && q.Get("name") == "" || path == "prices" && q.Get("currency") == "" || path == "billing_portal/configurations" && len(q) == 0) {
		fail(w, 400, "parameter_missing", "Missing required param")
		return
	}
	send := func(o any) { _ = json.NewEncoder(w).Encode(o) }
	parts := strings.Split(path, "/")
	get := func(id string) obj {
		o := f.objs[id]
		if o == nil || o["_of"] != of {
			fail(w, 404, "resource_missing", "No such object: "+id)
			return nil
		}
		return o
	}
	idem := r.Header.Get("Idempotency-Key")
	if id := f.once[of+idem]; idem != "" && id != "" {
		send(f.objs[id])
		return
	}
	made := func(o obj) {
		f.form[o["id"].(string)] = q
		if idem != "" {
			f.once[of+idem] = o["id"].(string)
		}
		send(o)
	}
	switch {
	case path == "account" && f.mute:
		fail(w, 403, "", "The provided key does not have the required permissions")
	case path == "account":
		send(obj{"id": "acct_" + of[len(of)-3:]})
	case path == "events":
		send(f.list(of, "evt", func(obj) bool { return true }))
	case path == "webhook_endpoints" && r.Method == "GET":
		send(f.list(of, "we", func(obj) bool { return true }))
	case path == "webhook_endpoints":
		o := f.put(of, "we", obj{"url": q.Get("url"), "status": "enabled", "enabled_events": q["enabled_events[]"], "secret": "whsec_" + of})
		made(o)
	case parts[0] == "webhook_endpoints" && r.Method == "DELETE":
		delete(f.objs, parts[1])
		send(obj{"deleted": true})
	case parts[0] == "products" && len(parts) == 2:
		if o := get(parts[1]); o != nil {
			o["name"] = q.Get("name")
			send(o)
		}
	case path == "products":
		if q.Get("description") == "" && q.Has("description") {
			fail(w, 400, "parameter_invalid_empty", "You passed an empty string for 'description'")
			return
		}
		f.n++
		made(f.put(of, "prod", obj{"id": q.Get("id"), "name": q.Get("name"), "metadata": meta(q, "metadata")}))
	case path == "prices" && r.Method == "GET":
		send(f.list(of, "price", func(o obj) bool { return o["lookup_key"] == q.Get("lookup_keys[]") }))
	case path == "prices":
		o := obj{"active": true, "currency": q.Get("currency"), "unit_amount": num(q.Get("unit_amount")), "product": q.Get("product"), "lookup_key": q.Get("lookup_key")}
		if q.Has("recurring[interval]") {
			o["recurring"] = obj{"interval": q.Get("recurring[interval]"), "interval_count": num(q.Get("recurring[interval_count]"))}
		}
		made(f.put(of, "price", o))
	case path == "checkout/sessions" && f.noConsent && q.Has("consent_collection[promotions]"):
		fail(w, 400, "parameter_invalid", "promotions is not available in your country")
	case path == "checkout/sessions":
		total, cur := num(q.Get("line_items[0][price_data][unit_amount]")), q.Get("line_items[0][price_data][currency]")
		if id := q.Get("line_items[0][price]"); id != "" {
			p := get(id)
			if p == nil {
				return
			}
			total, cur = p["unit_amount"].(int64), p["currency"].(string)
		}
		total *= num(q.Get("line_items[0][quantity]"))
		o := f.put(of, "cs", obj{"mode": q.Get("mode"), "status": "open", "payment_status": "unpaid", "amount_total": total, "currency": cur, "client_reference_id": q.Get("client_reference_id"),
			"metadata": meta(q, "metadata"), "expires_at": f.at().Add(24 * time.Hour).Unix()})
		if c := q.Get("customer"); c != "" {
			o["customer"] = c
		}
		o["url"] = "https://checkout.stripe.test/" + o["id"].(string)
		made(o)
	case parts[0] == "checkout":
		if o := get(parts[2]); o != nil {
			send(f.full(o))
		}
	case path == "billing_portal/configurations":
		made(f.put(of, "bpc", obj{}))
	case path == "billing_portal/sessions":
		if get(q.Get("customer")) != nil && get(q.Get("configuration")) != nil {
			made(f.put(of, "bps", obj{"url": "https://billing.stripe.test/" + q.Get("customer")}))
		}
	case parts[0] == "payment_intents", parts[0] == "subscriptions" && r.Method == "GET", parts[0] == "customers", parts[0] == "prices", parts[0] == "charges" && len(parts) == 2:
		if o := get(parts[1]); o != nil {
			send(f.full(o))
		}
	case parts[0] == "subscriptions":
		if o := get(parts[1]); o != nil {
			o["status"] = "canceled"
			send(o)
		}
	case path == "charges":
		send(f.list(of, "ch", func(o obj) bool { return o["customer"] == q.Get("customer") }))
	case path == "invoices":
		send(f.list(of, "in", func(o obj) bool { return o["subscription"] == q.Get("subscription") }))
	case path == "disputes":
		send(f.list(of, "dp", func(o obj) bool { return o["charge"] == q.Get("charge") }))
	case path == "refunds":
		pi := get(q.Get("payment_intent"))
		if pi == nil {
			return
		}
		ch := f.objs[pi["latest_charge"].(string)]
		left := ch["amount"].(int64) - ch["amount_refunded"].(int64)
		amount := left
		if q.Has("amount") {
			amount = num(q.Get("amount"))
		}
		if amount > left || left == 0 {
			fail(w, 400, "charge_already_refunded", "Charge has already been refunded.")
			return
		}
		ch["amount_refunded"] = ch["amount_refunded"].(int64) + amount
		made(f.put(of, "re", obj{"amount": amount, "charge": ch["id"], "payment_intent": pi["id"]}))
	default:
		f.t.Errorf("fake Stripe: %s %s", r.Method, r.URL.Path)
		fail(w, 404, "", "no such path")
	}
}

// full is an object with what it names put in, as expand does.
func (f *fakeStripe) full(o obj) obj {
	out := obj{}
	for k, v := range o {
		out[k] = v
	}
	for _, k := range []string{"payment_intent", "latest_charge", "subscription"} {
		if id, ok := out[k].(string); ok && o["_kind"] != "ch" && f.objs[id] != nil {
			out[k] = f.full(f.objs[id])
		}
	}
	return out
}

// pay is a buyer paying a checkout. how: "" by card, "bank" for a payment
// that is still clearing, "free" for a code that takes all of it off.
func (f *fakeStripe) pay(session, email, how string) obj {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.objs[session]
	of := s["_of"].(string)
	s["status"], s["customer_details"] = "complete", obj{"email": email}
	if s["customer"] == nil {
		s["customer"] = f.put(of, "cus", obj{"email": email})["id"]
	}
	if how == "free" {
		s["payment_status"], s["amount_total"] = "no_payment_required", int64(0)
		return s
	}
	q := f.form[session]
	ch := f.put(of, "ch", obj{"paid": how == "", "amount": s["amount_total"], "amount_refunded": int64(0), "disputed": false, "customer": s["customer"], "billing_details": obj{"email": email}})
	pi := f.put(of, "pi", obj{"status": "succeeded", "amount_received": s["amount_total"], "currency": s["currency"], "customer": s["customer"], "latest_charge": ch["id"], "metadata": meta(q, "payment_intent_data[metadata]")})
	ch["payment_intent"] = pi["id"]
	s["payment_status"] = "paid"
	if how == "bank" {
		pi["status"], s["payment_status"] = "processing", "unpaid"
	}
	if s["mode"] == "subscription" {
		p := f.objs[q.Get("line_items[0][price]")]
		status := "active"
		if q.Has("subscription_data[trial_period_days]") {
			status = "trialing"
			s["amount_total"], s["payment_status"] = int64(0), "no_payment_required"
			delete(f.objs, ch["id"].(string))
		}
		sub := f.put(of, "sub", obj{"status": status, "customer": s["customer"], "cancel_at": nil, "cancel_at_period_end": false, "metadata": meta(q, "subscription_data[metadata]"),
			"items": obj{"data": []any{obj{"current_period_end": f.at().AddDate(0, 1, 0).Unix(), "quantity": num(q.Get("line_items[0][quantity]")), "price": p}}}})
		s["subscription"] = sub["id"]
		f.invoice(of, sub["id"], pi["id"])
	} else {
		s["payment_intent"] = pi["id"]
	}
	return s
}

// invoice says that a payment was for a subscription.
func (f *fakeStripe) invoice(of string, sub, intent any) {
	f.put(of, "in", obj{"subscription": sub, "payments": obj{"data": []any{obj{"payment": obj{"payment_intent": intent}}}}})
}

func (f *fakeStripe) set(id string, kv ...any) obj {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := f.objs[id]
	for i := 0; i < len(kv); i += 2 {
		o[kv[i].(string)] = kv[i+1]
	}
	return o
}

func (f *fakeStripe) str(id, k string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, _ := f.objs[id][k].(string)
	return s
}

func (f *fakeStripe) add(of, kind string, o obj) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.put(of, kind, o)["id"].(string)
}

func (f *fakeStripe) count(kind string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.objs {
		if o["_kind"] == kind {
			n++
		}
	}
	return n
}
