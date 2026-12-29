package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Payments sells things on the project's site through Stripe: the box makes
// the checkout, keeps the orders and answers whether somebody has paid.
type Payments struct {
	// Account is a connected Stripe account by name (`tiffin payments
	// accounts list`). Default: the box's first one.
	Account string `json:"account,omitempty"`
	// Test sells in Stripe's test mode: no real card is charged.
	Test bool `json:"test,omitempty"`
	// Name is what buyers see on the payment page and in their email.
	// Default: the project's title.
	Name string `json:"name,omitempty"`
	// Icon is a square picture on the site, such as "/icon.png", for the payment page.
	Icon string `json:"icon,omitempty"`
	// Color is the button's color on the payment page, #rrggbb.
	Color string `json:"color,omitempty"`
	// Statement is what a card statement shows after the account's own
	// prefix: at most 12 letters, digits and spaces.
	Statement string `json:"statement,omitempty"`
	// Codes lets buyers enter promotion codes.
	Codes bool `json:"codes,omitempty"`
	// Grace keeps a subscription open while Stripe retries a failed card.
	// Default true.
	Grace *bool `json:"grace,omitempty"`
	// Notify is a path on the site told about every sale, change and end.
	Notify string `json:"notify,omitempty"`
	// Offers are what is for sale, keyed by the name used in the code.
	Offers map[string]Offer `json:"offers"`
}

// Offer is one thing for sale.
type Offer struct {
	// Price is an amount ("29 USD"), an amount that repeats ("19 USD / month",
	// "190 USD / year"), a price that exists in Stripe ("price_..."), or
	// "any": server code sets the amount for each sale.
	Price string `json:"price"`
	// Name is what buyers see. Default: from the key.
	Name string `json:"name,omitempty"`
	// Description is the line under the name on the payment page.
	Description string `json:"description,omitempty"`
	// Lasts is how long one payment opens it: "90 days", "6 months",
	// "1 year". Default: for good. Not for prices that repeat.
	Lasts string `json:"lasts,omitempty"`
	// Gives is what buying it opens, one name or several. Default: its own key.
	Gives Names `json:"gives,omitempty"`
	// Trial is how long a subscription is free at first, e.g. "7 days".
	Trial string `json:"trial,omitempty"`
	// Again lets somebody who has it buy it once more (credits).
	Again bool `json:"again,omitempty"`
	// Server: only the site's server code may offer it, not a plain form.
	Server bool `json:"server,omitempty"`
}

// Names is one name or a list of them.
type Names []string

// UnmarshalJSON takes "pro" for ["pro"].
func (n *Names) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*n = Names{one}
		return nil
	}
	var all []string
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	*n = all
	return nil
}

// PriceAny is an offer whose amount server code sets for each sale.
const PriceAny = "any"

// Price is an offer's price, read.
type Price struct {
	Any      bool   // the amount comes with each sale
	Stripe   string // an existing price's id
	Amount   int64  // in the currency's smallest unit
	Currency string // lower case
	Every    string // "" once, else day, week, month, year
	Count    int    // 3 with month: a quarter
}

var (
	priceRe  = regexp.MustCompile(`^(\d{1,7})(?:\.(\d{2}))? ?([A-Za-z]{3})(?: ?/ ?(?:(\d{1,3}) )?(day|week|month|year)s?)?$`)
	stripeRe = regexp.MustCompile(`^price_[A-Za-z0-9]{6,60}$`)
	spanRe   = regexp.MustCompile(`^(\d{1,4}) (day|week|month|year)s?$`)
	offerRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	stateRe  = regexp.MustCompile(`^[A-Za-z0-9 ]{2,12}$`)
	colorRe  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// zeroDecimal are the currencies Stripe counts in whole units.
var zeroDecimal = map[string]bool{"bif": true, "clp": true, "djf": true, "gnf": true, "jpy": true, "kmf": true, "krw": true, "mga": true,
	"pyg": true, "rwf": true, "vnd": true, "vuv": true, "xaf": true, "xof": true, "xpf": true}

// ZeroDecimal reports whether a currency has no smaller unit at Stripe.
func ZeroDecimal(currency string) bool { return zeroDecimal[strings.ToLower(currency)] }

// ParsePrice reads an offer's price.
func ParsePrice(s string) (Price, error) {
	s = strings.TrimSpace(s)
	if s == PriceAny {
		return Price{Any: true}, nil
	}
	if stripeRe.MatchString(s) {
		return Price{Stripe: s}, nil
	}
	m := priceRe.FindStringSubmatch(s)
	if m == nil {
		return Price{}, errors.New(`write it as "29 USD", "19 USD / month", "190 USD / year", a Stripe price id ("price_...") or "any"`)
	}
	p := Price{Currency: strings.ToLower(m[3]), Every: m[5]}
	units, _ := strconv.ParseInt(m[1], 10, 64)
	if zeroDecimal[p.Currency] {
		if m[2] != "" {
			return Price{}, fmt.Errorf("%s has no smaller unit: use a whole number", strings.ToUpper(p.Currency))
		}
		p.Amount = units
	} else {
		cents, _ := strconv.ParseInt("0"+m[2], 10, 64)
		p.Amount = units*100 + cents
	}
	if p.Amount == 0 {
		return Price{}, errors.New("the amount must be more than zero")
	}
	if p.Every != "" {
		p.Count = 1
		if m[4] != "" {
			p.Count, _ = strconv.Atoi(m[4])
		}
		if most := map[string]int{"day": 1095, "week": 156, "month": 36, "year": 3}[p.Every]; p.Count < 1 || p.Count > most {
			return Price{}, errors.New("a price repeats at most every three years")
		}
	}
	return p, nil
}

// Span is a length of time in calendar units.
type Span struct {
	N    int
	Unit string // day, week, month, year
}

// ParseSpan reads "90 days", "6 months", "1 year".
func ParseSpan(s string) (Span, error) {
	m := spanRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Span{}, errors.New(`write it as "90 days", "6 months" or "1 year"`)
	}
	n, _ := strconv.Atoi(m[1])
	if n == 0 {
		return Span{}, errors.New("it must last at least a day")
	}
	return Span{n, m[2]}, nil
}

// After is t plus the span. A month later is the same day of the month, or
// its last one: January 31 and a month is February 28.
func (s Span) After(t time.Time) time.Time {
	switch s.Unit {
	case "day":
		return t.AddDate(0, 0, s.N)
	case "week":
		return t.AddDate(0, 0, 7*s.N)
	}
	months := s.N
	if s.Unit == "year" {
		months *= 12
	}
	out := t.AddDate(0, months, 0)
	if out.Day() != t.Day() {
		out = out.AddDate(0, 0, -out.Day())
	}
	return out
}

// Days is about how many days the span is.
func (s Span) Days() int {
	return int(math.Round(float64(s.N) * map[string]float64{"day": 1, "week": 7, "month": 365.25 / 12, "year": 365.25}[s.Unit]))
}

// GraceOn reports whether a failed card keeps a subscription open for now.
func (p *Payments) GraceOn() bool { return p.Grace == nil || *p.Grace }

// reservedOffers are the paths beside /_tiffin/pay/<offer>.
var reservedOffers = []string{"access", "done", "go", "manage", "open", "restore"}

func normalizePayments(p *Payments) {
	if p.Grace != nil && *p.Grace {
		p.Grace = nil // the default, stored as absent
	}
	for key, o := range p.Offers {
		o.Price = strings.Join(strings.Fields(o.Price), " ")
		o.Name, o.Description = strings.TrimSpace(o.Name), strings.TrimSpace(o.Description)
		gives := slices.Clone(o.Gives)
		slices.Sort(gives)
		if gives = slices.Compact(gives); len(gives) == 0 || len(gives) == 1 && gives[0] == key {
			gives = nil
		}
		o.Gives = gives
		p.Offers[key] = o
	}
}

func paymentsErrors(p *Payments) (errs []FieldError) {
	const base = "/services/payments"
	bad := func(path, format string, a ...any) {
		errs = append(errs, FieldError{Path: base + path, Message: fmt.Sprintf(format, a...)})
	}
	if len(p.Offers) == 0 {
		bad("/offers", `say what is for sale, e.g. offers: { pack: { price: "29 USD" } }`)
	}
	if p.Statement != "" && (!stateRe.MatchString(p.Statement) || !strings.ContainsFunc(p.Statement, func(r rune) bool { return r > '9' })) {
		bad("/statement", "2 to 12 letters, digits and spaces, with a letter")
	}
	if p.Color != "" && !colorRe.MatchString(p.Color) {
		bad("/color", `a color such as "#174ecb"`)
	}
	if p.Icon != "" && (!strings.HasPrefix(p.Icon, "/") || strings.HasPrefix(p.Icon, "//")) {
		bad("/icon", `a path on the site, such as "/icon.png"`)
	}
	if p.Notify != "" && (!strings.HasPrefix(p.Notify, "/") || strings.HasPrefix(p.Notify, "//")) {
		bad("/notify", `a path on the site, such as "/api/paid"`)
	}
	for _, key := range sortedKeys(p.Offers) {
		o, at := p.Offers[key], "/offers/"+escapePointer(key)
		if !offerRe.MatchString(key) {
			bad(at, "name it with lower-case letters, digits and dashes")
		} else if slices.Contains(reservedOffers, key) {
			bad(at, "%q is a path of the box's own under /_tiffin/pay; pick another name", key)
		}
		price, err := ParsePrice(o.Price)
		if err != nil {
			bad(at+"/price", "%s", err)
			continue
		}
		if o.Lasts != "" {
			if _, err := ParseSpan(o.Lasts); err != nil {
				bad(at+"/lasts", "%s", err)
			} else if price.Every != "" {
				bad(at+"/lasts", "a price that repeats stays open while it is paid; leave lasts out")
			}
		}
		if o.Trial != "" {
			if s, err := ParseSpan(o.Trial); err != nil {
				bad(at+"/trial", "%s", err)
			} else if s.Days() > 730 {
				bad(at+"/trial", "at most two years")
			} else if price.Every == "" && price.Stripe == "" {
				bad(at+"/trial", "only a price that repeats can start with a trial")
			}
		}
		for _, g := range o.Gives {
			if !offerRe.MatchString(g) {
				bad(at+"/gives", "%q: use lower-case letters, digits and dashes", g)
			}
		}
	}
	return errs
}

func paymentsNode(p *Payments) *node {
	n := obj()
	set := func(n *node, key, v string) {
		if v != "" {
			n.set(key, str(v))
		}
	}
	set(n, "account", p.Account)
	if p.Test {
		n.set("test", boolean(true))
	}
	set(n, "name", p.Name)
	set(n, "icon", p.Icon)
	set(n, "color", p.Color)
	set(n, "statement", p.Statement)
	if p.Codes {
		n.set("codes", boolean(true))
	}
	if !p.GraceOn() {
		n.set("grace", boolean(false))
	}
	set(n, "notify", p.Notify)
	offers := obj()
	for _, key := range sortedKeys(p.Offers) {
		o, q := p.Offers[key], obj()
		set(q, "price", o.Price)
		set(q, "name", o.Name)
		set(q, "description", o.Description)
		set(q, "lasts", o.Lasts)
		switch len(o.Gives) {
		case 0:
		case 1:
			q.set("gives", str(o.Gives[0]))
		default:
			q.set("gives", strs(o.Gives))
		}
		set(q, "trial", o.Trial)
		if o.Again {
			q.set("again", boolean(true))
		}
		if o.Server {
			q.set("server", boolean(true))
		}
		offers.set(key, q)
	}
	n.set("offers", offers)
	return n
}
