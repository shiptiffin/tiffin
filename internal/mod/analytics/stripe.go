package analytics

// The parts of the Stripe API revenue attribution reads (charges, refunds,
// balance transactions, invoices and their payments, Checkout Sessions,
// subscriptions, customers), through stripeapi. Requests are pinned to
// stripeVersion, so the shapes below are the ones parsed.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// stripeVersion is the API version requests use (stripeapi pins it).
const stripeVersion = stripeapi.Version

// stripeEvents are the event types revenue reads, of those the hooks
// module routes to the project (others are skipped).
var stripeEvents = []string{
	"charge.succeeded", "charge.captured", "charge.refunded",
	"checkout.session.completed", "checkout.session.async_payment_succeeded",
	"invoice.paid",
	"customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted",
	"charge.dispute.created", "charge.dispute.updated", "charge.dispute.closed",
}

type stripeAPI struct{ c *stripeapi.Client }

func newStripe(key string) *stripeAPI { return &stripeAPI{stripeapi.New(key)} }

// stripeError is an error Stripe answered.
type stripeError = stripeapi.Error

func (c *stripeAPI) do(ctx context.Context, method, path string, form url.Values, out any) error {
	return c.c.Do(ctx, method, path, form, out)
}

// list pages through a list endpoint, calling each for every object.
func (c *stripeAPI) list(ctx context.Context, path string, q url.Values, each func(json.RawMessage) error) error {
	return c.c.List(ctx, path, q, each)
}

// ---- objects (only the fields used) ----

// ref is an expandable field: an id, or the object with expand[].
type ref[T any] struct {
	ID  string
	Obj *T
}

func (r *ref[T]) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &r.ID)
	}
	if string(b) == "null" {
		return nil
	}
	var o T
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	var id struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(b, &id)
	r.ID, r.Obj = id.ID, &o
	return nil
}

type stBalanceTxn struct {
	ID       string `json:"id"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type stCharge struct {
	ID                 string                 `json:"id"`
	Amount             int64                  `json:"amount"`
	AmountCaptured     int64                  `json:"amount_captured"`
	AmountRefunded     int64                  `json:"amount_refunded"`
	Currency           string                 `json:"currency"`
	Created            int64                  `json:"created"`
	Customer           ref[stCustomer]        `json:"customer"`
	PaymentIntent      ref[struct{}]          `json:"payment_intent"`
	Paid               bool                   `json:"paid"`
	Captured           bool                   `json:"captured"`
	Status             string                 `json:"status"`
	Metadata           map[string]string      `json:"metadata"`
	ReceiptEmail       string                 `json:"receipt_email"`
	BalanceTransaction ref[stBalanceTxn]      `json:"balance_transaction"`
	BillingDetails     struct{ Email string } `json:"billing_details"`
}

type stDispute struct {
	ID       string        `json:"id"`
	Charge   ref[struct{}] `json:"charge"`
	Amount   int64         `json:"amount"`
	Currency string        `json:"currency"`
	Reason   string        `json:"reason"`
	Status   string        `json:"status"`
	Created  int64         `json:"created"`
}

type stRefund struct {
	ID                 string            `json:"id"`
	Amount             int64             `json:"amount"`
	Currency           string            `json:"currency"`
	Charge             ref[struct{}]     `json:"charge"`
	Status             string            `json:"status"`
	Created            int64             `json:"created"`
	BalanceTransaction ref[stBalanceTxn] `json:"balance_transaction"`
}

type stCustomer struct {
	ID      string `json:"id"`
	Email   string `json:"email"`
	Deleted bool   `json:"deleted"`
}

type stSession struct {
	ID                string            `json:"id"`
	Mode              string            `json:"mode"`
	Status            string            `json:"status"`
	PaymentStatus     string            `json:"payment_status"`
	ClientReferenceID string            `json:"client_reference_id"`
	Metadata          map[string]string `json:"metadata"`
	Customer          ref[stCustomer]   `json:"customer"`
	CustomerDetails   *struct {
		Email string `json:"email"`
	} `json:"customer_details"`
	PaymentIntent ref[struct{}] `json:"payment_intent"`
	Invoice       ref[struct{}] `json:"invoice"`
	Subscription  ref[struct{}] `json:"subscription"`
	Created       int64         `json:"created"`
	// LineItems is there only when expanded (the import asks for it).
	LineItems *struct {
		Data    []stLineItem `json:"data"`
		HasMore bool         `json:"has_more"`
	} `json:"line_items"`
}

type stInvoice struct {
	ID            string            `json:"id"`
	BillingReason string            `json:"billing_reason"`
	CustomerEmail string            `json:"customer_email"`
	Metadata      map[string]string `json:"metadata"`
	Lines         struct {
		Data []stLineItem `json:"data"`
	} `json:"lines"`
	Parent *struct {
		Type                string `json:"type"`
		SubscriptionDetails *struct {
			Subscription ref[struct{}]     `json:"subscription"`
			Metadata     map[string]string `json:"metadata"`
		} `json:"subscription_details"`
	} `json:"parent"`
}

func (in *stInvoice) subscription() (id string, meta map[string]string) {
	if in.Parent != nil && in.Parent.SubscriptionDetails != nil {
		return in.Parent.SubscriptionDetails.Subscription.ID, in.Parent.SubscriptionDetails.Metadata
	}
	return "", nil
}

type stInvoicePayment struct {
	Invoice ref[struct{}] `json:"invoice"`
	Status  string        `json:"status"`
	Payment struct {
		Type          string        `json:"type"`
		PaymentIntent ref[struct{}] `json:"payment_intent"`
		Charge        ref[struct{}] `json:"charge"`
	} `json:"payment"`
}

type stSubscription struct {
	ID        string            `json:"id"`
	Status    string            `json:"status"`
	Customer  ref[stCustomer]   `json:"customer"`
	Currency  string            `json:"currency"`
	Metadata  map[string]string `json:"metadata"`
	StartDate int64             `json:"start_date"`
	EndedAt   int64             `json:"ended_at"`
	TrialEnd  int64             `json:"trial_end"`
	CancelAt  int64             `json:"cancel_at"`
	// Discounts are ids, or objects when expanded; LatestInvoice likewise.
	Discounts     []stDiscountRef      `json:"discounts"`
	LatestInvoice ref[stInvoiceTotals] `json:"latest_invoice"`
	Items         struct {
		Data []struct {
			Quantity int64   `json:"quantity"`
			Price    stPrice `json:"price"`
		} `json:"data"`
	} `json:"items"`
}

// monthly is the subscription's list price per month in its currency's
// smallest unit (items without a fixed unit price, like tiered or metered
// prices, are left out).
func (s *stSubscription) monthly() int64 {
	var total float64
	for _, it := range s.Items.Data {
		p := it.Price
		if p.UnitAmount == nil || p.Recurring == nil {
			continue
		}
		n := p.Recurring.IntervalCount
		if n <= 0 {
			n = 1
		}
		per := map[string]float64{"day": 365.0 / 12, "week": 52.0 / 12, "month": 1, "year": 1.0 / 12}[p.Recurring.Interval]
		q := it.Quantity
		if q == 0 {
			q = 1
		}
		total += float64(*p.UnitAmount*q) * per / float64(n)
	}
	return int64(total + 0.5)
}

type stEvent struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Created int64  `json:"created"`
	Data    struct {
		Object json.RawMessage `json:"object"`
	} `json:"data"`
}

// ---- calls ----

func (c *stripeAPI) charge(ctx context.Context, id string) (*stCharge, error) {
	var ch stCharge
	return &ch, c.do(ctx, http.MethodGet, "/v1/charges/"+url.PathEscape(id), url.Values{"expand[]": {"balance_transaction"}}, &ch)
}

// chargesOf lists the charges of a PaymentIntent.
func (c *stripeAPI) chargesOf(ctx context.Context, pi string) ([]stCharge, error) {
	var out []stCharge
	err := c.list(ctx, "/v1/charges", url.Values{"payment_intent": {pi}, "expand[]": {"data.balance_transaction"}}, func(raw json.RawMessage) error {
		var ch stCharge
		if err := json.Unmarshal(raw, &ch); err != nil {
			return err
		}
		out = append(out, ch)
		return nil
	})
	return out, err
}

func (c *stripeAPI) refundsOf(ctx context.Context, charge string) ([]stRefund, error) {
	var out []stRefund
	err := c.list(ctx, "/v1/refunds", url.Values{"charge": {charge}, "expand[]": {"data.balance_transaction"}}, func(raw json.RawMessage) error {
		var r stRefund
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		out = append(out, r)
		return nil
	})
	return out, err
}

func (c *stripeAPI) balanceTxn(ctx context.Context, id string) (*stBalanceTxn, error) {
	var bt stBalanceTxn
	return &bt, c.do(ctx, http.MethodGet, "/v1/balance_transactions/"+url.PathEscape(id), nil, &bt)
}

func (c *stripeAPI) customer(ctx context.Context, id string) (*stCustomer, error) {
	var cu stCustomer
	return &cu, c.do(ctx, http.MethodGet, "/v1/customers/"+url.PathEscape(id), nil, &cu)
}

func (c *stripeAPI) invoice(ctx context.Context, id string) (*stInvoice, error) {
	var in stInvoice
	return &in, c.do(ctx, http.MethodGet, "/v1/invoices/"+url.PathEscape(id), nil, &in)
}

// invoicePayments lists an invoice's paid payments.
func (c *stripeAPI) invoicePayments(ctx context.Context, invoice string) ([]stInvoicePayment, error) {
	var out []stInvoicePayment
	err := c.list(ctx, "/v1/invoice_payments", url.Values{"invoice": {invoice}, "status": {"paid"}}, func(raw json.RawMessage) error {
		var p stInvoicePayment
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		out = append(out, p)
		return nil
	})
	return out, err
}

func since(t time.Time) url.Values {
	return url.Values{"created[gte]": {strconv.FormatInt(t.Unix(), 10)}}
}
