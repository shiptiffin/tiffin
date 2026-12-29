package payments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// The offers as Stripe has them: a product each, and a price that never
// changes. Another amount makes another price, and whoever subscribed at the
// old one keeps it. What was made is remembered in KV; when that is lost it is
// found again by the ids and lookup keys given here.

// item is an offer ready to sell.
type item struct {
	Key      string
	Offer    manifest.Offer
	Name     string
	Gives    []string
	Product  string // Stripe's ids
	Price    string // "" when the amount comes with each sale
	Amount   int64
	Currency string
	Every    string
	Count    int
}

// made is what KV remembers of an offer.
type made struct {
	Of       string `json:"of"` // a hash of what it was made from
	Product  string `json:"product"`
	Price    string `json:"price,omitempty"`
	Amount   int64  `json:"amount,omitempty"`
	Currency string `json:"currency,omitempty"`
	Every    string `json:"every,omitempty"`
	Count    int    `json:"count,omitempty"`
}

type catalogState struct {
	Source string          `json:"source"`
	Items  map[string]made `json:"items"`
	Portal made            `json:"portal"`
}

// catalogKey: each account a project sold through has its own, as members of
// the one before still need their page.
func catalogKey(project, source string) string { return "catalog/" + project + "/" + source }

func (m *Module) catalogState(ctx context.Context, project string, a hooks.StripeAccount) (catalogState, error) {
	st := catalogState{}
	b, ok, err := m.p.DB.KVGet(ctx, kvNS, catalogKey(project, a.Source))
	if err != nil {
		return st, err
	}
	if ok {
		_ = json.Unmarshal(b, &st)
	}
	if st.Source != a.Source || st.Items == nil {
		st = catalogState{Source: a.Source, Items: map[string]made{}}
	}
	return st, nil
}

func (m *Module) saveCatalog(ctx context.Context, project string, st catalogState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return m.p.DB.KVPut(ctx, kvNS, catalogKey(project, st.Source), b)
}

func hashOf(parts ...any) string {
	b, _ := json.Marshal(parts)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])[:16]
}

// offerName is what buyers see: the config's name, or the key in words.
func offerName(key string, o manifest.Offer) string {
	if o.Name != "" {
		return o.Name
	}
	r := []rune(strings.ReplaceAll(key, "-", " "))
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func offerGives(key string, o manifest.Offer) []string {
	if len(o.Gives) == 0 {
		return []string{key}
	}
	return o.Gives
}

// catalog makes what Stripe lacks of the offers and gives them all.
func (m *Module) catalog(ctx context.Context, project string, s *manifest.Payments, a hooks.StripeAccount) (map[string]item, error) {
	m.catMu.Lock()
	defer m.catMu.Unlock()
	uid, err := m.p.DB.ProjectUID(ctx, project)
	if err != nil {
		return nil, err
	}
	st, err := m.catalogState(ctx, project, a)
	if err != nil {
		return nil, err
	}
	brand := m.brand(ctx, project, s)
	c := stripeapi.New(a.Key)
	out, changed := map[string]item{}, false
	keys := make([]string, 0, len(s.Offers))
	for k := range s.Offers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		o := s.Offers[key]
		price, err := manifest.ParsePrice(o.Price)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		statement := ""
		if price.Every != "" {
			statement = brand.Statement
		}
		of := hashOf(o.Price, offerName(key, o), o.Description, brand.Icon, statement)
		got, ok := st.Items[key]
		if !ok || got.Of != of {
			if price.Stripe != "" {
				got, err = readPrice(ctx, c, price.Stripe)
			} else {
				got, err = makeOffer(ctx, c, uid, key, o, price, brand.Icon, statement)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			got.Of = of
			st.Items[key], changed = got, true
			if err := m.saveCatalog(ctx, project, st); err != nil { // each at once: the next may fail
				return nil, err
			}
		}
		if got.Every == "" && o.Trial != "" {
			return nil, fmt.Errorf("%s: only a price that repeats can start with a trial", key)
		}
		if got.Every != "" && o.Lasts != "" {
			return nil, fmt.Errorf("%s: %s repeats, and stays open while it is paid; leave lasts out", key, o.Price)
		}
		out[key] = item{Key: key, Offer: o, Name: offerName(key, o), Gives: offerGives(key, o), Product: got.Product, Price: got.Price, Amount: got.Amount, Currency: got.Currency, Every: got.Every, Count: got.Count}
	}
	for k := range st.Items {
		if _, ok := s.Offers[k]; !ok {
			delete(st.Items, k)
			changed = true
		}
	}
	if changed {
		return out, m.saveCatalog(ctx, project, st)
	}
	return out, nil
}

type stripePrice struct {
	ID         string `json:"id"`
	Active     bool   `json:"active"`
	Currency   string `json:"currency"`
	UnitAmount *int64 `json:"unit_amount"`
	Product    string `json:"product"`
	Recurring  *struct {
		Interval  string `json:"interval"`
		Count     int    `json:"interval_count"`
		UsageType string `json:"usage_type"`
	} `json:"recurring"`
}

func (p stripePrice) made() made {
	d := made{Product: p.Product, Price: p.ID, Currency: p.Currency}
	if p.UnitAmount != nil {
		d.Amount = *p.UnitAmount
	}
	if p.Recurring != nil {
		d.Every, d.Count = p.Recurring.Interval, p.Recurring.Count
	}
	return d
}

func readPrice(ctx context.Context, c *stripeapi.Client, id string) (made, error) {
	var p stripePrice
	if err := c.Do(ctx, http.MethodGet, "/v1/prices/"+url.PathEscape(id), nil, &p); err != nil {
		return made{}, err
	}
	if !p.Active {
		return made{}, fmt.Errorf("%s is archived in Stripe", id)
	}
	if p.UnitAmount == nil || p.Recurring != nil && p.Recurring.UsageType == "metered" {
		return made{}, fmt.Errorf("%s has no fixed amount", id)
	}
	return p.made(), nil
}

// makeOffer makes (or finds again) an offer's product and price.
func makeOffer(ctx context.Context, c *stripeapi.Client, uid, key string, o manifest.Offer, price manifest.Price, icon, statement string) (made, error) {
	id := "tiffin_" + strings.ReplaceAll(uid, "-", "") + "_" + key
	f := url.Values{"name": {offerName(key, o)}, "description": {o.Description}, "metadata[app]": {hooks.Tag(uid)}, "metadata[offer]": {key}, "active": {"true"}}
	if icon != "" {
		f.Set("images[0]", icon)
	}
	if statement != "" {
		f.Set("statement_descriptor", statement)
	}
	err := c.Do(ctx, http.MethodPost, "/v1/products/"+id, f, nil)
	if se := (*stripeapi.Error)(nil); asStripe(err, &se) && se.Missing() {
		f.Set("id", id)
		if o.Description == "" {
			f.Del("description")
		}
		err = c.Do(ctx, http.MethodPost, "/v1/products", f, nil)
	}
	if err != nil {
		return made{}, err
	}
	if price.Any {
		return made{Product: id}, nil
	}
	// The amount is in the key, so a price that was used before comes back
	// when the offer goes back to it.
	lookup := fmt.Sprintf("%s:%s:%d%s", id, price.Currency, price.Amount, everyText(price.Every, price.Count))
	var found struct {
		Data []stripePrice `json:"data"`
	}
	if err := c.Do(ctx, http.MethodGet, "/v1/prices", url.Values{"lookup_keys[]": {lookup}, "active": {"true"}, "limit": {"1"}}, &found); err != nil {
		return made{}, err
	}
	if len(found.Data) > 0 {
		return found.Data[0].made(), nil
	}
	q := url.Values{"product": {id}, "currency": {price.Currency}, "unit_amount": {strconv.FormatInt(price.Amount, 10)}, "lookup_key": {lookup}, "metadata[app]": {hooks.Tag(uid)}}
	if price.Every != "" {
		q.Set("recurring[interval]", price.Every)
		q.Set("recurring[interval_count]", strconv.Itoa(price.Count))
	}
	var p stripePrice
	if err := c.Once(ctx, "/v1/prices", "price:"+lookup, q, &p); err != nil {
		return made{}, err
	}
	return p.made(), nil
}

func everyText(every string, count int) string {
	if every == "" {
		return ""
	}
	return ":" + strconv.Itoa(count) + every
}

// brand is how the project looks to a buyer.
type brand struct {
	Name, Icon, Color, Statement string
	Host                         string
}

func (m *Module) brand(ctx context.Context, project string, s *manifest.Payments) brand {
	b := brand{Name: s.Name, Color: s.Color, Statement: strings.ToUpper(s.Statement), Host: m.mainHost(ctx, project)}
	if b.Name == "" {
		if _, res, err := m.p.DB.Load(ctx, project); err == nil {
			var t struct {
				Title string `json:"title"`
			}
			_ = json.Unmarshal(res[change.KindProject].Spec, &t)
			b.Name = t.Title
		}
	}
	if b.Name == "" {
		b.Name = offerName(project, manifest.Offer{})
	}
	if s.Icon != "" && b.Host != "" {
		b.Icon = "https://" + b.Host + s.Icon
	}
	return b
}

// portal makes the settings of Stripe's page for subscribers: pay with another
// card, see invoices, cancel at the end of the period, and move between the
// project's offers that give the same.
func (m *Module) portal(ctx context.Context, project string, a hooks.StripeAccount, items map[string]item, b brand, gives []string) (string, error) {
	m.catMu.Lock()
	defer m.catMu.Unlock()
	st, err := m.catalogState(ctx, project, a)
	if err != nil {
		return "", err
	}
	products := map[string][]string{}
	for _, it := range items {
		if it.Every != "" && it.Price != "" && !it.Offer.Server && strings.Join(it.Gives, ",") == strings.Join(gives, ",") {
			products[it.Product] = append(products[it.Product], it.Price)
		}
	}
	f := url.Values{
		"business_profile[headline]":                                    {b.Name},
		"features[payment_method_update][enabled]":                      {"true"},
		"features[invoice_history][enabled]":                            {"true"},
		"features[customer_update][enabled]":                            {"true"},
		"features[customer_update][allowed_updates][]":                  {"email", "address", "tax_id"},
		"features[subscription_cancel][enabled]":                        {"true"},
		"features[subscription_cancel][mode]":                           {"at_period_end"},
		"features[subscription_cancel][cancellation_reason][enabled]":   {"true"},
		"features[subscription_cancel][cancellation_reason][options][]": {"too_expensive", "missing_features", "switched_service", "unused", "other"},
	}
	ids, n := make([]string, 0, len(products)), 0
	for id, prices := range products {
		sort.Strings(prices)
		ids, n = append(ids, id), n+len(prices)
	}
	sort.Strings(ids)
	if n > 1 {
		f.Set("features[subscription_update][enabled]", "true")
		f.Set("features[subscription_update][default_allowed_updates][]", "price")
		f.Set("features[subscription_update][proration_behavior]", "always_invoice")
		for i, id := range ids {
			f.Set(fmt.Sprintf("features[subscription_update][products][%d][product]", i), id)
			f[fmt.Sprintf("features[subscription_update][products][%d][prices][]", i)] = products[id]
		}
	}
	of := hashOf(f)
	if st.Portal.Of == of {
		return st.Portal.Product, nil
	}
	var made struct {
		ID string `json:"id"`
	}
	c := stripeapi.New(a.Key)
	if err := c.Once(ctx, "/v1/billing_portal/configurations", "portal:"+project+":"+a.Source+":"+of+":"+strconv.FormatInt(m.now().Unix()/3600, 10), f, &made); err != nil {
		return "", err
	}
	st.Portal.Of, st.Portal.Product = of, made.ID
	return made.ID, m.saveCatalog(ctx, project, st)
}

// closes is when what is paid now closes (nil: never).
func (o *Order) closes(from time.Time) *time.Time {
	if o.Until != nil {
		return o.Until
	}
	if o.Lasts == "" {
		return nil
	}
	s, err := manifest.ParseSpan(o.Lasts)
	if err != nil {
		return nil
	}
	t := s.After(from)
	return &t
}
