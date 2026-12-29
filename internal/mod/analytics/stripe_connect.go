package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
)

// Revenue reads Stripe through the hooks module: the project's Stripe
// events come from a Stripe hook (a source of its own, or its share of a
// shared one), routed to it there, and the source's API key reads the
// rest (charges, balance transactions, the past 12 months).

// stripeNS is the box KV namespace of the Stripe connections, one per project.
const stripeNS = "analytics-stripe"

// stripeConn is a project's Stripe connection as stored: which hooks
// source its events and key come from, the import and the product choice.
type stripeConn struct {
	Project         string        `json:"project"`
	Source          string        `json:"source,omitempty"`
	AccountCurrency string        `json:"accountCurrency"`
	ConnectedAt     time.Time     `json:"connectedAt"`
	ConnectedBy     string        `json:"connectedBy"`
	Backfill        BackfillState `json:"backfill"`
	// Products are the Stripe products whose payments the project counts,
	// and NoProduct whether payments with no product count too. Neither set
	// (the default, and every connection made before the choice): every
	// payment counts.
	Products  []string `json:"products,omitempty"`
	NoProduct bool     `json:"noProduct,omitempty"`
	// Catalog: the key reads Stripe's product list (Products: Read).
	Catalog bool `json:"catalog,omitempty"`

	// Before hooks, a connection had its own key and a webhook endpoint in
	// the Stripe account (to /_tiffin/stripe). Connecting again deletes
	// that endpoint and these fields.
	Key        []byte `json:"key,omitempty"`
	KeyHint    string `json:"keyHint,omitempty"`
	Live       bool   `json:"live,omitempty"`
	EndpointID string `json:"endpointId,omitempty"`
	Secret     []byte `json:"secret,omitempty"`
	URL        string `json:"url,omitempty"`
}

// legacy: the connection predates hooks and still has its own endpoint.
func (c *stripeConn) legacy() bool { return c.EndpointID != "" || len(c.Key) > 0 }

// BackfillState is how importing the last 12 months went.
type BackfillState struct {
	State         string     `json:"state" enum:"running,done,failed" doc:"running: importing; done; failed: see error (stripe connect runs it again)"`
	Payments      int        `json:"payments" doc:"Payments imported so far"`
	Refunds       int        `json:"refunds"`
	Subscriptions int        `json:"subscriptions" doc:"Active and past-due subscriptions"`
	Error         string     `json:"error,omitempty"`
	Started       time.Time  `json:"started"`
	Finished      *time.Time `json:"finished,omitempty"`
}

func (m *Module) stripeConn(ctx context.Context, project string) (*stripeConn, bool) {
	if m.p == nil || m.p.DB == nil {
		return nil, false
	}
	b, ok, err := m.p.DB.KVGet(ctx, stripeNS, project)
	if err != nil || !ok {
		return nil, false
	}
	var c stripeConn
	if json.Unmarshal(b, &c) != nil {
		return nil, false
	}
	return &c, true
}

func (m *Module) putStripeConn(ctx context.Context, c *stripeConn) error {
	b, _ := json.Marshal(c)
	return m.p.DB.KVPut(ctx, stripeNS, c.Project, b)
}

// The hooks module's answers; tests replace them.
var (
	stripeKeyOf  = hooks.StripeKey
	hasStripe    = hooks.HasStripe
	stripeOwns   = hooks.Owns
	sellsThrough = hooks.SellsThrough
)

// stripeClient reads the project's Stripe account with its Stripe
// source's API key.
func (m *Module) stripeClient(ctx context.Context, c *stripeConn) (*stripeAPI, error) {
	key, _, ok := stripeKeyOf(ctx, c.Project)
	if !ok {
		return nil, noStripeKey(ctx, c.Project)
	}
	return newStripe(key), nil
}

// noStripeKey says what the project needs for revenue from Stripe.
func noStripeKey(ctx context.Context, project string) error {
	if src, ok := hasStripe(ctx, project); ok {
		p := api.NewProblem(409, "precondition", "Stripe source "+src+" has no API key, so revenue cannot read the account")
		p.Hint = "tiffin hooks sources set-key " + src + " --value rk_... (" + permissionHint() + ")"
		return p
	}
	p := api.NewProblem(409, "precondition", "project "+project+" takes no Stripe events: revenue reads them from a Stripe hook")
	p.Hint = `add one to tiffin.config.ts, hooks: { stripe: { source: "<shared Stripe source>" } } or hooks: { stripe: { verify: "stripe" } }, apply, ` +
		"then set the source's API key with tiffin hooks sources set-key (docs: /docs/guide/hooks)"
	return p
}

// owns reports whether a Stripe object belongs to the project: on a
// shared source, whether its event would be routed to the project. The
// import reads the whole account, which other apps may share.
func (m *Module) owns(ctx context.Context, project, source, eventType string, raw json.RawMessage) (bool, error) {
	if source == "" || strings.HasPrefix(source, project+".") {
		return true, nil
	}
	return stripeOwns(ctx, source, project, eventType, raw)
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func permissionHint() string {
	return "a restricted key from https://dashboard.stripe.com/apikeys (Create restricted key, then Powering an integration you built, then Choose your own) with " +
		strings.Join(hooks.StripePermissions, "; ") + ", and None for everything else"
}

func stripeProblem(err error, what string) error {
	var se *stripeError
	if errors.As(err, &se) && (se.Status == 401 || se.Status == 403 || se.Type == "invalid_request_error") {
		p := api.NewProblem(422, "validation", "Stripe refused the source's key "+what+": "+se.Message)
		p.Hint = "give the key " + permissionHint()
		return p
	}
	return api.NewProblem(502, "internal", what+": "+err.Error())
}

// connectStripe connects revenue to the project's Stripe hook: it checks
// the source's key reads charges and imports the last 12 months (again,
// if that failed). A connection from before hooks loses its own webhook
// endpoint and key; what it imported stays.
func (m *Module) connectStripe(ctx context.Context, project, by string) (*stripeConn, error) {
	key, source, ok := stripeKeyOf(ctx, project)
	if !ok {
		return nil, noStripeKey(ctx, project)
	}
	sa := newStripe(key)
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := sa.do(cctx, http.MethodGet, "/v1/charges", url.Values{"limit": {"1"}}, nil); err != nil {
		return nil, stripeProblem(err, "reading charges")
	}
	c, had := m.stripeConn(ctx, project)
	if !had {
		c = &stripeConn{Project: project, ConnectedAt: time.Now().UTC(), ConnectedBy: by}
	}
	if c.legacy() {
		m.deleteLegacyEndpoint(cctx, c)
		c.Key, c.KeyHint, c.Live, c.EndpointID, c.Secret, c.URL = nil, "", false, "", nil, ""
	}
	moved := c.Source != source
	c.Source = source
	rerun := !had || moved || c.Backfill.State == "failed" || m.interrupted(c)
	if rerun {
		c.Backfill = BackfillState{State: "running", Started: time.Now().UTC()}
	}
	if err := m.putStripeConn(ctx, c); err != nil {
		return nil, err
	}
	if rerun {
		m.startBackfill(project, source, sa)
	} else if err := m.refreshSubscriptions(cctx, project, source, sa); err != nil && m.p.Log != nil {
		// Subscriptions again (status, products, discounts): cheap, and it
		// brings ones imported by an older version up to date.
		m.p.Log.Warn("analytics: refresh subscriptions", "project", project, "err", err)
	}
	return c, nil
}

// deleteLegacyEndpoint deletes the webhook endpoint a connection from
// before hooks made in the Stripe account, with its own key (best effort:
// Stripe disables an endpoint that keeps failing anyway).
func (m *Module) deleteLegacyEndpoint(ctx context.Context, c *stripeConn) string {
	if c.EndpointID == "" || len(c.Key) == 0 || m.p.Secrets == nil {
		return ""
	}
	key, err := m.p.Secrets.Unseal(c.Key)
	if err != nil {
		return "the old webhook endpoint " + c.EndpointID + " could not be deleted: delete it at https://dashboard.stripe.com/webhooks"
	}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err = newStripe(string(key)).do(dctx, http.MethodDelete, "/v1/webhook_endpoints/"+url.PathEscape(c.EndpointID), nil, nil)
	var se *stripeError
	if err != nil && !(errors.As(err, &se) && se.Missing()) {
		return "the old webhook endpoint " + c.EndpointID + " could not be deleted in Stripe (" + err.Error() + "): delete it at https://dashboard.stripe.com/webhooks"
	}
	return ""
}

// disconnectStripe forgets the connection; the payments it brought stay.
// warn says what could not be done.
func (m *Module) disconnectStripe(ctx context.Context, project string) (warn string, err error) {
	if sellsThrough(ctx, project) != "" {
		return "", api.NewProblem(409, "precondition", project+" sells through the box (services.payments), so its sales always count")
	}
	c, ok := m.stripeConn(ctx, project)
	if !ok {
		return "", api.NewProblem(404, "not_found", "Stripe is not connected to project "+project)
	}
	warn = m.deleteLegacyEndpoint(ctx, c)
	if err := m.p.DB.KVDelete(ctx, stripeNS, project); err != nil {
		return warn, err
	}
	return warn, nil
}

// forgetStripe drops a connection whose project is gone or has attribution
// off, and an endpoint from before hooks. The payments it brought stay
// (deleteData removes them; a deleted project's go with it).
func (m *Module) forgetStripe(ctx context.Context, c *stripeConn) {
	m.deleteLegacyEndpoint(ctx, c)
	_ = m.p.DB.KVDelete(ctx, stripeNS, c.Project)
}

// sweepStripe checks every connection: a project that is gone or turned
// attribution off is disconnected, and one that sells through the box is
// connected.
func (m *Module) sweepStripe(ctx context.Context) {
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return
	}
	for _, project := range projects {
		if sellsThrough(ctx, project) == "" || !m.started.Load() || !m.Settings(ctx, project).Attribution {
			continue
		}
		_, source, ok := stripeKeyOf(ctx, project)
		if c, had := m.stripeConn(ctx, project); !ok || had && c.Source == source {
			continue
		}
		if _, err := m.connectStripe(ctx, project, "payments"); err != nil && m.p.Log != nil {
			m.p.Log.Warn("analytics: count the project's sales", "project", project, "err", err)
		}
	}
	all, err := m.p.DB.KVList(ctx, stripeNS)
	if err != nil {
		return
	}
	for project, raw := range all {
		var c stripeConn
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		if !contains(projects, project) || !m.Settings(ctx, project).Attribution {
			m.forgetStripe(ctx, &c)
		}
	}
}

// sweepSoon sweeps in the background now, after a short wait for the
// change that prompted it to settle (Reconcile, a project deleted, a change
// committed: attribution off, a project gone).
func (m *Module) sweepSoon() {
	if m.p == nil || m.p.DB == nil {
		return
	}
	go func() {
		time.Sleep(sweepSettle)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		m.sweepStripe(ctx)
	}()
}

// sweepSettle is how long sweepSoon waits (tests shorten it).
var sweepSettle = 5 * time.Second

// maybeSweep sweeps in the background at most every few minutes (the API
// calls it on reads).
func (m *Module) maybeSweep() {
	st := m.rev()
	st.mu.Lock()
	if time.Since(st.lastSweep) < 5*time.Minute {
		st.mu.Unlock()
		return
	}
	st.lastSweep = time.Now()
	st.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		m.sweepStripe(ctx)
	}()
}

// ---- back-fill ----

func (m *Module) startBackfill(project, source string, sa *stripeAPI) {
	run := m.newBackfill(project, source, sa)
	if stripeInline {
		run()
		return
	}
	go run()
}

// newBackfill marks a back-fill as running; run it.
func (m *Module) newBackfill(project, source string, sa *stripeAPI) (run func()) {
	st := m.rev()
	prog := &BackfillState{State: "running", Started: time.Now().UTC()}
	st.mu.Lock()
	st.backfills[project] = prog
	st.mu.Unlock()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		err := m.backfill(ctx, project, source, sa, prog)
		st.mu.Lock()
		now := time.Now().UTC()
		prog.Finished = &now
		prog.State = "done"
		if err != nil {
			prog.State, prog.Error = "failed", err.Error()
		}
		final := *prog
		delete(st.backfills, project)
		st.mu.Unlock()
		_ = m.updateStripeConn(ctx, project, func(c *stripeConn) bool {
			c.Backfill = final
			return true
		})
	}
}

// importAgain imports each connected project's last 12 months once after the
// move to Postgres, which keeps more of a sale than the old files did: what
// was bought, disputes, how subscriptions changed. One project at a time; a
// restart goes on with those still to do.
func (m *Module) importAgain(ctx context.Context, moved bool) {
	const todo = "import/"
	all, err := m.p.DB.KVList(ctx, stripeNS)
	if err != nil {
		m.p.Log.Error("analytics: importing sales after the move", "err", err)
		return
	}
	if moved {
		for project := range all {
			if err := m.p.DB.KVPut(ctx, switchNS, todo+project, []byte("{}")); err != nil {
				m.p.Log.Error("analytics: importing sales after the move", "project", project, "err", err)
			}
		}
	}
	left, err := m.p.DB.KVList(ctx, switchNS)
	if err != nil {
		m.p.Log.Error("analytics: importing sales after the move", "err", err)
		return
	}
	for k := range left {
		project, ok := strings.CutPrefix(k, todo)
		if !ok {
			continue
		}
		if c, on := m.stripeConn(ctx, project); on && !c.legacy() && m.Settings(ctx, project).Attribution {
			sa, err := m.stripeClient(ctx, c)
			if err == nil {
				m.newBackfill(project, c.Source, sa)()
				if c, _ := m.stripeConn(ctx, project); c != nil && c.Backfill.State == "failed" {
					err = errors.New(c.Backfill.Error)
				}
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil { // the project's sales page says so too, and stripe connect tries again
				m.p.Log.Error("analytics: importing sales after the move", "project", project, "err", err)
			}
		}
		if err := m.p.DB.KVDelete(ctx, switchNS, k); err != nil {
			m.p.Log.Error("analytics: importing sales after the move", "project", project, "err", err)
		}
	}
}

// interrupted: the stored back-fill says running, but none runs (the box
// restarted during it).
func (m *Module) interrupted(c *stripeConn) bool {
	if c.Backfill.State != "running" {
		return false
	}
	_, running := m.backfillProgress(c.Project)
	return !running
}

// backfillProgress is a running back-fill's state.
func (m *Module) backfillProgress(project string) (BackfillState, bool) {
	st := m.rev()
	st.mu.Lock()
	defer st.mu.Unlock()
	if p := st.backfills[project]; p != nil {
		return *p, true
	}
	return BackfillState{}, false
}

// backfill imports the last 12 months: subscriptions in force, then the
// links Checkout Sessions and invoices give charges, then the charges
// oldest first (so each customer's first payment is known before its
// renewals), then the refunds. On a shared Stripe source only what is
// routed to the project counts (owns).
func (m *Module) backfill(ctx context.Context, project, source string, sa *stripeAPI, prog *BackfillState) error {
	from := time.Now().AddDate(-1, 0, 0)
	st := m.rev()
	count := func(f func()) {
		st.mu.Lock()
		f()
		st.mu.Unlock()
	}
	// Every subscription, ended ones too: how long people stay is history.
	err := sa.list(ctx, "/v1/subscriptions", url.Values{"status": {"all"}, "expand[]": {"data.discounts", "data.latest_invoice"}}, func(raw json.RawMessage) error {
		if mine, err := m.owns(ctx, project, source, "customer.subscription.updated", raw); err != nil || !mine {
			return err
		}
		var s stSubscription
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		if s.Status == "active" || s.Status == "past_due" {
			count(func() { prog.Subscriptions++ })
		}
		return m.recordSubscription(ctx, project, sa, &s, time.Now(), false)
	})
	if err != nil {
		return fmt.Errorf("subscriptions: %w", err)
	}
	byPI := map[string]hints{}      // payment intent → checkout and invoice links
	byInvoice := map[string]hints{} // invoice → its subscription, reason, checkout
	err = sa.list(ctx, "/v1/checkout/sessions", mergeQ(since(from), url.Values{"status": {"complete"}, "expand[]": {"data.line_items"}}), func(raw json.RawMessage) error {
		if mine, err := m.owns(ctx, project, source, "checkout.session.completed", raw); err != nil || !mine {
			return err
		}
		var s stSession
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		h := sessionHints(&s)
		if s.LineItems != nil && !s.LineItems.HasMore {
			h.Lines = payLines(s.LineItems.Data)
			if err := m.recordLineItems(ctx, project, itemCheckout, s.ID, s.LineItems.Data); err != nil {
				return err
			}
		} else if lines, err := m.sessionItems(ctx, project, sa, s.ID); err == nil {
			h.Lines = lines
		} else if m.p.Log != nil {
			m.p.Log.Warn("analytics: a Checkout Session's products", "project", project, "session", s.ID, "err", err)
		}
		if s.PaymentIntent.ID != "" {
			byPI[s.PaymentIntent.ID] = h
		}
		if s.Invoice.ID != "" {
			byInvoice[s.Invoice.ID] = h
		}
		if s.Subscription.ID != "" && h.RefUser != "" {
			return m.attr.setSubscriptionRef(ctx, project, s.Subscription.ID, h.RefUser)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("checkout sessions: %w", err)
	}
	err = sa.list(ctx, "/v1/invoices", mergeQ(since(from), url.Values{"status": {"paid"}}), func(raw json.RawMessage) error {
		if mine, err := m.owns(ctx, project, source, "invoice.paid", raw); err != nil || !mine {
			return err
		}
		var in stInvoice
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		if err := m.recordLineItems(ctx, project, itemInvoice, in.ID, in.Lines.Data); err != nil {
			return err
		}
		byInvoice[in.ID] = m.invoiceHints(ctx, project, &in, byInvoice[in.ID])
		return nil
	})
	if err != nil {
		return fmt.Errorf("invoices: %w", err)
	}
	byCharge := map[string]hints{}
	err = sa.list(ctx, "/v1/invoice_payments", mergeQ(since(from), url.Values{"status": {"paid"}}), func(raw json.RawMessage) error {
		var ip stInvoicePayment
		if err := json.Unmarshal(raw, &ip); err != nil {
			return err
		}
		h, ok := byInvoice[ip.Invoice.ID]
		if !ok && source != "" {
			if mine, err := m.owns(ctx, project, source, "invoice_payment.paid", raw); err != nil || !mine {
				return err
			}
		}
		if !ok {
			h = hints{Invoice: ip.Invoice.ID}
		}
		if pi := ip.Payment.PaymentIntent.ID; pi != "" {
			byPI[pi] = mergeHints(h, byPI[pi])
		}
		if ch := ip.Payment.Charge.ID; ch != "" {
			byCharge[ch] = h
		}
		if ok { // paid in parts: the first carries what it was for
			h.Lines = nil
			byInvoice[ip.Invoice.ID] = h
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("invoice payments: %w", err)
	}
	var charges []stCharge
	err = sa.list(ctx, "/v1/charges", mergeQ(since(from), url.Values{"expand[]": {"data.balance_transaction"}}), func(raw json.RawMessage) error {
		if mine, err := m.owns(ctx, project, source, "charge.succeeded", raw); err != nil || !mine {
			return err
		}
		var c stCharge
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		charges = append(charges, c)
		return nil
	})
	if err != nil {
		return fmt.Errorf("charges: %w", err)
	}
	sort.SliceStable(charges, func(i, j int) bool { return charges[i].Created < charges[j].Created })
	emails := map[string]string{}
	for i := range charges {
		c := &charges[i]
		h := mergeHints(byPI[c.PaymentIntent.ID], byCharge[c.ID])
		saved, err := m.recordCharge(ctx, project, sa, c, h, emails)
		if err != nil {
			return fmt.Errorf("charge %s: %w", c.ID, err)
		}
		if saved != nil {
			count(func() { prog.Payments++ })
		}
	}
	err = sa.list(ctx, "/v1/refunds", mergeQ(since(from), url.Values{"expand[]": {"data.balance_transaction"}}), func(raw json.RawMessage) error {
		if mine, err := m.owns(ctx, project, source, "refund.created", raw); err != nil || !mine {
			return err
		}
		var r stRefund
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		ok, err := m.recordRefund(ctx, project, sa, &r, false)
		if ok {
			count(func() { prog.Refunds++ })
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("refunds: %w", err)
	}
	// Product names, when the key may read them (best effort).
	if ok, err := m.catalog(ctx, project, sa); err == nil && ok {
		_ = m.setCatalog(ctx, project)
	}
	return nil
}

func mergeQ(qs ...url.Values) url.Values {
	out := url.Values{}
	for _, q := range qs {
		for k, v := range q {
			out[k] = append(out[k], v...)
		}
	}
	return out
}

// mergeHints fills a's empty fields from b.
func mergeHints(a, b hints) hints {
	fill := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	fill(&a.Invoice, b.Invoice)
	fill(&a.Subscription, b.Subscription)
	fill(&a.Checkout, b.Checkout)
	fill(&a.RefUser, b.RefUser)
	fill(&a.Email, b.Email)
	fill(&a.BillingReason, b.BillingReason)
	if len(a.Lines) == 0 {
		a.Lines = b.Lines
	}
	return a
}
