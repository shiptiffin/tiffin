package payments

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/ids"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// Terms are what a site's own server may set for one sale. A plain form sets
// none of them.
type Terms struct {
	Amount   string     `json:"amount,omitempty"`   // for an offer priced "any": "12.50 USD"
	Name     string     `json:"name,omitempty"`     // for an offer priced "any": what buyers see
	Until    *time.Time `json:"until,omitempty"`    // when what it opens closes
	Quantity int64      `json:"quantity,omitempty"` //
	TrialEnd *time.Time `json:"trialEnd,omitempty"` // the first charge is then
	Ref      string     `json:"ref,omitempty"`      // the site's own id, handed back
	Again    bool       `json:"again,omitempty"`    // sell it to somebody who has it
	Codes    *bool      `json:"codes,omitempty"`    // promotion codes
	Tax      bool       `json:"tax,omitempty"`      // Stripe works out and adds tax
	Address  bool       `json:"address,omitempty"`  // ask for a billing address
	Locale   string     `json:"locale,omitempty"`   // the payment page's language
	Message  string     `json:"message,omitempty"`  // the line above the button
}

// buyer is who a checkout is for, and where it began.
type buyer struct {
	asker
	Mail   string // to fill in: the signed-in address, verified or not
	Remind bool   // they ticked that they want an email should they not finish
	Host   string
	Back   string // a path on Host
}

// sale is what came of asking to buy.
type sale struct {
	URL   string // where to send the buyer
	Order *Order // nil when nothing new is sold
	State string // checkout, have (they have it already), manage (they subscribe already), clearing (they paid, the bank is busy)
}

func refuse(format string, a ...any) error {
	return api.NewProblem(http.StatusUnprocessableEntity, "validation", fmt.Sprintf(format, a...))
}

// localPath keeps a path on the site itself, "/" for anything else.
func localPath(s string) string { return sitepage.Path(s, basePath) }

// sell starts a checkout, or finds that there is nothing to sell.
func (m *Module) sell(ctx context.Context, project string, s *manifest.Payments, key string, b buyer, t Terms) (*sale, error) {
	o, ok := s.Offers[key]
	if !ok {
		return nil, api.NewProblem(http.StatusNotFound, "not_found", "nothing called "+strconv.Quote(key)+" is for sale")
	}
	a, err := hooks.SettleAccount(ctx, project, s.Account, s.Test)
	if err != nil {
		return nil, noAccount(err, s.Account, s.Test)
	}
	items, err := m.catalog(ctx, project, s, a)
	if err != nil {
		return nil, err
	}
	it := items[key]
	if err := it.price(o, t); err != nil {
		return nil, err
	}
	now := m.now().UTC()
	if t.Until != nil && !t.Until.After(now) {
		return nil, refuse("until has passed")
	}
	if t.Until != nil && it.Every != "" {
		return nil, refuse("%s repeats: it stays open while it is paid, so until does not go with it", key)
	}
	if t.TrialEnd != nil && (it.Every == "" || t.TrialEnd.Before(now.Add(48*time.Hour))) {
		return nil, refuse("trialEnd is for an offer that repeats, and at least two days away")
	}
	b.Back = localPath(b.Back)
	if t.Quantity == 0 {
		t.Quantity = 1
	}
	if !o.Again && !t.Again {
		if done, err := m.haveAlready(ctx, project, s, a, items, it, b, t); done != nil || err != nil {
			return done, err
		}
	}
	terms := hashOf(it.Price, it.Amount, it.Currency, it.Every, it.Count, it.Name, a.Source, b.Subject, b.Host, b.Back, t)
	if b.Remind = b.Remind && b.Mail != ""; b.Remind {
		terms = hashOf(terms, b.Mail)
	}
	if w, err := m.store.waiting(ctx, project, b.asker, terms, now); err != nil {
		return nil, err
	} else if w != nil {
		return &sale{URL: w.sessionURL, Order: w, State: "checkout"}, nil
	}
	total := it.Amount * t.Quantity
	order := &Order{ID: ids.NewAt("order", now), Account: a.Source, Live: a.Live, Offer: key, Name: it.Name, Gives: it.Gives, Price: it.Price, Every: it.Every, Count: it.Count, Lasts: o.Lasts,
		Until: t.Until, Quantity: t.Quantity, Amount: &total, Currency: it.Currency, For: b.Subject, Ref: t.Ref, Host: b.Host, back: b.Back, terms: terms, Status: "open", CreatedAt: now}
	if order.remind = b.Remind; b.Remind {
		order.Email = b.Mail
	}
	order.nextCheck = order.checkNext(now)
	if err := m.store.create(ctx, project, order, b.Browser); err != nil {
		return nil, err
	}
	uid, err := m.p.DB.ProjectUID(ctx, project)
	if err != nil {
		return nil, err
	}
	f, err := m.sessionForm(ctx, project, uid, s, a, it, order, b, t)
	if err != nil {
		return nil, err
	}
	var made struct {
		ID      string `json:"id"`
		URL     string `json:"url"`
		Expires int64  `json:"expires_at"`
	}
	// Where an unfinished checkout sets off an email, Stripe asks for the yes.
	// It does so for accounts in some countries and refuses for others.
	const consent = "consent_collection[promotions]"
	if !b.Remind && m.nudges(ctx, project, key) {
		f.Set(consent, "auto")
	}
	c, se := stripeapi.New(a.Key), (*stripeapi.Error)(nil)
	err = c.Once(ctx, "/v1/checkout/sessions", "checkout:"+order.ID, f, &made)
	if f.Has(consent) && asStripe(err, &se) && se.Status == http.StatusBadRequest {
		f.Del(consent)
		err = c.Once(ctx, "/v1/checkout/sessions", "checkout:"+order.ID+":2", f, &made)
	}
	if err != nil {
		return nil, err
	}
	order.session, order.sessionURL, order.sessionEnds = made.ID, made.URL, unix(made.Expires)
	if err := m.store.started(ctx, project, order); err != nil {
		return nil, err
	}
	return &sale{URL: made.URL, Order: order, State: "checkout"}, nil
}

// nudges: the project's mailroom writes to who leaves this offer unpaid.
func (m *Module) nudges(ctx context.Context, project, offer string) bool {
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return false
	}
	var room manifest.Mailroom
	if r, ok := res[change.KindService+"/mailroom"]; !ok || json.Unmarshal(r.Spec, &room) != nil {
		return false
	}
	for _, e := range room.Emails {
		if e.Abandons == offer {
			return true
		}
	}
	return false
}

// price puts in the amount the site set, where the offer leaves it open.
func (it *item) price(o manifest.Offer, t Terms) error {
	open := o.Price == manifest.PriceAny
	if !open {
		if t.Amount != "" || t.Name != "" {
			return refuse("%s has its price and name in the config; only an offer priced %q takes them here", it.Key, manifest.PriceAny)
		}
		return nil
	}
	p, err := manifest.ParsePrice(t.Amount)
	if err != nil || p.Any || p.Stripe != "" {
		return refuse(`%s is priced for each sale: pass amount, such as "12.50 USD"`, it.Key)
	}
	it.Amount, it.Currency, it.Every, it.Count = p.Amount, p.Currency, p.Every, p.Count
	if t.Name != "" {
		it.Name = t.Name
	}
	return nil
}

// haveAlready answers for a buyer who needs no checkout: they have it for
// good, or they subscribe to it and can change that.
func (m *Module) haveAlready(ctx context.Context, project string, s *manifest.Payments, a hooks.StripeAccount, items map[string]item, it item, b buyer, t Terms) (*sale, error) {
	mine, err := m.store.of(ctx, project, b.asker)
	if err != nil {
		return nil, err
	}
	now, forever := m.now(), 0
	for _, g := range it.Gives {
		for _, o := range mine {
			if o.Live != a.Live || !slices.Contains(o.Gives, g) || !o.open(now, true) {
				continue
			}
			if o.Subscription != "" {
				if o.Account != a.Source {
					items = nil // the plans are in another account than theirs
				}
				u, err := m.portalFor(ctx, project, s, items, o, b.Host, b.Back)
				if err != nil {
					return nil, err
				}
				return &sale{URL: u, State: "manage"}, nil
			}
			if o.ClosesAt == nil {
				forever++
				break
			}
		}
	}
	if forever == len(it.Gives) {
		return &sale{URL: "https://" + b.Host + b.Back, State: "have"}, nil
	}
	busy, err := m.store.ofStatus(ctx, project, b.asker, "clearing")
	if err != nil {
		return nil, err
	}
	for _, o := range busy {
		if o.Live == a.Live && slices.ContainsFunc(it.Gives, func(g string) bool { return slices.Contains(o.Gives, g) }) {
			return &sale{URL: "https://" + b.Host + basePath + "/done?" + url.Values{"order": {o.ID}, "session_id": {o.session}}.Encode(), State: "clearing"}, nil
		}
	}
	return nil, nil
}

// portalFor is Stripe's page for the subscriber of an order.
func (m *Module) portalFor(ctx context.Context, project string, s *manifest.Payments, items map[string]item, o *Order, host, back string) (string, error) {
	a, err := hooks.Account(ctx, o.Account)
	if err != nil {
		return "", noAccount(err, o.Account, false)
	}
	brand := m.brand(ctx, project, s)
	conf, err := m.portal(ctx, project, a, items, brand, o.Gives)
	if err != nil {
		return "", err
	}
	var made struct {
		URL string `json:"url"`
	}
	err = stripeapi.New(a.Key).Do(ctx, http.MethodPost, "/v1/billing_portal/sessions", url.Values{"customer": {o.Customer}, "configuration": {conf}, "return_url": {"https://" + host + localPath(back)}}, &made)
	return made.URL, err
}

func (m *Module) sessionForm(ctx context.Context, project, uid string, s *manifest.Payments, a hooks.StripeAccount, it item, o *Order, b buyer, t Terms) (url.Values, error) {
	look := m.brand(ctx, project, s)
	f := url.Values{
		"client_reference_id":             {o.ID},
		"line_items[0][quantity]":         {strconv.FormatInt(o.Quantity, 10)},
		"success_url":                     {"https://" + b.Host + basePath + "/done?order=" + o.ID + "&session_id={CHECKOUT_SESSION_ID}"},
		"cancel_url":                      {"https://" + b.Host + b.Back},
		"branding_settings[display_name]": {look.Name},
		"adaptive_pricing[enabled]":       {"false"},
	}
	if look.icon() != "" {
		f.Set("branding_settings[icon][type]", "url")
		f.Set("branding_settings[icon][url]", look.icon())
	}
	if look.Color != "" {
		f.Set("branding_settings[button_color]", look.Color)
	}
	if it.Offer.Price != manifest.PriceAny {
		f.Set("line_items[0][price]", it.Price)
	} else {
		f.Set("line_items[0][price_data][currency]", it.Currency)
		f.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(it.Amount, 10))
		if t.Name == "" {
			f.Set("line_items[0][price_data][product]", it.Product)
		} else {
			f.Set("line_items[0][price_data][product_data][name]", it.Name)
			f.Set("line_items[0][price_data][product_data][metadata][app]", hooks.Tag(uid))
		}
		if it.Every != "" {
			f.Set("line_items[0][price_data][recurring][interval]", it.Every)
			f.Set("line_items[0][price_data][recurring][interval_count]", strconv.Itoa(it.Count))
		}
	}
	meta := map[string]string{"app": hooks.Tag(uid), "order": o.ID, "offer": o.Offer}
	if id, ok := strings.CutPrefix(o.For, "user:"); ok {
		meta["tiffin_user"] = id // analytics joins the sale to the account's visits
	}
	on := "payment_intent_data"
	if it.Every != "" {
		on = "subscription_data"
		f.Set("mode", "subscription")
		switch {
		case t.TrialEnd != nil:
			f.Set("subscription_data[trial_end]", strconv.FormatInt(t.TrialEnd.Unix(), 10))
		case it.Offer.Trial != "" && t.TrialEnd == nil:
			mine, err := m.store.of(ctx, project, b.asker)
			if err != nil {
				return nil, err
			}
			had := slices.ContainsFunc(mine, func(x *Order) bool {
				return x.Subscription != "" && x.Live == o.Live && slices.ContainsFunc(o.Gives, func(g string) bool { return slices.Contains(x.Gives, g) })
			})
			if span, err := manifest.ParseSpan(it.Offer.Trial); err == nil && !had { // one trial each
				f.Set("subscription_data[trial_period_days]", strconv.Itoa(span.Days()))
			}
		}
	} else {
		f.Set("mode", "payment")
		f.Set("payment_intent_data[description]", look.Name+": "+it.Name)
		if look.Statement != "" {
			f.Set("payment_intent_data[statement_descriptor_suffix]", look.Statement)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(meta)) {
		f.Set("metadata["+k+"]", meta[k])
		f.Set(on+"[metadata]["+k+"]", meta[k])
	}
	customer := ""
	if b.Subject != "" {
		l, err := m.store.find(ctx, project, `o.source = $2 AND o.subject = $3 AND o.customer <> '' ORDER BY o.id DESC LIMIT 1`, a.Source, b.Subject)
		if err != nil {
			return nil, err
		}
		if len(l) > 0 {
			customer = l[0].Customer
		}
	}
	switch {
	case customer != "":
		f.Set("customer", customer)
		if t.Tax || t.Address {
			f.Set("customer_update[address]", "auto")
		}
	default:
		if b.Mail != "" {
			f.Set("customer_email", b.Mail)
		}
		if it.Every == "" {
			f.Set("customer_creation", "if_required")
		}
	}
	if codes := s.Codes; t.Codes == nil && codes || t.Codes != nil && *t.Codes {
		f.Set("allow_promotion_codes", "true")
	}
	if t.Tax {
		f.Set("automatic_tax[enabled]", "true")
	}
	if t.Address {
		f.Set("billing_address_collection", "required")
	}
	if t.Locale != "" {
		f.Set("locale", t.Locale)
	}
	if t.Message != "" {
		f.Set("custom_text[submit][message]", t.Message)
	}
	return f, nil
}

// goLink is where a buyer whose checkout the site's server made goes first:
// goOn counts it, gives the browser its cookie and sends it on.
func (m *Module) goLink(ctx context.Context, o *Order) (string, error) {
	mac, err := m.goMAC(ctx, o.ID)
	return "https://" + o.Host + basePath + "/go/" + o.ID + "." + mac, err
}

func (m *Module) goMAC(ctx context.Context, uid string) (string, error) {
	secret, err := m.boxSecret(ctx)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("go:" + uid))
	return hex.EncodeToString(h.Sum(nil))[:32], nil
}

// give opens an offer for somebody by hand, without Stripe.
func (m *Module) give(ctx context.Context, project string, s *manifest.Payments, key, email, subject string, until *time.Time) (*Order, error) {
	of, ok := s.Offers[key]
	if !ok {
		return nil, api.NewProblem(http.StatusNotFound, "not_found", "no offer "+strconv.Quote(key))
	}
	now := m.now().UTC()
	o := &Order{ID: ids.NewAt("order", now), Live: !s.Test, Offer: key, Name: offerName(key, of), Gives: offerGives(key, of), Lasts: of.Lasts, Until: until, Quantity: 1,
		Email: cleanEmail(email), For: subject, Host: sitepage.MainHost(ctx, m.p, m.sites, project), back: "/", Status: "open", CreatedAt: now}
	if err := m.store.create(ctx, project, o, ""); err != nil {
		return nil, err
	}
	return m.write(ctx, project, o.id, func(_ platdb.Tx, o *Order) (string, error) {
		o.Status, o.PaidAt, o.ClosesAt = "paid", &now, o.closes(now)
		return "hand", nil
	}, true)
}

// end closes an order by hand. A subscription is cancelled in Stripe first.
func (m *Module) end(ctx context.Context, project string, o *Order) (*Order, error) {
	if o.Subscription != "" && o.SubStatus != "canceled" {
		a, err := hooks.Account(ctx, o.Account)
		if err != nil {
			return nil, noAccount(err, o.Account, false)
		}
		if err := stripeapi.New(a.Key).Do(ctx, http.MethodDelete, "/v1/subscriptions/"+url.PathEscape(o.Subscription), nil, nil); err != nil {
			return nil, err
		}
		if o, err = m.settle(ctx, project, o.ID); err != nil {
			return nil, err
		}
	}
	now := m.now().UTC()
	return m.write(ctx, project, o.id, func(_ platdb.Tx, o *Order) (string, error) {
		if o.EndedAt == nil {
			o.EndedAt = &now
		}
		return "hand", nil
	}, true)
}

// refund gives money back: amount nil is all that is left of the payment (a
// subscription's latest).
func (m *Module) refund(ctx context.Context, project string, o *Order, amount *int64) (*Order, error) {
	if o.Account == "" || o.Status != "paid" {
		return nil, refuse("nothing was paid for %s", o.ID)
	}
	a, err := hooks.Account(ctx, o.Account)
	if err != nil {
		return nil, noAccount(err, o.Account, false)
	}
	c, intent := stripeapi.New(a.Key), o.Intent
	if o.Subscription != "" {
		if intent, err = latestCharge(ctx, c, o); err != nil {
			return nil, err
		}
	}
	if intent == "" {
		return nil, refuse("nothing was paid for %s", o.ID)
	}
	q := url.Values{"payment_intent": {intent}, "reason": {"requested_by_customer"}}
	key := fmt.Sprintf("refund:%s:%s:%d", o.ID, intent, o.Refunded)
	if amount != nil {
		q.Set("amount", strconv.FormatInt(*amount, 10))
		key += ":" + strconv.FormatInt(*amount, 10)
	}
	if err := c.Once(ctx, "/v1/refunds", key, q, nil); err != nil {
		if stripeapi.Denied(err) {
			p := api.NewProblem(http.StatusUnprocessableEntity, "precondition", err.Error())
			p.Hint = "give the key Refunds: Write in Stripe, or refund it there: https://dashboard.stripe.com/payments/" + intent
			return nil, p
		}
		return nil, err
	}
	return m.settle(ctx, project, o.ID)
}

// latestCharge is the payment of a subscription's newest charge.
func latestCharge(ctx context.Context, c *stripeapi.Client, o *Order) (intent string, err error) {
	err = charges(ctx, c, o.Subscription, o.Customer, *o.PaidAt, func(ch stripeCharge) error {
		if ch.Refunded >= ch.Amount {
			return nil
		}
		intent = ch.Intent
		return stripeapi.ErrStop
	})
	return intent, err
}
