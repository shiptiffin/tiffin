package payments

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// The site's side: what @shiptiffin/sdk/payments asks, with the project's key.
// It names the visitor by the headers of their request, or somebody else
// ("firm:12") by their id: the site has checked that they may.

// Grant is something that is open.
type Grant struct {
	Name      string     `json:"name"`
	Offer     string     `json:"offer"`
	Order     string     `json:"order"`
	Until     *time.Time `json:"until,omitempty"` // when it closes, or a subscription is paid to
	Renews    bool       `json:"renews,omitempty"`
	Cancels   bool       `json:"cancels,omitempty"`
	Trial     bool       `json:"trial,omitempty"`
	Failing   bool       `json:"failing,omitempty"` // the last charge failed; Stripe tries again
	Quantity  int64      `json:"quantity"`
	PaidEmail string     `json:"email,omitempty"`
	Ref       string     `json:"ref,omitempty"`
}

// Access is what is open to somebody.
type Access struct {
	Open []Grant `json:"open"`
}

// access never asks Stripe.
func (m *Module) access(ctx context.Context, project string, s *manifest.Payments, a asker) (Access, error) {
	out := Access{Open: []Grant{}}
	mine, err := m.store.of(ctx, project, a)
	if err != nil {
		return out, err
	}
	now := m.now()
	// Each thing that has a ref of its own (a report, a plan) is open for itself.
	type thing struct{ name, ref string }
	best := map[thing]*Order{}
	var things []thing // the latest first
	for _, o := range mine {
		if o.Live == s.Test || !o.open(now, s.GraceOn()) {
			continue
		}
		for _, g := range o.Gives {
			k := thing{g, o.Ref}
			b := best[k]
			if b == nil {
				things = append(things, k)
			}
			if b == nil || outlasts(o, b) {
				best[k] = o
			}
		}
	}
	// By name, and under a name the one that stays open longest first.
	slices.SortStableFunc(things, func(a, b thing) int {
		switch {
		case a.name != b.name:
			return strings.Compare(a.name, b.name)
		case outlasts(best[a], best[b]):
			return -1
		case outlasts(best[b], best[a]):
			return 1
		}
		return 0
	})
	for _, k := range things {
		o := best[k]
		out.Open = append(out.Open, Grant{Name: k.name, Offer: o.Offer, Order: o.ID, Until: o.until(), Renews: o.Subscription != "" && o.CancelsAt == nil, Cancels: o.CancelsAt != nil,
			Trial: o.SubStatus == "trialing", Failing: o.SubStatus == "past_due", Quantity: o.Quantity, PaidEmail: o.Email, Ref: o.Ref})
	}
	return out, nil
}

// outlasts: a stays open longer than b, for all that is known.
func outlasts(a, b *Order) bool {
	rank := func(o *Order) int {
		switch {
		case o.Subscription == "" && o.ClosesAt == nil:
			return 2 // for good
		case o.Subscription != "" && o.CancelsAt == nil:
			return 1
		}
		return 0
	}
	if ra, rb := rank(a), rank(b); ra != rb {
		return ra > rb
	}
	ua, ub := a.until(), b.until()
	return ua != nil && ub != nil && ua.After(*ub)
}

type appRequest struct {
	Offer string `json:"offer"`
	For   string `json:"for"` // instead of the visitor
	// The visitor's request.
	Host          string `json:"host"`
	Cookie        string `json:"cookie"`
	Authorization string `json:"authorization"`

	Back   string `json:"back"`
	Email  string `json:"email"`
	Remind bool   `json:"remind"` // they ticked it in the site's own form
	Terms
}

func (m *Module) app(h func(http.ResponseWriter, *http.Request, string, *manifest.Payments, appRequest) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		project, ok := m.projectOf(r)
		if !ok {
			reply(w, http.StatusUnauthorized, map[string]string{"error": "the key in TIFFIN_PAYMENTS_KEY is not a project's"})
			return
		}
		s, err := m.spec(r.Context(), project)
		if err == nil && s == nil {
			reply(w, http.StatusNotFound, map[string]string{"error": "nothing is for sale: add services.payments to tiffin.config.ts"})
			return
		}
		var in appRequest
		if err == nil {
			if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); e != nil {
				reply(w, http.StatusBadRequest, map[string]string{"error": "the body is not what the SDK sends: " + e.Error()})
				return
			}
			var out any
			if out, err = h(w, r, project, s, in); err == nil {
				reply(w, http.StatusOK, out)
				return
			}
		}
		var p *api.Problem
		var se *stripeapi.Error
		switch {
		case errors.As(err, &p):
			reply(w, p.Status, map[string]string{"error": p.Detail})
		case errors.Is(err, platform.ErrDatabaseStarting):
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": "starting"})
		case errors.As(err, &se) && se.Status < 500 && !se.Denied():
			m.failed(r.Context(), project, "checkout", "Stripe refused a checkout the site asked for", err)
			reply(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		default:
			m.p.Log.Error("payments: asked by the site", "project", project, "path", r.URL.Path, "err", err)
			m.failed(r.Context(), project, "app", "The site could not reach payments", err)
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		}
	}
}

// whoIs is who the site asks about.
func (m *Module) whoIs(ctx context.Context, project string, in appRequest) (asker, user, error) {
	if in.For != "" {
		if len(in.For) > 200 || !strings.Contains(in.For, ":") {
			return asker{}, user{}, refuse("for must be a kind and an id, such as { firm: 12 }")
		}
		a, u := asker{Subject: in.For}, user{}
		// An account has what it bought before signing up too, as when its owner is here.
		if id, ok := strings.CutPrefix(in.For, "user:"); ok {
			mail, err := m.addr(ctx, project, id)
			if err != nil {
				return asker{}, user{}, err
			}
			a.Email, u = mail, user{ID: id, Email: mail, Verified: mail != ""}
		}
		return a, u, nil
	}
	h := http.Header{}
	if in.Cookie != "" {
		h.Set("Cookie", in.Cookie)
	}
	if in.Authorization != "" {
		h.Set("Authorization", in.Authorization)
	}
	return m.askerOf(ctx, project, h, in.Host, browserOf(&http.Request{Header: h}))
}

func (m *Module) appAccess(_ http.ResponseWriter, r *http.Request, project string, s *manifest.Payments, in appRequest) (any, error) {
	a, _, err := m.whoIs(r.Context(), project, in)
	if err != nil {
		return nil, err
	}
	return m.access(r.Context(), project, s, a)
}

// siteHost is the address the buyer comes back to: the one they are on, if it
// is one of the project's live ones.
func (m *Module) siteHost(ctx context.Context, project, host string) (string, error) {
	if host == "" {
		if h := sitepage.MainHost(ctx, m.p, m.sites, project); h != "" {
			return h, nil
		}
		return "", refuse("the project has no address to come back to")
	}
	if site, ok := m.sites.Lookup(ctx, host, "/"); !ok || site.Project != project {
		return "", refuse("%s is not a live address of this project: previews can't sell", host)
	}
	return strings.ToLower(host), nil
}

type checkoutReply struct {
	URL   string `json:"url"`
	Order string `json:"order,omitempty"`
	State string `json:"state"`
}

func (m *Module) appCheckout(_ http.ResponseWriter, r *http.Request, project string, s *manifest.Payments, in appRequest) (any, error) {
	ctx := context.WithoutCancel(r.Context())
	a, u, err := m.whoIs(ctx, project, in)
	if err != nil {
		return nil, err
	}
	host, err := m.siteHost(ctx, project, in.Host)
	if err != nil {
		return nil, err
	}
	if in.Quantity < 0 || in.Quantity > 1_000_000 || len(in.Ref) > 200 || len(in.Message) > 1200 || len(in.Name) > 250 {
		return nil, refuse("quantity, ref, name or message is out of bounds")
	}
	if in.Email == "" {
		in.Email = u.Email
	}
	out, err := m.sell(ctx, project, s, in.Offer, buyer{asker: a, Mail: cleanEmail(in.Email), Host: host, Back: in.Back, Remind: in.Remind}, in.Terms)
	if err != nil {
		return nil, err
	}
	res := checkoutReply{URL: out.URL, State: out.State}
	if out.Order != nil {
		res.Order = out.Order.ID
		// By way of the box, which counts the checkout and knows the browser again.
		if res.URL, err = m.goLink(ctx, out.Order); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func (m *Module) appManage(_ http.ResponseWriter, r *http.Request, project string, s *manifest.Payments, in appRequest) (any, error) {
	a, _, err := m.whoIs(r.Context(), project, in)
	if err != nil {
		return nil, err
	}
	host, err := m.siteHost(r.Context(), project, in.Host)
	if err != nil {
		return nil, err
	}
	to, err := m.manageURL(r.Context(), project, s, a, host, in.Back)
	if err == nil && to == "" {
		err = api.NewProblem(http.StatusNotFound, "not_found", "no subscription")
	}
	return checkoutReply{URL: to, State: "manage"}, err
}
