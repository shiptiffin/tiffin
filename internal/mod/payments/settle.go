package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// watchPaid is how long a one-time sale is compared with Stripe every day
// after it was paid. Events tell of refunds and disputes too; this is for the
// ones that never came.
const watchPaid = 90 * 24 * time.Hour

// Notice is what the site's notify path is told.
type Notice struct {
	ID       string     `json:"id" doc:"The same for every delivery of this notice: act on it once"`
	Event    string     `json:"event" enum:"paid,changed,ended" doc:"paid: a sale. changed: something about it did (a refund, a plan, a cancellation), and it is open. ended: what it opened is closed"`
	Reason   string     `json:"reason,omitempty" enum:",refund,dispute,cancel,payment,plan,renewal,time,hand" doc:"time: a pass ran out"`
	Order    string     `json:"order"`
	Version  int        `json:"version" doc:"Goes up with every notice about the order: ignore one that is lower than the last"`
	Offer    string     `json:"offer"`
	Gives    []string   `json:"gives"`
	For      string     `json:"for,omitempty"`
	Email    string     `json:"email,omitempty"`
	Ref      string     `json:"ref,omitempty"`
	Quantity int64      `json:"quantity"`
	Total    int64      `json:"total"`
	Refunded int64      `json:"refunded"`
	Currency string     `json:"currency,omitempty"`
	Live     bool       `json:"live"`
	Until    *time.Time `json:"until,omitempty"`
	Open     bool       `json:"open"`
	At       time.Time  `json:"at"`
}

// What settle reads of Stripe's objects.
type (
	stripeSession struct {
		ID            string            `json:"id"`
		Mode          string            `json:"mode"`
		Livemode      bool              `json:"livemode"`
		Status        string            `json:"status"`
		PaymentStatus string            `json:"payment_status"`
		AmountTotal   int64             `json:"amount_total"`
		Currency      string            `json:"currency"`
		Reference     string            `json:"client_reference_id"`
		Metadata      map[string]string `json:"metadata"`
		Customer      string            `json:"customer"`
		CustomerInfo  *struct {
			Email string `json:"email"`
		} `json:"customer_details"`
		Intent       *stripeIntent `json:"payment_intent"`
		Subscription *stripeSub    `json:"subscription"`
		Consent      *struct {
			Promotions string `json:"promotions"`
		} `json:"consent"`
	}
	stripeIntent struct {
		ID       string        `json:"id"`
		Status   string        `json:"status"`
		Amount   int64         `json:"amount_received"`
		Currency string        `json:"currency"`
		Livemode bool          `json:"livemode"`
		Customer string        `json:"customer"`
		Email    string        `json:"receipt_email"`
		Charge   *stripeCharge `json:"latest_charge"`
		LastFail *struct {
			Message string `json:"message"`
		} `json:"last_payment_error"`
	}
	stripeCharge struct {
		ID       string `json:"id"`
		Paid     bool   `json:"paid"`
		Created  int64  `json:"created"`
		Amount   int64  `json:"amount"`
		Refunded int64  `json:"amount_refunded"`
		Disputed bool   `json:"disputed"`
		Intent   string `json:"payment_intent"`
		Billing  struct {
			Email string `json:"email"`
		} `json:"billing_details"`
	}
	stripeSub struct {
		ID       string            `json:"id"`
		Status   string            `json:"status"`
		Livemode bool              `json:"livemode"`
		Customer string            `json:"customer"`
		Created  int64             `json:"created"`
		CancelAt *int64            `json:"cancel_at"`
		AtEnd    bool              `json:"cancel_at_period_end"`
		Metadata map[string]string `json:"metadata"`
		Items    struct {
			Data []struct {
				End      int64       `json:"current_period_end"`
				Quantity int64       `json:"quantity"`
				Price    stripePrice `json:"price"`
			} `json:"data"`
		} `json:"items"`
	}
)

func (s *stripeSub) end() int64 {
	var end int64
	for _, i := range s.Items.Data {
		end = max(end, i.End)
	}
	return end
}

// facts is what Stripe says of an order now.
type facts struct {
	status   string // open, clearing, expired, paid
	lapsed   bool   // the checkout ran out, rather than a payment failed
	remind   bool
	at       time.Time
	total    int64
	currency string
	email    string
	customer string
	intent   string
	refunded int64
	dispute  string
	sub      *stripeSub
	plan     *plan // what the subscription is for now, when that is another offer
}

type plan struct {
	offer, name string
	gives       []string
}

func asStripe(err error, se **stripeapi.Error) bool { return errors.As(err, se) }

func unix(n int64) *time.Time {
	if n == 0 {
		return nil
	}
	t := time.Unix(n, 0).UTC()
	return &t
}

// ask reads everything about an order from the account it was sold through.
func (m *Module) ask(ctx context.Context, project string, o *Order) (*facts, error) {
	a, err := hooks.Account(ctx, o.Account)
	if err != nil {
		return nil, fmt.Errorf("the Stripe account %q: %w", o.Account, err)
	}
	if a.Live != o.Live {
		return nil, fmt.Errorf("the Stripe account %q changed between test and live", o.Account)
	}
	c, f := stripeapi.New(a.Key), &facts{status: "open", currency: o.Currency, customer: o.Customer, intent: o.Intent}
	var pi *stripeIntent
	if o.session != "" {
		var s stripeSession
		if err := c.Do(ctx, http.MethodGet, "/v1/checkout/sessions/"+url.PathEscape(o.session), url.Values{"expand[]": {"payment_intent.latest_charge", "subscription"}}, &s); err != nil {
			return nil, err
		}
		if s.Livemode != o.Live || o.terms != "" && s.Reference != o.ID { // no terms: brought in from elsewhere
			return nil, fmt.Errorf("checkout %s is not this order's", o.session)
		}
		f.total, f.currency = s.AmountTotal, s.Currency
		if s.Customer != "" {
			f.customer = s.Customer
		}
		if s.CustomerInfo != nil {
			f.email = s.CustomerInfo.Email
		}
		pi, f.sub, f.remind = s.Intent, s.Subscription, s.Consent != nil && s.Consent.Promotions == "opt_in"
		switch {
		case s.Status == "expired":
			f.status, f.lapsed = "expired", true
		case s.Status == "complete" && s.PaymentStatus != "unpaid":
			f.status = "paid" // also a free trial or a code for all of it: no_payment_required
		case s.Status == "complete":
			f.status = "clearing"
			if pi != nil && (pi.Status == "requires_payment_method" || pi.Status == "canceled") {
				f.status = "expired" // the bank payment did not clear
			}
		}
	} else if o.Intent != "" {
		pi = &stripeIntent{}
		if err := c.Do(ctx, http.MethodGet, "/v1/payment_intents/"+url.PathEscape(o.Intent), url.Values{"expand[]": {"latest_charge"}}, pi); err != nil {
			return nil, err
		}
		if pi.Livemode != o.Live {
			return nil, fmt.Errorf("payment %s is of the other mode", o.Intent)
		}
		f.total, f.currency, f.email = pi.Amount, pi.Currency, pi.Email
		if pi.Status == "succeeded" {
			f.status = "paid"
		}
		if pi.Customer != "" {
			f.customer = pi.Customer
		}
	}
	if f.sub == nil && o.Subscription != "" {
		f.sub = &stripeSub{}
		if err := c.Do(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(o.Subscription), nil, f.sub); err != nil {
			return nil, err
		}
		if f.sub.Livemode != o.Live {
			return nil, fmt.Errorf("subscription %s is of the other mode", o.Subscription)
		}
		if f.sub.Status != "incomplete" && f.sub.Status != "incomplete_expired" {
			f.status = "paid"
		}
	}
	if f.sub != nil {
		if f.sub.Customer != "" {
			f.customer = f.sub.Customer
		}
		f.at = time.Unix(f.sub.Created, 0).UTC()
		if l := f.sub.Items.Data; len(l) > 0 && l[0].Price.ID != o.Price {
			f.plan = m.offerOf(ctx, project, a, l[0].Price.ID)
		}
		if err := subCharges(ctx, c, f); err != nil {
			return nil, err
		}
	} else if pi != nil {
		f.intent = pi.ID
		if ch := pi.Charge; ch != nil {
			f.refunded = ch.Refunded
			if ch.Paid {
				f.at = time.Unix(ch.Created, 0).UTC()
			}
			if f.email == "" {
				f.email = ch.Billing.Email
			}
			if ch.Disputed {
				if f.dispute, err = disputeOf(ctx, c, ch.ID); err != nil {
					return nil, err
				}
			}
		}
	}
	if f.email == "" && f.customer != "" && o.Email == "" {
		var cu struct {
			Email string `json:"email"`
		}
		if err := c.Do(ctx, http.MethodGet, "/v1/customers/"+url.PathEscape(f.customer), nil, &cu); err == nil {
			f.email = cu.Email
		}
	}
	return f, nil
}

// offerOf is the offer sold at a price now.
func (m *Module) offerOf(ctx context.Context, project string, a hooks.StripeAccount, price string) *plan {
	s, err := m.spec(ctx, project)
	if err != nil || s == nil {
		return nil
	}
	st, err := m.catalogState(ctx, project, a)
	if err != nil {
		return nil
	}
	for key, it := range st.Items {
		if o, ok := s.Offers[key]; ok && it.Price == price {
			return &plan{key, offerName(key, o), offerGives(key, o)}
		}
	}
	return nil
}

// charges goes through the paid charges of a subscription, the newest first.
// A charge doesn't say what it was for: the subscription's invoices do.
func charges(ctx context.Context, c *stripeapi.Client, sub, customer string, since time.Time, fn func(stripeCharge) error) error {
	if customer == "" {
		return nil
	}
	paid := map[string]bool{}
	err := c.List(ctx, "/v1/invoices", url.Values{"subscription": {sub}, "expand[]": {"data.payments"}}, func(raw json.RawMessage) error {
		var in struct {
			Payments struct {
				Data []struct {
					Payment struct {
						Intent string `json:"payment_intent"`
					} `json:"payment"`
				} `json:"data"`
			} `json:"payments"`
		}
		err := json.Unmarshal(raw, &in)
		for _, p := range in.Payments.Data {
			paid[p.Payment.Intent] = true
		}
		return err
	})
	if err != nil {
		return err
	}
	return c.List(ctx, "/v1/charges", url.Values{"customer": {customer}, "created[gte]": {fmt.Sprint(since.Add(-time.Hour).Unix())}}, func(raw json.RawMessage) error {
		var ch stripeCharge
		if err := json.Unmarshal(raw, &ch); err != nil {
			return err
		}
		if !ch.Paid || ch.Intent == "" || !paid[ch.Intent] {
			return nil
		}
		return fn(ch)
	})
}

// subCharges adds what was given back and disputed of a subscription's payments.
func subCharges(ctx context.Context, c *stripeapi.Client, f *facts) error {
	return charges(ctx, c, f.sub.ID, f.customer, f.at, func(ch stripeCharge) error {
		f.refunded += ch.Refunded
		if !ch.Disputed || f.dispute == "open" {
			return nil
		}
		d, err := disputeOf(ctx, c, ch.ID)
		if d != "" && (f.dispute != "lost" || d == "open") {
			f.dispute = d
		}
		return err
	})
}

// disputeOf is how a charge's dispute stands. A warning is the bank asking,
// with no money taken back.
func disputeOf(ctx context.Context, c *stripeapi.Client, charge string) (string, error) {
	var l struct {
		Data []struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := c.Do(ctx, http.MethodGet, "/v1/disputes", url.Values{"charge": {charge}, "limit": {"10"}}, &l); err != nil {
		return "", err
	}
	out := ""
	for _, d := range l.Data {
		switch {
		case strings.HasPrefix(d.Status, "warning_"), d.Status == "prevented":
		case d.Status == "won":
			if out == "" {
				out = "won"
			}
		case d.Status == "lost":
			out = "lost"
		default:
			return "open", nil
		}
	}
	return out, nil
}

// locks lets one settle at a time work on an order.
type locks [64]sync.Mutex

func (l *locks) lock(key string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	mu := &l[h.Sum32()%64]
	mu.Lock()
	return mu.Unlock
}

// settle makes an order what Stripe says it is now. Doing it twice changes
// nothing more.
func (m *Module) settle(ctx context.Context, project, uid string) (*Order, error) {
	defer m.busy.lock(uid)()
	o, err := m.store.order(ctx, project, uid)
	if err != nil {
		return nil, err
	}
	grace := m.grace(ctx, project)
	if o.session == "" && o.Intent == "" && o.Subscription == "" { // Stripe knows nothing of it
		return m.write(ctx, project, o.id, func(_ platdb.Tx, o *Order) (string, error) {
			if o.Status == "open" && m.now().Sub(o.CreatedAt) > 10*time.Minute {
				o.Status = "expired" // its checkout could not be made
			}
			return "", nil
		}, grace)
	}
	f, err := m.ask(ctx, project, o)
	if err != nil {
		return nil, err
	}
	stopped := m.stopLost(ctx, o, f)
	o, err = m.write(ctx, project, o.id, func(tx platdb.Tx, o *Order) (string, error) { return m.take(ctx, tx, o, f) }, grace)
	if err == nil {
		err = stopped
	}
	return o, err
}

// stopLost cancels a subscription whose payment the bank took back for good:
// it opens nothing any more, so it must not be charged for either.
func (m *Module) stopLost(ctx context.Context, o *Order, f *facts) error {
	if f.sub == nil || f.dispute != "lost" || f.sub.Status == "canceled" || f.sub.Status == "incomplete_expired" {
		return nil
	}
	a, err := hooks.Account(ctx, o.Account)
	if err != nil {
		return err
	}
	var now stripeSub
	if err := stripeapi.New(a.Key).Do(ctx, http.MethodDelete, "/v1/subscriptions/"+url.PathEscape(f.sub.ID), nil, &now); err != nil {
		return fmt.Errorf("cancel a subscription after a lost dispute: %w", err)
	}
	f.sub = &now
	return nil
}

func (m *Module) grace(ctx context.Context, project string) bool {
	s, err := m.spec(ctx, project)
	return err != nil || s == nil || s.GraceOn()
}

// write changes an order with fn, which says why, and adds the notices that
// follow from what changed.
func (m *Module) write(ctx context.Context, project string, id int64, fn func(platdb.Tx, *Order) (string, error), grace bool) (*Order, error) {
	now := m.now().UTC()
	o, err := m.store.change(ctx, project, id, func(tx platdb.Tx, o *Order) ([]notice, error) {
		before := *o
		reason, err := fn(tx, o)
		if err != nil {
			return nil, err
		}
		o.nextCheck, o.checks = o.checkNext(now), o.checks+1
		is := o.open(now, grace)
		was := before.toldOpen
		o.toldOpen = is
		event := ""
		switch {
		case before.Status != "paid" && o.Status == "paid":
			if event = "paid"; !is {
				event = "ended" // paid and given back before we heard of either
			}
		case was && !is && o.Status == "paid":
			event = "ended"
			if reason == "" { // only time went by
				if reason = "time"; o.Subscription != "" {
					reason = "cancel"
				}
			}
		case is && (reason != "" || !was):
			event = "changed"
		}
		if event == "" || before.Status != "paid" && o.Account != "" && o.terms == "" {
			return nil, nil // nothing new, or a sale brought in from before
		}
		n := Notice{Event: event, Reason: reason, Order: o.ID, Offer: o.Offer, Gives: o.Gives, For: o.For, Email: o.Email, Ref: o.Ref, Quantity: o.Quantity,
			Total: o.Total, Refunded: o.Refunded, Currency: o.Currency, Live: o.Live, Until: o.until(), Open: is, At: now}
		notes := []notice{{Kind: "app", Event: event, Body: n, at: now}}
		if event == "paid" && o.Email != "" && o.Account != "" && (o.For == "" || strings.HasPrefix(o.For, "user:")) {
			notes = append(notes, notice{Kind: "email", Event: event, Body: n, at: now})
		}
		return notes, nil
	})
	if err != nil {
		return nil, err
	}
	o.Open = o.open(now, grace)
	m.wake()
	return o, nil
}

// until is when what is open closes, as far as is known.
func (o *Order) until() *time.Time {
	switch {
	case o.Subscription == "":
		return o.ClosesAt
	case o.CancelsAt != nil:
		return o.CancelsAt
	}
	return o.PaidUntil
}

// take puts the facts in the order and says what they changed ("" nothing
// that anyone has to know).
func (m *Module) take(ctx context.Context, tx platdb.Tx, o *Order, f *facts) (reason string, err error) {
	now := m.now().UTC()
	if e := cleanEmail(f.email); o.Email == "" || e != "" && o.Status != "paid" { // before that it is what a form said
		if e != o.Email {
			o.remind = false // that yes was the other address's
		}
		o.Email = e
	}
	if f.customer != "" {
		o.Customer = f.customer
	}
	if f.intent != "" {
		o.Intent = f.intent
	}
	if o.Status != "paid" {
		if o.Status = f.status; o.Status != "paid" {
			o.remind = o.remind || f.remind
			if f.lapsed && o.lapsedAt == nil {
				o.lapsedAt = &now
			}
			return "", nil
		}
		at := f.at
		if at.IsZero() || at.After(now) {
			at = now
		}
		o.PaidAt, o.Total = &at, f.total
		if f.currency != "" {
			o.Currency = f.currency
		}
		if f.sub == nil {
			from := at
			if o.Lasts != "" && o.Until == nil {
				if from, err = openUntil(ctx, tx, o, at); err != nil {
					return "", err
				}
			}
			o.ClosesAt = o.closes(from)
		}
	}
	if f.refunded != o.Refunded {
		o.Refunded, reason = f.refunded, "refund"
	}
	if f.dispute != o.Dispute {
		o.Dispute, reason = f.dispute, "dispute"
	}
	if s := f.sub; s != nil {
		first := o.Subscription == ""
		o.Subscription = s.ID
		if s.Status != o.SubStatus {
			if !first && reason == "" {
				reason = "payment"
				if s.Status == "canceled" {
					reason = "cancel"
				}
			}
			o.SubStatus = s.Status
		}
		cancels := s.CancelAt
		if end := s.end(); cancels == nil && s.AtEnd && end > 0 {
			cancels = &end
		}
		var at *time.Time
		if cancels != nil {
			at = unix(*cancels)
		}
		if !sameTime(at, o.CancelsAt) {
			o.CancelsAt = at
			if !first && reason == "" {
				reason = "cancel"
			}
		}
		if end := unix(s.end()); !sameTime(end, o.PaidUntil) {
			if !first && reason == "" && end != nil && o.PaidUntil != nil && end.After(*o.PaidUntil) {
				reason = "renewal"
			}
			o.PaidUntil = end
		}
		if len(s.Items.Data) > 0 {
			it := s.Items.Data[0]
			if it.Price.ID != "" && it.Price.ID != o.Price {
				if !first && o.Price != "" {
					reason = "plan"
				}
				o.Price = it.Price.ID
				if it.Price.Recurring != nil {
					o.Every, o.Count = it.Price.Recurring.Interval, it.Price.Recurring.Count
				}
				if p := f.plan; p != nil {
					o.Offer, o.Name, o.Gives = p.offer, p.name, p.gives
				}
			}
			if it.Quantity > 0 && it.Quantity != o.Quantity {
				if !first && reason == "" {
					reason = "plan"
				}
				o.Quantity = it.Quantity
			}
		}
	}
	return reason, nil
}

func sameTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// checkNext is when to look at the order again: at its end, or before that to
// ask Stripe, should no event come.
func (o *Order) checkNext(now time.Time) *time.Time {
	next, end := o.askNext(now), o.ClosesAt
	if o.Subscription != "" {
		end = o.CancelsAt
	}
	if o.Status == "paid" && o.EndedAt == nil && end != nil && end.After(now) && (next == nil || end.Before(*next)) {
		return end
	}
	return next
}

func (o *Order) askNext(now time.Time) *time.Time {
	in := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	switch {
	case o.Account == "" || o.EndedAt != nil && o.Subscription == "":
		return nil
	case o.Status == "clearing", o.Status == "open" && now.Sub(o.CreatedAt) > 25*time.Hour:
		if now.Sub(o.CreatedAt) > 30*24*time.Hour {
			return nil
		}
		return in(6 * time.Hour) // a bank payment takes days
	case o.Status == "open":
		steps := []time.Duration{2 * time.Minute, 8 * time.Minute, 20 * time.Minute}
		if o.checks < len(steps) {
			return in(steps[o.checks])
		}
		return in(time.Hour)
	case o.Status == "expired":
		return nil
	case o.Subscription != "":
		if o.SubStatus == "canceled" && o.PaidUntil != nil && now.Sub(*o.PaidUntil) > watchPaid || o.SubStatus == "incomplete_expired" {
			return nil
		}
		return in(24 * time.Hour)
	case o.PaidAt != nil && now.Sub(*o.PaidAt) < watchPaid:
		return in(24 * time.Hour)
	}
	return nil
}

// event is called with every Stripe event of a project that sells.
func (m *Module) event(ctx context.Context, ev hooks.Event) error {
	if ev.Provider != "stripe" || m.p == nil {
		return hooks.Skip
	}
	orders, err := m.ordersOf(ctx, ev)
	if err != nil {
		return err
	}
	if len(orders) == 0 {
		return hooks.Skip
	}
	for _, o := range orders {
		if _, err := m.settle(ctx, ev.Project, o.ID); err != nil {
			return err
		}
	}
	return nil
}

// named are the ids an event's object names, and the object.
func named(event json.RawMessage) ([]string, map[string]any) {
	var e struct {
		Data struct {
			Object map[string]any `json:"object"`
		} `json:"data"`
	}
	if json.Unmarshal(event, &e) != nil || e.Data.Object == nil {
		return nil, nil
	}
	d := e.Data.Object
	ids := []string{}
	add := func(v any) {
		if x, ok := v.(map[string]any); ok {
			v = x["id"]
		}
		if s, ok := v.(string); ok && s != "" {
			ids = append(ids, s)
		}
	}
	for _, k := range []string{"id", "payment_intent", "subscription", "client_reference_id"} {
		add(d[k])
	}
	if md, ok := d["metadata"].(map[string]any); ok {
		add(md["order"])
	}
	if p, ok := d["parent"].(map[string]any); ok {
		if s, ok := p["subscription_details"].(map[string]any); ok {
			add(s["subscription"])
		}
	}
	return ids, d
}

// soldTo finds the project of a sale that was brought in from before, whose
// events still carry the site's old tag.
func (m *Module) soldTo(ctx context.Context, source string, event json.RawMessage) (string, error) {
	ids, _ := named(event)
	if m.store == nil || len(ids) == 0 {
		return "", nil
	}
	return m.store.seller(ctx, source, ids)
}

// ordersOf are the orders an event is about, by every id it names.
func (m *Module) ordersOf(ctx context.Context, ev hooks.Event) ([]*Order, error) {
	ids, d := named(ev.Body)
	if len(ids) == 0 {
		return nil, nil
	}
	find := func() ([]*Order, error) {
		return m.store.find(ctx, ev.Project, `o.source = $3 AND (o.uid = ANY($2) OR (o.session <> '' AND o.session = ANY($2)) OR (o.intent <> '' AND o.intent = ANY($2)) OR (o.subscription <> '' AND o.subscription = ANY($2)))`, ids, ev.Source)
	}
	l, err := find()
	if err != nil || len(l) > 0 {
		return l, err
	}
	a, err := hooks.Account(ctx, ev.Source)
	if err != nil {
		return nil, nil //nolint:nilerr // not an account that sells
	}
	c := stripeapi.New(a.Key)
	// The refund of a sale we have not heard of yet: its payment names the order.
	if pi, _ := d["payment_intent"].(string); pi != "" {
		var p struct {
			Metadata map[string]string `json:"metadata"`
		}
		if err := gone(c.Do(ctx, http.MethodGet, "/v1/payment_intents/"+url.PathEscape(pi), nil, &p)); err != nil {
			return nil, err
		}
		if ids = []string{p.Metadata["order"]}; ids[0] != "" {
			if l, err := find(); err != nil || len(l) > 0 {
				return l, err
			}
		}
	}
	// A renewal's charge, refund or dispute names only the customer, or a
	// charge that does.
	customer, _ := d["customer"].(string)
	if ch, _ := d["charge"].(string); customer == "" && ch != "" {
		var x struct {
			Customer string `json:"customer"`
		}
		if err := gone(c.Do(ctx, http.MethodGet, "/v1/charges/"+url.PathEscape(ch), nil, &x)); err != nil {
			return nil, err
		}
		customer = x.Customer
	}
	if customer == "" {
		return nil, nil
	}
	return m.store.find(ctx, ev.Project, `o.source = $3 AND o.customer = $2 AND o.subscription <> ''`, customer, ev.Source)
}

// gone drops the error of an object that Stripe no longer has.
func gone(err error) error {
	var se *stripeapi.Error
	if asStripe(err, &se) && se.Missing() {
		return nil
	}
	return err
}
