package payments

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// Stripe can't be asked what a restricted key may do, but it refuses a key
// that lacks a permission before it looks at the request. So each permission
// is tried with a request that names nothing: it can't make, change or refund
// anything, and any answer but a refusal means the key may.

const nothing = "tiffin_check"

var tries = []struct {
	permission, method, path string
	form                     url.Values
}{
	{"Checkout Sessions: Write", http.MethodPost, "/v1/checkout/sessions", url.Values{"mode": {"payment"}, "line_items[0][price]": {nothing}, "line_items[0][quantity]": {"1"}, "success_url": {"https://example.com"}}},
	{"Products: Write", http.MethodPost, "/v1/products", nil},
	{"Prices: Write", http.MethodPost, "/v1/prices", nil},
	{"Customers: Read", http.MethodGet, "/v1/customers/" + nothing, nil},
	{"Customer portal: Write", http.MethodPost, "/v1/billing_portal/configurations", nil},
	{"Customer portal: Write", http.MethodPost, "/v1/billing_portal/sessions", url.Values{"customer": {nothing}}},
	{"Subscriptions: Write", http.MethodDelete, "/v1/subscriptions/" + nothing, nil},
	// Not /v1/refunds: that one looks the charge up first and says it is missing.
	{"Charges and Refunds: Write", http.MethodPost, "/v1/charges/" + nothing, nil},
	{"PaymentIntents: Read", http.MethodGet, "/v1/payment_intents/" + nothing, nil},
	{"Disputes: Read", http.MethodGet, "/v1/disputes", url.Values{"limit": {"1"}}},
	{"Invoices: Read", http.MethodGet, "/v1/invoices", url.Values{"limit": {"1"}}},
}

// lacks lists the permissions that selling needs and the account's key does
// not have. A key that has them all is not asked again for an hour.
func (m *Module) lacks(ctx context.Context, a hooks.StripeAccount) []string {
	of := hashOf(a.Key)
	m.fullMu.Lock()
	at, ok := m.full[of]
	m.fullMu.Unlock()
	if ok && m.now().Sub(at) < time.Hour {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, errs, wg := stripeapi.New(a.Key), make([]error, len(tries)), sync.WaitGroup{}
	for i, t := range tries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = c.Do(ctx, t.method, t.path, t.form, nil)
		}()
	}
	wg.Wait()
	var out []string
	sure := true
	for i, t := range tries {
		var se *stripeapi.Error
		switch {
		case stripeapi.Denied(errs[i]):
			if len(out) == 0 || out[len(out)-1] != t.permission {
				out = append(out, t.permission)
			}
		case errs[i] != nil && (!asStripe(errs[i], &se) || se.Status >= 500 || se.Status == http.StatusTooManyRequests):
			sure = false
		}
	}
	if out == nil && sure {
		m.fullMu.Lock()
		if m.full == nil {
			m.full = map[string]time.Time{}
		}
		m.full[of] = m.now()
		m.fullMu.Unlock()
	}
	return out
}

func lacking(permissions []string) string {
	return "the Stripe key lacks " + strings.Join(permissions, ", ") + ", so not everything works, buying perhaps included: edit the key in Stripe (Developers, API keys) and add them; nothing has to be connected again"
}
