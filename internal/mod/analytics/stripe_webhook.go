package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
)

// hookEvent takes a Stripe event the hooks module routed to a project:
// once per event id, it is queued and the worker applies it (fetching
// what it needs with the source's key). Events of other providers, of
// projects without a connection or attribution, and types revenue does
// not read are skipped.
func (m *Module) hookEvent(ctx context.Context, e hooks.Event) error {
	if m == nil || m.p == nil || m.attr == nil || e.Provider != manifest.VerifyStripe || e.Project == "" {
		return nil
	}
	if _, ok := m.stripeConn(ctx, e.Project); !ok || !m.Settings(ctx, e.Project).Attribution {
		return nil
	}
	var ev stEvent
	if err := json.Unmarshal(e.Body, &ev); err != nil || ev.ID == "" || !contains(stripeEvents, ev.Type) {
		return nil
	}
	fresh, err := m.queue.addEvent(ctx, e.Project, &ev, time.Now())
	if err != nil {
		return err
	}
	if fresh {
		m.kickStripe()
	}
	return nil
}

// stripeInline processes events and back-fills in the request (tests).
var stripeInline = false

// stripeGone answers what Stripe still sends to /_tiffin/stripe, the
// per-project receiver before hooks: 410, with where events go now.
// Stripe disables an endpoint that keeps failing.
func (m *Module) stripeGone(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusGone, map[string]string{"error": "/_tiffin/stripe is retired: Stripe events go to /_tiffin/hooks/<source> on the box " +
		"(see tiffin hooks sources list), and revenue reads them from the project's Stripe hook. Delete this endpoint in the Stripe Dashboard."})
}

// kickStripe has the worker look at the queue (in tests: works it now).
func (m *Module) kickStripe() {
	if stripeInline {
		m.drainStripe(context.Background())
		return
	}
	st := m.rev()
	st.worker.Do(func() {
		go func() {
			for {
				m.drainStripe(context.Background())
				select {
				case <-st.wake:
				case <-time.After(time.Minute):
				}
			}
		}()
	})
	select {
	case st.wake <- struct{}{}:
	default:
	}
}

const maxEventAttempts = 6

// drainStripe processes the queued events, oldest first. A failure is tried
// again on the next pass (a minute later), up to maxEventAttempts times.
func (m *Module) drainStripe(ctx context.Context) {
	st := m.rev()
	if time.Since(st.purged) > time.Hour {
		st.purged = time.Now()
		_ = m.queue.purgeEvents(ctx, time.Now())
	}
	seen := map[int64]bool{}
	for {
		evs, err := m.queue.pendingEvents(ctx, 50)
		if err != nil || len(evs) == 0 {
			return
		}
		progress := false
		for _, q := range evs {
			if seen[q.rowid] {
				continue
			}
			seen[q.rowid], progress = true, true
			ectx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			err := m.processEvent(ectx, q.project, &q.ev)
			cancel()
			switch {
			case err == nil:
				_ = m.queue.eventDone(ctx, q.rowid, "", false)
			case q.attempts+1 >= maxEventAttempts || permanent(err):
				_ = m.queue.eventDone(ctx, q.rowid, err.Error(), false)
				if m.p != nil && m.p.Log != nil {
					m.p.Log.Error("analytics: Stripe event", "project", q.project, "event", q.ev.ID, "err", err)
				}
			default:
				_ = m.queue.eventDone(ctx, q.rowid, err.Error(), true)
			}
		}
		if !progress {
			return
		}
	}
}

// permanent: Stripe refused the request for good (a missing permission, an
// object that does not exist); trying again would not help.
func permanent(err error) bool {
	var se *stripeError
	return errors.As(err, &se) && se.Status >= 400 && se.Status < 500 && se.Status != http.StatusTooManyRequests
}

// processEvent applies one event.
func (m *Module) processEvent(ctx context.Context, project string, ev *stEvent) error {
	c, ok := m.stripeConn(ctx, project)
	if !ok || !m.Settings(ctx, project).Attribution {
		return nil
	}
	sa, err := m.stripeClient(ctx, c)
	if err != nil {
		return err
	}
	obj := ev.Data.Object
	switch {
	case strings.HasPrefix(ev.Type, "charge.dispute."):
		var d stDispute
		if err := json.Unmarshal(obj, &d); err != nil {
			return err
		}
		return m.recordDispute(ctx, project, &d, time.Unix(ev.Created, 0))
	case strings.HasPrefix(ev.Type, "charge."):
		var o struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(obj, &o); err != nil {
			return err
		}
		ch, err := sa.charge(ctx, o.ID)
		if err != nil {
			return err
		}
		_, err = m.recordCharge(ctx, project, sa, ch, hints{}, nil)
		return err
	case strings.HasPrefix(ev.Type, "checkout.session."):
		var s stSession
		if err := json.Unmarshal(obj, &s); err != nil {
			return err
		}
		return m.recordSession(ctx, project, sa, &s)
	case ev.Type == "invoice.paid":
		var in stInvoice
		if err := json.Unmarshal(obj, &in); err != nil {
			return err
		}
		return m.recordInvoice(ctx, project, sa, &in, hints{})
	case strings.HasPrefix(ev.Type, "customer.subscription."):
		var s stSubscription
		if err := json.Unmarshal(obj, &s); err != nil {
			return err
		}
		return m.recordSubscription(ctx, project, sa, &s, time.Unix(ev.Created, 0), ev.Type == "customer.subscription.deleted")
	}
	return nil
}

func sessionHints(s *stSession) hints {
	// metadata.tiffin_user names the account for analytics alone; an app's
	// client_reference_id may be its own id (an order, a box), so it counts
	// only when it is an account (match checks).
	h := hints{Checkout: s.ID, RefUser: s.Metadata["tiffin_user"], Invoice: s.Invoice.ID, Subscription: s.Subscription.ID}
	if h.RefUser == "" {
		h.RefUser = s.ClientReferenceID
	}
	if s.CustomerDetails != nil {
		h.Email = s.CustomerDetails.Email
	}
	return h
}

// invoiceHints adds what an invoice says (its subscription and why it was
// made, the account its subscription names) to h.
func (m *Module) invoiceHints(ctx context.Context, project string, in *stInvoice, h hints) hints {
	sub, meta := in.subscription()
	ref := meta["tiffin_user"]
	if ref == "" {
		ref = in.Metadata["tiffin_user"]
	}
	if ref == "" && sub != "" {
		ref = m.attr.subscriptionRef(ctx, project, sub)
	}
	if lines := payLines(in.Lines.Data); len(lines) > 0 {
		h.Lines = lines // over its checkout's: they say what was billed this time
	}
	return mergeHints(h, hints{Invoice: in.ID, Subscription: sub, BillingReason: in.BillingReason, RefUser: ref, Email: in.CustomerEmail})
}

// recordSession: a completed Checkout Session links its payment to the
// buyer's return visit and to the account it names.
func (m *Module) recordSession(ctx context.Context, project string, sa *stripeAPI, s *stSession) error {
	h := sessionHints(s)
	var err error
	if h.Lines, err = m.sessionItems(ctx, project, sa, s.ID); err != nil && m.p != nil && m.p.Log != nil {
		// Products are for the product choice: never a reason to lose the payment.
		m.p.Log.Warn("analytics: a Checkout Session's products", "project", project, "session", s.ID, "err", err)
	}
	if s.Subscription.ID != "" && h.RefUser != "" {
		if err := m.attr.setSubscriptionRef(ctx, project, s.Subscription.ID, h.RefUser); err != nil {
			return err
		}
	}
	if s.PaymentStatus != "paid" { // a trial, or a delayed method not paid yet
		return nil
	}
	if s.PaymentIntent.ID != "" {
		charges, err := sa.chargesOf(ctx, s.PaymentIntent.ID)
		if err != nil {
			return err
		}
		for i := range charges {
			if _, err := m.recordCharge(ctx, project, sa, &charges[i], h, nil); err != nil {
				return err
			}
			h.Lines = nil // paid in parts: the first carries what it was for
		}
	}
	if s.Invoice.ID != "" {
		in, err := sa.invoice(ctx, s.Invoice.ID)
		if err != nil {
			return err
		}
		return m.recordInvoice(ctx, project, sa, in, h)
	}
	return nil
}

// recordInvoice records a paid invoice's charges (through its payments).
func (m *Module) recordInvoice(ctx context.Context, project string, sa *stripeAPI, in *stInvoice, h hints) error {
	h = m.invoiceHints(ctx, project, in, h)
	if err := m.recordLineItems(ctx, project, itemInvoice, in.ID, in.Lines.Data); err != nil {
		return err
	}
	pays, err := sa.invoicePayments(ctx, in.ID)
	if err != nil {
		return err
	}
	for _, ip := range pays {
		var charges []stCharge
		switch {
		case ip.Payment.PaymentIntent.ID != "":
			if charges, err = sa.chargesOf(ctx, ip.Payment.PaymentIntent.ID); err != nil {
				return err
			}
		case ip.Payment.Charge.ID != "":
			ch, err := sa.charge(ctx, ip.Payment.Charge.ID)
			if err != nil {
				return err
			}
			charges = []stCharge{*ch}
		}
		for i := range charges {
			if _, err := m.recordCharge(ctx, project, sa, &charges[i], h, nil); err != nil {
				return err
			}
			h.Lines = nil // paid in parts: the first carries what it was for
		}
	}
	return nil
}

// recordDispute keeps a dispute of a payment the project has.
func (m *Module) recordDispute(ctx context.Context, project string, d *stDispute, at time.Time) error {
	p, err := m.attr.getPayment(ctx, project, d.Charge.ID)
	if err != nil || p == nil {
		return err
	}
	return m.attr.putDispute(ctx, project, dispute{ID: d.ID, Provider: providerStripe, Payment: p.ID, At: time.Unix(d.Created, 0).UTC(), Updated: at.UTC(),
		Amount: d.Amount, Currency: d.Currency, Reason: d.Reason, Status: d.Status})
}

// recordCharge saves a succeeded charge as a payment, matches it, and
// records its refunds. emails caches customers' emails (nil: no cache).
func (m *Module) recordCharge(ctx context.Context, project string, sa *stripeAPI, c *stCharge, h hints, emails map[string]string) (*payment, error) {
	if !c.Paid || c.Status != "succeeded" || !c.Captured {
		return nil, nil
	}
	amount := c.AmountCaptured
	if amount == 0 {
		amount = c.Amount
	}
	p := payment{ID: c.ID, Provider: providerStripe, Kind: kindPayment, At: time.Unix(c.Created, 0).UTC(), Amount: amount, Currency: c.Currency,
		AccountAmount: amount, AccountCurrency: c.Currency, Status: "succeeded", Customer: c.Customer.ID, PaymentIntent: c.PaymentIntent.ID,
		Invoice: h.Invoice, Subscription: h.Subscription, Checkout: h.Checkout, RefUser: h.RefUser, BillingReason: h.BillingReason,
		Lines: h.Lines}
	if p.RefUser == "" {
		p.RefUser = c.Metadata["tiffin_user"]
	}
	bt := c.BalanceTransaction.Obj
	if bt == nil && c.BalanceTransaction.ID != "" {
		var err error
		if bt, err = sa.balanceTxn(ctx, c.BalanceTransaction.ID); err != nil {
			return nil, err
		}
	}
	if bt != nil {
		// What reached the account, in its currency (made at capture, for
		// the amount captured).
		p.AccountAmount, p.AccountCurrency = bt.Amount, bt.Currency
		m.noteAccountCurrency(ctx, project, bt.Currency)
	}
	saved, err := m.attr.putPayment(ctx, project, p)
	if err != nil {
		return nil, err
	}
	emailOf := func(ctx context.Context) (string, error) {
		if id := c.Customer.ID; id != "" {
			e, ok := emails[id]
			if !ok {
				cu := c.Customer.Obj
				if cu == nil {
					var err error
					if cu, err = sa.customer(ctx, id); err != nil {
						return "", err
					}
				}
				e = cu.Email
				if emails != nil {
					emails[id] = e
				}
			}
			if e != "" {
				return e, nil
			}
		}
		for _, e := range []string{h.Email, c.BillingDetails.Email, c.ReceiptEmail} {
			if e != "" {
				return e, nil
			}
		}
		return "", nil
	}
	if err := m.match(ctx, project, saved, emailOf); err != nil {
		return nil, err
	}
	if c.AmountRefunded > 0 && emails == nil { // the back-fill lists refunds itself
		refunds, err := sa.refundsOf(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		for i := range refunds {
			if _, err := m.recordRefund(ctx, project, sa, &refunds[i], true); err != nil {
				return nil, err
			}
		}
	}
	return saved, nil
}

// recordRefund saves a refund as a negative payment with its charge's
// match. fetch: record the charge first when it is not known yet.
func (m *Module) recordRefund(ctx context.Context, project string, sa *stripeAPI, r *stRefund, fetch bool) (bool, error) {
	parent, err := m.attr.getPayment(ctx, project, r.Charge.ID)
	if err != nil {
		return false, err
	}
	if parent == nil && fetch && r.Charge.ID != "" {
		ch, err := sa.charge(ctx, r.Charge.ID)
		if err != nil {
			return false, err
		}
		if parent, err = m.recordCharge(ctx, project, sa, ch, hints{}, map[string]string{}); err != nil {
			return false, err
		}
	}
	if parent == nil { // a refund of a payment from before the import
		return false, nil
	}
	p := payment{ID: r.ID, Provider: providerStripe, Kind: kindRefund, At: time.Unix(r.Created, 0).UTC(), Amount: -r.Amount, Currency: r.Currency,
		AccountAmount: -r.Amount, AccountCurrency: r.Currency, Status: r.Status, Parent: parent.ID, Customer: parent.Customer, Subscription: parent.Subscription}
	bt := r.BalanceTransaction.Obj
	if bt == nil && r.BalanceTransaction.ID != "" {
		if bt, err = sa.balanceTxn(ctx, r.BalanceTransaction.ID); err != nil {
			return false, err
		}
	}
	if bt != nil {
		p.AccountAmount, p.AccountCurrency = bt.Amount, bt.Currency
	} else if r.Currency == parent.Currency && parent.Amount != 0 { // pending: at the payment's rate
		p.AccountAmount, p.AccountCurrency = -r.Amount*parent.AccountAmount/parent.Amount, parent.AccountCurrency
	}
	saved, err := m.attr.putPayment(ctx, project, p)
	if err != nil {
		return false, err
	}
	return true, m.inherit(ctx, project, saved)
}

// recordSubscription keeps a subscription's state for MRR.
func (m *Module) recordSubscription(ctx context.Context, project string, sa *stripeAPI, s *stSubscription, at time.Time, deleted bool) error {
	sub := subscription{ID: s.ID, Customer: s.Customer.ID, Status: s.Status, Currency: s.Currency, Monthly: s.monthly(),
		RefUser: s.Metadata["tiffin_user"], Updated: at.Truncate(time.Second)} // like an event's time: one in the same second is newer
	if deleted && sub.Status == "" {
		sub.Status = "canceled"
	}
	if s.StartDate > 0 {
		sub.Started = time.Unix(s.StartDate, 0)
	}
	if s.EndedAt > 0 {
		sub.Ended = time.Unix(s.EndedAt, 0)
	}
	if s.TrialEnd > 0 {
		sub.TrialEnds = time.Unix(s.TrialEnd, 0)
	}
	if s.CancelAt > 0 {
		sub.Cancels = time.Unix(s.CancelAt, 0)
	}
	for _, it := range s.Items.Data {
		if it.Price.Product.ID != "" {
			sub.Items = append(sub.Items, subItem{Product: it.Price.Product.ID, Price: it.Price.price(), Quantity: max(it.Quantity, 1)})
		}
	}
	if sub.Status == "active" || sub.Status == "past_due" {
		factor, ends, ok, err := m.discount(ctx, sa, s)
		if err != nil {
			// MRR then counts the list price: never a reason to lose the subscription.
			if m.p != nil && m.p.Log != nil {
				m.p.Log.Warn("analytics: a subscription's discount", "project", project, "subscription", s.ID, "err", err)
			}
			ok = false
		}
		sub.Discounted, sub.Share, sub.ShareEnds = ok, factor, ends
	}
	return m.attr.putSubscription(ctx, project, sub)
}

// noteAccountCurrency remembers the Stripe account's currency (that of its
// balance transactions) the first time one is seen.
func (m *Module) noteAccountCurrency(ctx context.Context, project, cur string) {
	_ = m.updateStripeConn(ctx, project, func(c *stripeConn) bool {
		if c.AccountCurrency != "" {
			return false
		}
		c.AccountCurrency = cur
		return true
	})
}

// updateStripeConn changes a stored connection, one change at a time;
// change reports whether it changed anything.
func (m *Module) updateStripeConn(ctx context.Context, project string, change func(*stripeConn) bool) error {
	st := m.rev()
	st.connMu.Lock()
	defer st.connMu.Unlock()
	c, ok := m.stripeConn(ctx, project)
	if !ok || !change(c) {
		return nil
	}
	return m.putStripeConn(ctx, c)
}
