package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// Event is a routed event as the box's own consumers (Subscribe) get it.
type Event struct {
	ID         string          // hook_<n>
	Source     string          // the source's name
	Provider   string          // its verifier: stripe, standard, github, hmac
	EventID    string          // the sender's id
	Type       string          // the event's type, where it has one
	Project    string          // the project it was routed to
	Hook       string          // that project's hook
	ReceivedAt time.Time       //
	RouteKey   string          // the routing key found ("" for a project source)
	RouteVia   string          // where it was found
	Body       json.RawMessage // the event as the sender sent it
}

// Payload is what an app's hook path receives, as the payload of a signed
// queue delivery (verify it with @shiptiffin/sdk/hooks verifyHook).
type Payload struct {
	ID         string          `json:"id" doc:"The inbox's id for the event (hook_<n>)"`
	Source     string          `json:"source" doc:"The source it came in on"`
	Provider   string          `json:"provider" enum:"stripe,standard,github,hmac" doc:"How it was verified"`
	EventID    string          `json:"eventId" doc:"The sender's event id (Stripe's evt_..., webhook-id, X-GitHub-Delivery)"`
	Type       string          `json:"type" doc:"The event's type (Stripe's type, a Standard Webhooks type, GitHub's X-GitHub-Event with .action)"`
	ReceivedAt time.Time       `json:"receivedAt"`
	Routing    Routing         `json:"routing"`
	Event      json.RawMessage `json:"event" doc:"The event's body, as sent"`
}

// Routing says how an event found its project.
type Routing struct {
	Key string `json:"key" doc:"The routing key (metadata.app, or the routeBy field); empty for a project's own source"`
	Via string `json:"via" doc:"Where it was found: source (a project's own source), metadata, payment_intent, subscription, invoice, product, products, or the routeBy path"`
}

// hookDeliverer is what the queue module offers (queue.HookDeliverer).
type hookDeliverer interface {
	DeliverHook(ctx context.Context, p *platform.Platform, project, app, path string, payload json.RawMessage) (string, error)
	HookJob(ctx context.Context, p *platform.Platform, project, job string) (state string, attempts int, lastError string, err error)
}

func (m *Module) deliverer() (hookDeliverer, error) {
	if m.deliver != nil {
		return m.deliver, nil
	}
	for _, x := range platform.Modules() {
		if d, ok := x.(hookDeliverer); ok {
			return d, nil
		}
	}
	return nil, errors.New("no queue module to deliver with")
}

// process routes one pending event, tells the box's consumers and hands it
// to the queue. Failures worth trying again keep it pending, with backoff.
func (m *Module) process(ctx context.Context, rec *record) {
	cl, err := m.route(ctx, rec)
	if err == nil && rec.Project != "" {
		err = m.hand(ctx, rec)
		if err == nil && cl.Path != "" {
			err = m.enqueue(ctx, rec, cl)
		}
	}
	if err != nil {
		rec.RouteTries++
		if rec.RouteTries < maxRouteTrys {
			_ = m.st.retryLater(ctx, rec.ID, rec.RouteTries, err.Error(), m.now().Add(backoff(rec.RouteTries)))
			return
		}
		rec.Status, rec.Error = StatusFailed, "gave up after "+strconv.Itoa(rec.RouteTries)+" tries: "+err.Error()
		m.p.Report(ctx, platform.Problem{Project: rec.Project, Source: "webhook", Group: rec.Source, Where: rec.Type,
			Title: "A webhook from " + rec.Source + " could not be handed to the app", Detail: rec.Error})
	}
	if err := m.st.routed(ctx, rec); err != nil {
		m.p.Log.Error("hooks: save routing", "event", PublicID(rec.ID), "err", err)
	}
	if rec.Status == StatusUnrouted && worthAlert(rec) {
		m.alertUnrouted(ctx, rec)
	}
}

// stripeAppEvents are the Stripe event types an app's sale or subscription
// makes: the ones the resolver follows to a metadata.app. One of these that
// no project takes may be a sale an app missed. The rest are the account's
// own (payout.*, balance.*, account.*, capability.*, ...) or its catalog and
// customers (product.*, price.*, customer.created, ...): they are kept as
// unrouted but not alerted on, tagged or not.
var stripeAppEvents = []string{"checkout.session.", "payment_intent.", "charge.", "refund.",
	"customer.subscription.", "invoice.", "invoice_payment."}

// stripeNoSale are the sale events that owe no one anything: an abandoned
// Checkout Session, and a PaymentIntent that was only made (a subscription's
// first one does not name its invoice yet, so it can't be followed).
var stripeNoSale = []string{"checkout.session.expired", "payment_intent.created"}

// worthAlert says whether an unrouted event should alert the owner: every
// event on a non-Stripe source, and a Stripe sale event that no project
// takes, tagged or not. Events the source's elsewhere list names never do.
func worthAlert(rec *record) bool {
	if rec.RouteVia == viaElsewhere {
		return false
	}
	if rec.Provider != manifest.VerifyStripe {
		return true
	}
	if slices.Contains(stripeNoSale, rec.Type) {
		return false
	}
	for _, p := range stripeAppEvents {
		if strings.HasPrefix(rec.Type, p) {
			return true
		}
	}
	return false
}

// backoff is the wait before routing is tried again: 30s doubling, at most 1h.
func backoff(tries int) time.Duration {
	d := 30 * time.Second << min(tries-1, 7)
	return min(d, time.Hour)
}

// route finds the event's project (or that it has none) and sets its
// routing fields and status; err is a lookup worth trying again.
func (m *Module) route(ctx context.Context, rec *record) (claim, error) {
	rec.RouteKey, rec.RouteVia, rec.Project, rec.Hook, rec.Job, rec.Attempts, rec.Error = "", "", "", "", "", 0, ""
	src, err := m.lookup(ctx, rec.Source)
	if errors.Is(err, errNoSource) {
		rec.Status, rec.Error = StatusFailed, "the source no longer exists"
		return claim{}, nil
	}
	if err != nil {
		return claim{}, err
	}
	if !src.Shared {
		rec.Project, rec.Hook, rec.RouteVia = src.Project, src.Hook, "source"
		cl := claim{Project: src.Project, Hook: src.Hook, App: src.App, Path: src.Path}
		rec.Status = statusFor(cl)
		return cl, nil
	}
	claims, err := m.claims(ctx, src.Name)
	if err != nil {
		return claim{}, err
	}
	var products []string
	var notes []string
	if src.Verify == manifest.VerifyStripe {
		var c *stripeapi.Client
		if key, ok := m.apiKey(src.st); ok {
			c = stripeapi.New(key)
		}
		r := newResolver(c, m.st, src.Name)
		rec.RouteKey, rec.RouteVia, err = r.resolve(ctx, rec.Body)
		if err != nil {
			return claim{}, err
		}
		products, notes = r.productIDs(), r.notes
	} else if src.RouteBy != "" {
		rec.RouteKey, rec.RouteVia = jsonPath(rec.Body, src.RouteBy), src.RouteBy
	}
	if rec.RouteKey != "" {
		for _, cl := range claims {
			if cl.Match == rec.RouteKey {
				rec.Project, rec.Hook, rec.Status = cl.Project, cl.Hook, statusFor(cl)
				return cl, nil
			}
		}
	}
	if strings.HasPrefix(rec.RouteKey, SaleTag) {
		// A sale names its project by its permanent id. The project may sell
		// through another account by now; what it sold here stays its own.
		project, err := m.p.DB.ProjectOf(ctx, strings.TrimPrefix(rec.RouteKey, SaleTag))
		if err != nil {
			return claim{}, err
		}
		if project != "" {
			cl := claim{Project: project, Hook: paymentsHook}
			rec.Project, rec.Hook, rec.Status = project, paymentsHook, statusFor(cl)
			return cl, nil
		}
		// No project here has it: another box on the same Stripe account does.
		rec.Status, rec.RouteVia, rec.Error = StatusUnrouted, viaElsewhere, "a sale of another box on this Stripe account"
		return claim{}, nil
	}
	if SoldTo != nil && src.Verify == manifest.VerifyStripe {
		// News of a sale brought in from before: its tag is the old one's.
		project, err := SoldTo(ctx, src.Name, rec.Body)
		if err != nil {
			return claim{}, err // tried again: the database may be starting
		}
		if project != "" {
			cl := claim{Project: project, Hook: paymentsHook}
			rec.Project, rec.Hook, rec.RouteVia, rec.Status = project, paymentsHook, "order", statusFor(cl)
			return cl, nil
		}
	}
	for _, cl := range claims {
		for _, id := range cl.Products {
			for _, have := range products {
				if id == have {
					rec.Project, rec.Hook, rec.Status = cl.Project, cl.Hook, statusFor(cl)
					if rec.RouteKey == "" {
						rec.RouteKey = id
					}
					rec.RouteVia = "products"
					return cl, nil
				}
			}
		}
	}
	rec.Status = StatusUnrouted
	if key := handledElsewhere(src.st.Elsewhere, rec.RouteKey, products); key != "" {
		rec.RouteKey, rec.RouteVia = key, viaElsewhere
		rec.Error = fmt.Sprintf("%q is handled outside this box (the source's elsewhere list), so no project here takes it", key)
		return claim{}, nil
	}
	switch {
	case rec.RouteKey != "":
		rec.Error = fmt.Sprintf("no project takes %q on this source (a hook with source %q and match %q)", rec.RouteKey, src.Name, rec.RouteKey)
	case src.Verify == manifest.VerifyStripe:
		rec.Error = "no metadata.app was found on the event or the objects it leads to, and no project's products list names its products"
	case src.RouteBy != "":
		rec.Error = "the event has no " + src.RouteBy
	default:
		rec.Error = "the source has no routeBy, so its events cannot be routed"
	}
	if len(notes) > 0 {
		rec.Error += " (" + strings.Join(notes, "; ") + ")"
	}
	return claim{}, nil
}

// viaElsewhere is the RouteVia of an event whose routing key or product is
// on its source's elsewhere list.
const viaElsewhere = "elsewhere"

// handledElsewhere gives the entry of a source's elsewhere list that the
// event's routing key or one of its products matches.
func handledElsewhere(list []string, key string, products []string) string {
	for _, e := range list {
		if e == key && key != "" {
			return e
		}
		for _, p := range products {
			if e == p {
				return e
			}
		}
	}
	return ""
}

func statusFor(cl claim) string {
	if cl.Path == "" {
		return StatusRouted
	}
	return StatusQueued
}

// jsonPath reads a dotted path (data.object.metadata.app) from a JSON body
// as a string: strings as they are, numbers and booleans as JSON.
func jsonPath(body []byte, path string) string {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	for _, part := range strings.Split(path, ".") {
		o, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		v = o[part]
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64, bool:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return ""
}

func (rec *record) event() Event {
	return Event{ID: PublicID(rec.ID), Source: rec.Source, Provider: rec.Provider, EventID: rec.EventID, Type: rec.Type,
		Project: rec.Project, Hook: rec.Hook, ReceivedAt: rec.ReceivedAt, RouteKey: rec.RouteKey, RouteVia: rec.RouteVia, Body: rec.Body}
}

func (rec *record) payload() Payload {
	return Payload{ID: PublicID(rec.ID), Source: rec.Source, Provider: rec.Provider, EventID: rec.EventID, Type: rec.Type,
		ReceivedAt: rec.ReceivedAt, Routing: Routing{Key: rec.RouteKey, Via: rec.RouteVia}, Event: rec.Body}
}

// enqueue hands the event to the queue for the claim's app and path.
func (m *Module) enqueue(ctx context.Context, rec *record, cl claim) error {
	d, err := m.deliverer()
	if err != nil {
		return err
	}
	b, err := json.Marshal(rec.payload())
	if err != nil {
		return err
	}
	job, err := d.DeliverHook(ctx, m.p, cl.Project, cl.App, cl.Path, b)
	if err != nil {
		return fmt.Errorf("enqueue the delivery: %w", err)
	}
	rec.Job, rec.Status = job, StatusQueued
	return nil
}

// sync brings queued events' statuses up to date with their jobs.
func (m *Module) sync(ctx context.Context, recs []*record) {
	d, err := m.deliverer()
	if err != nil {
		return
	}
	for _, rec := range recs {
		if rec.Job == "" || (rec.Status != StatusQueued && rec.Status != StatusFailed) {
			continue
		}
		state, attempts, lastErr, err := d.HookJob(ctx, m.p, rec.Project, rec.Job)
		if err != nil {
			continue
		}
		status := StatusQueued
		switch state {
		case "completed":
			status, lastErr = StatusDelivered, ""
		case "dead", "cancelled":
			status = StatusFailed
			if lastErr == "" {
				lastErr = "the delivery was " + state
			}
		case "gone":
			if rec.Status == StatusFailed {
				continue
			}
			status, lastErr = StatusFailed, "the delivery job is gone from the queue: replay to deliver again"
		}
		if status != rec.Status || attempts != rec.Attempts || lastErr != rec.Error {
			rec.Status, rec.Attempts, rec.Error = status, attempts, lastErr
			_ = m.st.delivery(ctx, rec.ID, status, attempts, lastErr)
		}
	}
}

// alertEvery spaces unrouted alerts: one per source a day.
const alertEvery = 24 * time.Hour

// alertUnrouted tells the box's owner, once a day per source, that events
// came in that no project takes.
func (m *Module) alertUnrouted(ctx context.Context, rec *record) {
	now := m.now()
	send := false
	_ = m.update(ctx, rec.Source, func(st *sourceState) error {
		if st.AlertedAt != nil && now.Sub(*st.AlertedAt) < alertEvery {
			return errSkip
		}
		st.AlertedAt, send = &now, true
		return nil
	})
	if !send {
		return
	}
	m.p.Notify(ctx, "Webhook events no project takes on "+rec.Source,
		fmt.Sprintf("Event %s (%s) came in on source %s and was routed to no project: %s. It is kept in the inbox: "+
			"tiffin hooks events list %s --status unrouted lists such events, and tiffin hooks replay %s routes one again after a config change. "+
			"This alert is sent at most once a day per source.", PublicID(rec.ID), orDash(rec.Type), rec.Source, rec.Error, rec.Source, PublicID(rec.ID)))
}

var errSkip = errors.New("skip")

func orDash(s string) string {
	if s == "" {
		return "no type"
	}
	return s
}

// replay routes a stored event again (the config may have changed since),
// tells the consumers and delivers it anew.
func (m *Module) replay(ctx context.Context, id int64) (*record, error) {
	rec, err := m.st.get(ctx, id)
	if err != nil {
		return nil, err
	}
	m.forgetClaims()
	rec.RouteTries = 0
	m.process(ctx, rec)
	return m.st.get(ctx, id)
}
