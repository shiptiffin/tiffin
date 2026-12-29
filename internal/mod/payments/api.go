package payments

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/ids"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// Permissions are what a restricted Stripe key needs.
var Permissions = []string{"Checkout Sessions: Write", "Customer portal: Write", "Products: Write", "Prices: Write", "Subscriptions: Write", "Webhook Endpoints: Write",
	"Charges and Refunds: Write", "Customers: Read", "PaymentIntents: Read", "Disputes: Read", "Invoices: Read", "Events: Read", "Balance Transactions: Read"}

// AccountInfo is a connected Stripe account.
type AccountInfo struct {
	Name     string   `json:"name" doc:"What a project's config calls it; none is needed for the first"`
	Account  string   `json:"account,omitempty" doc:"Stripe's id: acct_..."`
	Live     bool     `json:"live" doc:"false: Stripe's test mode"`
	Key      string   `json:"key" doc:"The key's kind and last four characters"`
	First    bool     `json:"first" doc:"Projects that name no account sell through this one"`
	Projects []string `json:"projects" doc:"Projects that sell through it"`
	Lacks    []string `json:"lacks,omitempty" doc:"Permissions that selling needs and the key does not have; told when it is connected"`
}

// OfferInfo is an offer as it is sold now.
type OfferInfo struct {
	Key    string   `json:"key"`
	Name   string   `json:"name"`
	Price  string   `json:"price"`
	Lasts  string   `json:"lasts,omitempty"`
	Gives  []string `json:"gives"`
	Server bool     `json:"server,omitempty" doc:"Only the site's server may offer it"`
	Stripe string   `json:"stripePrice,omitempty"`
}

// Status is how a project sells.
type Status struct {
	Selling  bool        `json:"selling"`
	Live     bool        `json:"live" doc:"Real cards are charged"`
	Account  string      `json:"account,omitempty"`
	Offers   []OfferInfo `json:"offers"`
	Restore  string      `json:"restore,omitempty" doc:"Where a buyer gets a new link"`
	Notify   string      `json:"notify,omitempty"`
	Sold     int64       `json:"sold" doc:"Paid orders"`
	Members  int64       `json:"members" doc:"Subscriptions running"`
	Problems []string    `json:"problems" doc:"What is in the way of selling"`
}

// said passes on what Stripe refused, as the caller's to mend.
func said(err error) error {
	var se *stripeapi.Error
	if !asStripe(err, &se) {
		return err
	}
	if se.Status >= 500 || se.Status == http.StatusTooManyRequests {
		return api.NewProblem(http.StatusBadGateway, "stripe", se.Error())
	}
	return api.NewProblem(422, "stripe", se.Error())
}

func (m *Module) problems(ctx context.Context, project string, s *manifest.Payments) (hooks.StripeAccount, []string) {
	out := []string{}
	a, err := hooks.PeekAccount(ctx, project, s.Account, s.Test)
	if err != nil {
		return a, append(out, noAccount(err, s.Account, s.Test).Error())
	}
	if l := m.lacks(ctx, a); l != nil {
		out = append(out, lacking(l))
	}
	if p := hooks.EndpointProblem(ctx, a); p != "" {
		out = append(out, p)
	}
	if leaves, err := email.Leaves(ctx, m.p, project); err == nil && !leaves {
		out = append(out, "the project's email does not leave the box yet, so buyers get no link: tiffin email sending-domain set")
	}
	if sitepage.MainHost(ctx, m.p, m.sites, project) == "" {
		out = append(out, "no app of the project has an address to sell on")
	}
	return a, out
}

// Import is a sale made before the project sold through the box.
type Import struct {
	Session       string     `json:"session,omitempty" pattern:"^cs_[A-Za-z0-9_]+$" doc:"The Checkout Session"`
	PaymentIntent string     `json:"paymentIntent,omitempty" pattern:"^pi_[A-Za-z0-9_]+$"`
	Subscription  string     `json:"subscription,omitempty" pattern:"^sub_[A-Za-z0-9_]+$"`
	Offer         string     `json:"offer" doc:"What it counts as now"`
	Email         string     `json:"email,omitempty" doc:"Default: the one Stripe has"`
	For           string     `json:"for,omitempty" maxLength:"200" doc:"Who it is for: user:<id> or the site's own, such as firm:12. Default: whoever paid"`
	Ref           string     `json:"ref,omitempty" maxLength:"200"`
	Until         *time.Time `json:"until,omitempty" doc:"When it closes. Default: the offer's lasts from when it was paid"`
}

// bring makes an order of a sale that Stripe knows, without telling anybody.
func (m *Module) bring(ctx context.Context, project string, s *manifest.Payments, in Import) (*Order, error) {
	of, ok := s.Offers[in.Offer]
	if !ok {
		return nil, api.NewProblem(http.StatusNotFound, "not_found", "no offer "+in.Offer)
	}
	n := 0
	for _, x := range []string{in.Session, in.PaymentIntent, in.Subscription} {
		if x != "" {
			n++
		}
	}
	if n != 1 {
		return nil, refuse("give one of session, paymentIntent and subscription")
	}
	a, err := hooks.SettleAccount(ctx, project, s.Account, s.Test)
	if err != nil {
		return nil, noAccount(err, s.Account, s.Test)
	}
	have, err := m.store.find(ctx, project, `($2 <> '' AND o.session = $2) OR ($3 <> '' AND o.intent = $3) OR ($4 <> '' AND o.subscription = $4)`, in.Session, in.PaymentIntent, in.Subscription)
	if err != nil {
		return nil, err
	}
	if len(have) > 0 {
		return m.settle(ctx, project, have[0].ID)
	}
	now := m.now().UTC()
	o := &Order{ID: ids.NewAt("order", now), Account: a.Source, Live: a.Live, Offer: in.Offer, Name: offerName(in.Offer, of), Gives: offerGives(in.Offer, of), Lasts: of.Lasts, Until: in.Until,
		Quantity: 1, Email: cleanEmail(in.Email), For: in.For, Ref: in.Ref, Host: sitepage.MainHost(ctx, m.p, m.sites, project), back: "/", Status: "open", CreatedAt: now,
		session: in.Session, Intent: in.PaymentIntent, Subscription: in.Subscription}
	if _, err := m.ask(ctx, project, o); err != nil { // before anything is written
		return nil, err
	}
	if err := m.store.create(ctx, project, o, ""); err != nil {
		return nil, err
	}
	return m.settle(ctx, project, o.ID)
}

// RegisterAPI adds the commands.
func (m *Module) RegisterAPI(a huma.API, p *platform.Platform) {
	const tag = "payments"
	type projectIn struct {
		Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project"`
	}
	type orderIn struct {
		Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project"`
		Order   string `path:"order" pattern:"^order_[0-9A-Z]{26}$" doc:"Order id (order_...)"`
	}
	type orderOut struct{ Body *Order }
	ready := func() error {
		if m.store == nil {
			pb := api.NewProblem(409, "precondition", "payments run on a Tiffin box; this server was started without --box")
			pb.Hint = "use a box: tiffin up"
			return pb
		}
		return nil
	}
	selling := func(ctx context.Context, scope tokens.Scope, project string) (*manifest.Payments, error) {
		if err := ready(); err != nil {
			return nil, err
		}
		if err := api.PrincipalFrom(ctx).Require(scope, project); err != nil {
			return nil, err
		}
		if _, res, err := p.DB.Load(ctx, project); err != nil || len(res) == 0 {
			return nil, api.NewProblem(404, "not_found", "no project "+project)
		}
		return m.spec(ctx, project)
	}
	must := func(ctx context.Context, scope tokens.Scope, project string) (*manifest.Payments, error) {
		s, err := selling(ctx, scope, project)
		if err == nil && s == nil {
			pb := api.NewProblem(409, "precondition", project+" sells nothing yet")
			pb.Hint = `add services: { payments: { offers: { pack: { price: "29 USD" } } } } to tiffin.config.ts`
			err = pb
		}
		return s, err
	}
	audit := func(ctx context.Context, action, subject string, more map[string]any) {
		pr := api.PrincipalFrom(ctx)
		if more == nil {
			more = map[string]any{}
		}
		more["session"] = pr.Session
		_ = p.DB.Audit(ctx, pr.TokenID, action, subject, more)
	}
	known := func(ctx context.Context, project, id string) (*Order, error) {
		o, err := m.store.order(ctx, project, id)
		if errors.Is(err, errNoOrder) {
			err = api.NewProblem(404, "not_found", "no order "+id)
		}
		if err == nil {
			o.Open = o.open(m.now(), m.grace(ctx, project))
		}
		return o, err
	}

	co := api.Outbound(api.Op("payments-connect", http.MethodPost, "/v1/payments/accounts", "payments connect", api.RiskWrite, "Connect a Stripe account",
		"Keeps a Stripe API key on the box, encrypted, and makes the webhook endpoint in Stripe itself. Do this once: every project on the box can then sell. "+
			"The command asks for the key, so it stays out of your shell's history. A key that starts with rk_test_ or sk_test_ connects the account's test mode beside it. "+
			"Another key for the same account replaces the old one. A second Stripe account needs a --name, which a project's config gives as payments.account. "+
			"A restricted key needs "+strings.Join(Permissions, ", ")+". Needs a key for the whole box.", tag))
	co.Errors = append(co.Errors, 409, 422, 502)
	huma.Register(a, co, api.Wrap(func(ctx context.Context, in *struct {
		Body struct {
			Name        string `json:"name,omitempty" pattern:"^[a-z][a-z0-9-]{0,33}$" doc:"What to call the account. Default: the first one's name, or stripe"`
			Key         string `json:"key,omitempty" maxLength:"255" doc:"The API key"`
			FromProject string `json:"fromProject,omitempty" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Instead of key: copy it from this project's secret named fromSecret, inside the box"`
			FromSecret  string `json:"fromSecret,omitempty" pattern:"^[A-Za-z_][A-Za-z0-9_]{0,99}$" doc:"The secret's name in fromProject"`
			Existing    string `json:"existing,omitempty" pattern:"^[a-z][a-z0-9-]{0,33}$" doc:"Instead of key: sell through this shared Stripe source, which has its key and webhook endpoint already"`
		}
	}) (*struct{ Body AccountInfo }, error) {
		if err := ready(); err != nil {
			return nil, err
		}
		pr := api.PrincipalFrom(ctx)
		if err := pr.RequireBox(tokens.ScopeApplyReversible); err != nil {
			return nil, err
		}
		b := in.Body
		if b.Existing != "" {
			if err := hooks.UseForSales(ctx, b.Existing); err != nil {
				return nil, err
			}
			audit(ctx, "payments.connect", b.Existing, nil)
			l, err := m.accounts(ctx)
			for _, x := range l {
				if x.Name == b.Existing && x.Live {
					if a, err := hooks.Account(ctx, b.Existing); err == nil {
						x.Lacks = m.lacks(ctx, a)
					}
					return &struct{ Body AccountInfo }{x}, nil
				}
			}
			if err == nil && len(l) > 0 {
				return &struct{ Body AccountInfo }{l[0]}, nil
			}
			return nil, err
		}
		if b.FromProject != "" {
			if err := pr.Require(tokens.ScopeApplyReversible, b.FromProject); err != nil {
				return nil, err
			}
			all, err := p.Secrets.All(ctx, b.FromProject)
			if err != nil {
				return nil, err
			}
			if b.Key = all[b.FromSecret]; b.Key == "" {
				return nil, api.NewProblem(404, "not_found", "no secret "+b.FromSecret+" in "+b.FromProject)
			}
		}
		if b.Name == "" {
			_, first, err := hooks.Accounts(ctx)
			if err != nil {
				return nil, err
			}
			if b.Name = first; first == "" {
				b.Name = "stripe"
			}
		}
		got, err := hooks.ConnectStripe(ctx, b.Name, b.Key)
		if err != nil {
			return nil, said(err)
		}
		l, err := m.accounts(ctx)
		for _, x := range l {
			if x.Live == got.Live && x.Name == strings.TrimSuffix(got.Source, hooks.TestSuffix) {
				x.Lacks = m.lacks(ctx, got)
				return &struct{ Body AccountInfo }{x}, nil
			}
		}
		return &struct{ Body AccountInfo }{AccountInfo{Name: b.Name, Account: got.Account, Live: got.Live, Projects: []string{}}}, err
	}))

	huma.Register(a, api.Op("payments-accounts-list", http.MethodGet, "/v1/payments/accounts", "payments accounts", api.RiskRead, "List connected Stripe accounts",
		"The Stripe accounts projects can sell through, live and test mode apart, and which projects do.", tag),
		api.Wrap(func(ctx context.Context, _ *struct{}) (*struct{ Body []AccountInfo }, error) {
			if err := ready(); err != nil {
				return nil, err
			}
			pr := api.PrincipalFrom(ctx)
			if err := pr.Require(tokens.ScopeRead, ""); err != nil {
				return nil, err
			}
			l, err := m.accounts(ctx)
			for i := range l {
				seen := []string{}
				for _, x := range l[i].Projects {
					if pr.CanProject(x) {
						seen = append(seen, x)
					}
				}
				l[i].Projects = seen
			}
			return &struct{ Body []AccountInfo }{l}, err
		}))

	huma.Register(a, api.Outbound(api.Op("payments-status", http.MethodGet, "/v1/projects/{project}/payments", "payments status", api.RiskRead, "Show what a project sells",
		"The offers, the Stripe account they are sold through, whether real cards are charged, how much was sold, and what is in the way.", tag)),
		api.Wrap(func(ctx context.Context, in *projectIn) (*struct{ Body Status }, error) {
			s, err := selling(ctx, tokens.ScopeRead, in.Project)
			if err != nil {
				return nil, err
			}
			out := Status{Offers: []OfferInfo{}, Problems: []string{}}
			if out.Sold, out.Members, err = m.store.counts(ctx, in.Project); err != nil {
				return nil, err
			}
			if s == nil {
				return &struct{ Body Status }{out}, nil
			}
			acct, problems := m.problems(ctx, in.Project, s)
			out.Problems, out.Live, out.Notify = problems, acct.Live, s.Notify
			out.Account = strings.TrimSuffix(acct.Source, hooks.TestSuffix)
			out.Selling = acct.Source != ""
			if h := sitepage.MainHost(ctx, m.p, m.sites, in.Project); h != "" {
				out.Restore = "https://" + h + basePath + "/restore"
			}
			st, _ := m.catalogState(ctx, in.Project, acct)
			for k, o := range s.Offers {
				out.Offers = append(out.Offers, OfferInfo{Key: k, Name: offerName(k, o), Price: o.Price, Lasts: o.Lasts, Gives: offerGives(k, o), Server: o.Server || o.Price == manifest.PriceAny, Stripe: st.Items[k].Price})
			}
			sort.Slice(out.Offers, func(i, j int) bool { return out.Offers[i].Key < out.Offers[j].Key })
			return &struct{ Body Status }{out}, nil
		}))

	huma.Register(a, api.Untrusted(api.Op("payments-orders", http.MethodGet, "/v1/projects/{project}/payments/orders", "payments orders", api.RiskRead, "List a project's orders",
		"The latest orders, newest first. --find takes an email address, who it is for, the site's own ref, an order id or a Stripe id. Checkouts nobody paid are left out unless --all.", tag)),
		api.Wrap(func(ctx context.Context, in *struct {
			Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project"`
			Find    string `query:"find" maxLength:"200" doc:"An email address, for, ref, order id or Stripe id"`
			All     bool   `query:"all" doc:"Unpaid checkouts too"`
			Limit   int    `query:"limit" minimum:"1" maximum:"500" default:"50"`
		}) (*struct{ Body []*Order }, error) {
			if _, err := selling(ctx, tokens.ScopeRead, in.Project); err != nil {
				return nil, err
			}
			find := strings.TrimSpace(in.Find)
			l, err := m.store.find(ctx, in.Project, `($2 OR o.status = 'paid') AND ($3 = '' OR o.email = lower($3) OR $3 IN (o.uid, o.subject, o.ref, o.session, o.intent, o.subscription, o.customer)) ORDER BY o.id DESC LIMIT $4`, in.All, find, in.Limit)
			if err != nil {
				return nil, err
			}
			grace := m.grace(ctx, in.Project)
			for _, o := range l {
				o.Open = o.open(m.now(), grace)
			}
			if l == nil {
				l = []*Order{}
			}
			return &struct{ Body []*Order }{l}, nil
		}))

	huma.Register(a, api.Outbound(api.Untrusted(api.Op("payments-check", http.MethodPost, "/v1/projects/{project}/payments/orders/{order}/check", "payments check", api.RiskWrite, "Compare an order with Stripe now",
		"Reads the sale from Stripe and writes the order as it is there. The box does this by itself after every event and once a day.", tag))),
		api.Wrap(func(ctx context.Context, in *orderIn) (*orderOut, error) {
			if _, err := selling(ctx, tokens.ScopeApplyReversible, in.Project); err != nil {
				return nil, err
			}
			if _, err := known(ctx, in.Project, in.Order); err != nil {
				return nil, err
			}
			o, err := m.settle(ctx, in.Project, in.Order)
			return &orderOut{o}, said(err)
		}))

	rf := api.Outbound(api.Op("payments-refund", http.MethodPost, "/v1/projects/{project}/payments/orders/{order}/refund", "payments refund", api.RiskDestructive, "Refund an order",
		"Gives the buyer their money back through the Stripe account that took it. All of it closes what the order opened; a part (--amount) leaves it open. "+
			"For a subscription it is the latest payment, and the subscription goes on: tiffin payments end stops it.", tag))
	huma.Register(a, rf, api.Wrap(func(ctx context.Context, in *struct {
		Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project"`
		Order   string `path:"order" pattern:"^order_[0-9A-Z]{26}$" doc:"Order id (order_...)"`
		Body    struct {
			Amount *int64 `json:"amount,omitempty" minimum:"1" doc:"In the currency's smallest unit: 500 is $5. Default: all that is left"`
		}
	}) (*orderOut, error) {
		if _, err := selling(ctx, tokens.ScopeApplyIrreversible, in.Project); err != nil {
			return nil, err
		}
		o, err := known(ctx, in.Project, in.Order)
		if err != nil {
			return nil, err
		}
		if o, err = m.refund(ctx, in.Project, o, in.Body.Amount); err != nil {
			return nil, said(err)
		}
		audit(ctx, "payments.refund", in.Project, map[string]any{"order": in.Order, "amount": in.Body.Amount})
		return &orderOut{o}, nil
	}))

	huma.Register(a, api.Outbound(api.Op("payments-end", http.MethodPost, "/v1/projects/{project}/payments/orders/{order}/end", "payments end", api.RiskDestructive, "Close an order now",
		"What the order opened closes at once. A subscription is cancelled in Stripe too. No money goes back: tiffin payments refund does that.", tag)),
		api.Wrap(func(ctx context.Context, in *orderIn) (*orderOut, error) {
			if _, err := selling(ctx, tokens.ScopeApplyIrreversible, in.Project); err != nil {
				return nil, err
			}
			o, err := known(ctx, in.Project, in.Order)
			if err != nil {
				return nil, err
			}
			if o, err = m.end(ctx, in.Project, o); err != nil {
				return nil, said(err)
			}
			audit(ctx, "payments.end", in.Project, map[string]any{"order": in.Order})
			return &orderOut{o}, nil
		}))

	huma.Register(a, api.Op("payments-give", http.MethodPost, "/v1/projects/{project}/payments/orders", "payments give", api.RiskWrite, "Open an offer for somebody without a payment",
		"For a friend, a reviewer or a mistake put right. With --email, whoever has that address gets in with a link from the restore page or by signing in with it.", tag),
		api.Wrap(func(ctx context.Context, in *struct {
			Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project"`
			Body    struct {
				Offer string     `json:"offer"`
				Email string     `json:"email,omitempty" maxLength:"254"`
				For   string     `json:"for,omitempty" maxLength:"200" doc:"user:<id>, or the site's own, such as firm:12"`
				Until *time.Time `json:"until,omitempty" doc:"When it closes. Default: as if it was bought now"`
			}
		}) (*orderOut, error) {
			s, err := must(ctx, tokens.ScopeApplyReversible, in.Project)
			if err != nil {
				return nil, err
			}
			b := in.Body
			if (b.Email == "") == (b.For == "") {
				return nil, refuse("say who it is for: email or for")
			}
			if b.Email != "" {
				if _, err := mail.ParseAddress(b.Email); err != nil {
					return nil, refuse("%s is not an email address", b.Email)
				}
			}
			o, err := m.give(ctx, in.Project, s, b.Offer, b.Email, b.For, b.Until)
			if err != nil {
				return nil, err
			}
			audit(ctx, "payments.give", in.Project, map[string]any{"order": o.ID, "offer": b.Offer})
			return &orderOut{o}, nil
		}))

	huma.Register(a, api.Op("payments-resend", http.MethodPost, "/v1/projects/{project}/payments/resend", "payments resend", api.RiskWrite, "Tell the site about its sales again",
		"Sends the notices of --since (or one --order) to the site's notify path once more, each with the id it had. For after its database was restored to an earlier day.", tag),
		api.Wrap(func(ctx context.Context, in *struct {
			Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project"`
			Body    struct {
				Since *time.Time `json:"since,omitempty" doc:"From when"`
				Order string     `json:"order,omitempty" doc:"One order's only"`
			}
		}) (*struct {
			Body struct {
				Notices int64 `json:"notices"`
			}
		}, error) {
			s, err := must(ctx, tokens.ScopeApplyReversible, in.Project)
			if err != nil {
				return nil, err
			}
			if s.Notify == "" {
				return nil, refuse("the config has no payments.notify path to tell")
			}
			if in.Body.Since == nil && in.Body.Order == "" {
				return nil, refuse("give since or order")
			}
			since := time.Unix(0, 0)
			if in.Body.Since != nil {
				since = *in.Body.Since
			}
			out := &struct {
				Body struct {
					Notices int64 `json:"notices"`
				}
			}{}
			if out.Body.Notices, err = m.store.again(ctx, in.Project, since, in.Body.Order, m.now()); err != nil {
				return nil, err
			}
			m.wake()
			return out, nil
		}))

	huma.Register(a, api.Outbound(api.Op("payments-import", http.MethodPost, "/v1/projects/{project}/payments/import", "payments import", api.RiskWrite, "Bring in a sale made before",
		"For a site that sold through its own code: takes over a Checkout Session, payment or subscription that Stripe has, on the account the project sells through. "+
			"The buyer keeps what they paid for and nobody is written to. Safe to run again.", tag)),
		api.Wrap(func(ctx context.Context, in *struct {
			Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project"`
			Body    Import
		}) (*orderOut, error) {
			s, err := must(ctx, tokens.ScopeApplyReversible, in.Project)
			if err != nil {
				return nil, err
			}
			o, err := m.bring(ctx, in.Project, s, in.Body)
			if err != nil {
				return nil, said(err)
			}
			audit(ctx, "payments.import", in.Project, map[string]any{"order": o.ID})
			return &orderOut{o}, nil
		}))
}

func (m *Module) accounts(ctx context.Context) ([]AccountInfo, error) {
	l, first, err := hooks.Accounts(ctx)
	out := []AccountInfo{}
	if err != nil {
		return out, err
	}
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return out, err
	}
	for _, a := range l {
		x := AccountInfo{Name: strings.TrimSuffix(a.Source, hooks.TestSuffix), Account: a.Account, Live: a.Live, Key: a.Key, Projects: []string{}}
		x.First = x.Name == first
		for _, pr := range projects {
			if s, err := m.spec(ctx, pr); err == nil && s != nil && hooks.AccountOf(ctx, pr) == a.Source {
				x.Projects = append(x.Projects, pr)
			}
		}
		out = append(out, x)
	}
	return out, nil
}
