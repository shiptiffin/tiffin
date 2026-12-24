package analytics

import (
	"context"
	"time"
)

// records is what is kept about customers: accounts and where they came
// from, checkouts, payments, refunds and subscriptions. It is kept apart from
// the anonymous counts in Store.
//
// attrStore (attribution.db) answers it today; pgRecords is its successor in
// the platform database, checked against it (rehearsal.go) before it takes over.
type records interface {
	putSignup(ctx context.Context, project string, su Signup) error
	signup(ctx context.Context, project, userID string) (*Signup, error)
	// forgetUser deletes what links an account to its visits and payments;
	// "" is every account of the project.
	forgetUser(ctx context.Context, project, userID string) error
	putFirstVisit(ctx context.Context, project, id string, t Touch) error
	firstVisit(ctx context.Context, project, id string) (*Touch, error)
	firstSeen(ctx context.Context, project string) (map[string]time.Time, error)
	forgetFirstVisit(ctx context.Context, project, id string) error
	putCheckout(ctx context.Context, project, id string, t Touch, at time.Time) error
	checkout(ctx context.Context, project, id string) (Touch, bool, error)

	putPayment(ctx context.Context, project string, p payment) (*payment, error)
	getPayment(ctx context.Context, project, id string) (*payment, error)
	setMatch(ctx context.Context, project string, p *payment) error
	payments(ctx context.Context, project string, q payQuery) ([]*payment, error)
	firstPayment(ctx context.Context, project, id, customer, user string, at time.Time) (*payment, error)
	firstPayments(ctx context.Context, project, provider, currency string) (map[string]time.Time, error)
	hasPayments(ctx context.Context, project, provider string) bool
	putDispute(ctx context.Context, project string, d dispute) error
	sales(ctx context.Context, project string) (map[int64]sale, error)

	putSubscription(ctx context.Context, project string, sub subscription) error
	setSubscriptionRef(ctx context.Context, project, id, user string) error
	subscriptionRef(ctx context.Context, project, id string) string
	activeSubscriptions(ctx context.Context, project string, now time.Time) ([]subscription, map[string]float64, error)

	putItems(ctx context.Context, project, kind, ref string, products []string) error
	items(ctx context.Context, project string) (itemIndex, error)
	putProductName(ctx context.Context, project, id, name string, fromCatalog, active bool) error
	products(ctx context.Context, project string) ([]StripeProduct, error)

	// purge forgets checkout returns and first visits past their time.
	purge(ctx context.Context, now time.Time) error
	deletePeople(ctx context.Context, project string) error
	deleteSales(ctx context.Context, project string) error
	deleteProject(ctx context.Context, project string) error
	projectRows(ctx context.Context, project string) (map[string]int64, error)
	close() error
}

// payQuery picks payments, oldest first.
type payQuery struct {
	Provider  string // "" = any
	Currency  string // the account's; "" = any
	User      string // the account it was matched to; "" = any
	From, To  time.Time
	Refunds   bool // refunds too
	Unmatched bool // only payments nobody is credited with
	Newest    int  // the newest this many, newest first; 0 = all
}

// payLine is one thing a payment was for.
type payLine struct {
	Product, ProductName string
	Price                payPrice
	Description          string
	Quantity, Amount     int64 // Amount is after discounts
}

// payPrice is a product's price. Every is once, day, week, month or year, and
// "" when all that is known is the id.
type payPrice struct {
	ID         string
	UnitAmount *int64
	Currency   string
	Every      string
	Count      int64
}

// subItem is one thing a subscription is for.
type subItem struct {
	Product  string
	Price    payPrice
	Quantity int64
}

// dispute is a buyer asking their bank for a payment back.
type dispute struct {
	ID, Provider, Payment    string
	At, Updated              time.Time
	Amount                   int64
	Currency, Reason, Status string
}
