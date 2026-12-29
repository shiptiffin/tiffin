package payments

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// store keeps orders in the platform database
// (internal/mod/platdb/sql/009_payments.sql).
type store struct{ db *platdb.DB }

var errNoOrder = errors.New("no such order")

// Order is one checkout, or access given by hand.
type Order struct {
	id int64

	ID       string     `json:"id" doc:"order_..."`
	Account  string     `json:"account,omitempty" doc:"The Stripe account it was sold through; empty for access given by hand"`
	Live     bool       `json:"live" doc:"false: a sale in Stripe's test mode"`
	Offer    string     `json:"offer"`
	Name     string     `json:"name,omitempty" doc:"What the buyer saw"`
	Gives    []string   `json:"gives" doc:"What it opens"`
	Price    string     `json:"price,omitempty" doc:"Stripe's id for the price"`
	Every    string     `json:"every,omitempty" doc:"day, week, month or year for a subscription"`
	Count    int        `json:"everyCount,omitempty" doc:"3 with every month: every 3 months"`
	Lasts    string     `json:"lasts,omitempty"`
	Until    *time.Time `json:"until,omitempty" doc:"The end the site set for this sale"`
	Quantity int64      `json:"quantity"`
	Amount   *int64     `json:"amount,omitempty" doc:"To pay, before discounts, in the currency's smallest unit"`
	Currency string     `json:"currency,omitempty"`

	Email   string `json:"email,omitempty" doc:"Of whoever paid"`
	For     string `json:"for,omitempty" doc:"Who it is for: user:<id>, or what the site said, such as firm:12. Empty: whoever paid"`
	Ref     string `json:"ref,omitempty" doc:"The site's own id for it"`
	Host    string `json:"host,omitempty"`
	back    string
	terms   string
	session string

	sessionURL   string
	sessionEnds  *time.Time
	Intent       string `json:"paymentIntent,omitempty"`
	Subscription string `json:"subscription,omitempty"`
	Customer     string `json:"customer,omitempty"`

	Status    string     `json:"status" enum:"open,clearing,paid,expired" doc:"open: not paid yet. clearing: a bank payment is on its way, which takes days"`
	CreatedAt time.Time  `json:"createdAt"`
	PaidAt    *time.Time `json:"paidAt,omitempty"`
	Total     int64      `json:"total" doc:"What was paid at first"`
	Refunded  int64      `json:"refunded"`
	Dispute   string     `json:"dispute,omitempty" enum:",open,won,lost"`
	ClosesAt  *time.Time `json:"closesAt,omitempty" doc:"When what it opens closes. None: never, or when the subscription ends"`
	EndedAt   *time.Time `json:"endedAt,omitempty" doc:"Closed by hand"`
	SubStatus string     `json:"subscriptionStatus,omitempty" doc:"Stripe's word: trialing, active, past_due, canceled, ..."`
	PaidUntil *time.Time `json:"paidUntil,omitempty" doc:"The end of the subscription's period"`
	CancelsAt *time.Time `json:"cancelsAt,omitempty" doc:"The subscription is told to end then"`
	Version   int        `json:"version"`
	toldOpen  bool       // it was open when it last changed
	nextCheck *time.Time
	checks    int
	remind    bool       // wants an email should it stay unpaid
	lapsedAt  *time.Time // Stripe closed the checkout and nobody had paid

	Open bool `json:"open" doc:"What it gives is open now"`
}

const orderColumns = `o.id, o.uid, o.source, o.live, o.offer, o.name, o.gives, o.price, o.every, o.every_count, o.lasts, o.until, o.quantity, o.amount, o.currency,
	o.email, o.subject, o.ref, o.host, o.back, o.terms, o.session, o.session_url, o.session_ends, o.intent, o.subscription, o.customer,
	o.status, o.created_at, o.paid_at, o.total, o.refunded, o.dispute, o.closes_at, o.ended_at, o.sub_status, o.paid_until, o.cancels_at, o.told_open, o.version, o.next_check, o.checks, o.remind, o.lapsed_at`

func (o *Order) fields() []any {
	return []any{&o.id, &o.ID, &o.Account, &o.Live, &o.Offer, &o.Name, &o.Gives, &o.Price, &o.Every, &o.Count, &o.Lasts, &o.Until, &o.Quantity, &o.Amount, &o.Currency,
		&o.Email, &o.For, &o.Ref, &o.Host, &o.back, &o.terms, &o.session, &o.sessionURL, &o.sessionEnds, &o.Intent, &o.Subscription, &o.Customer,
		&o.Status, &o.CreatedAt, &o.PaidAt, &o.Total, &o.Refunded, &o.Dispute, &o.ClosesAt, &o.EndedAt, &o.SubStatus, &o.PaidUntil, &o.CancelsAt, &o.toldOpen, &o.Version, &o.nextCheck, &o.checks, &o.remind, &o.lapsedAt}
}

func scanOrder(row pgx.CollectableRow) (*Order, error) {
	o := &Order{}
	err := row.Scan(o.fields()...)
	o.CreatedAt = o.CreatedAt.UTC()
	for _, t := range []**time.Time{&o.Until, &o.sessionEnds, &o.PaidAt, &o.ClosesAt, &o.EndedAt, &o.PaidUntil, &o.CancelsAt, &o.nextCheck} {
		if *t != nil {
			u := (*t).UTC()
			*t = &u
		}
	}
	return o, err
}

// open reports whether what the order gives is open. grace keeps a
// subscription open while Stripe tries a failed card again.
func (o *Order) open(now time.Time, grace bool) bool {
	if o.Status != "paid" || o.EndedAt != nil || o.Dispute == "open" || o.Dispute == "lost" {
		return false
	}
	if o.Subscription != "" {
		if o.CancelsAt != nil && !now.Before(*o.CancelsAt) {
			return false
		}
		return o.SubStatus == "active" || o.SubStatus == "trialing" || o.SubStatus == "past_due" && grace
	}
	if o.Total > 0 && o.Refunded >= o.Total {
		return false
	}
	return o.ClosesAt == nil || now.Before(*o.ClosesAt)
}

func where(ctx context.Context, tx platdb.Tx, cond string, args ...any) ([]*Order, error) {
	rows, err := tx.Query(ctx, `SELECT `+orderColumns+` FROM sales.orders o WHERE o.project_id = $1 AND `+cond, append([]any{tx.Project}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrder)
}

func (s *store) find(ctx context.Context, project, cond string, args ...any) (out []*Order, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		out, err = where(ctx, tx, cond, args...)
		return err
	})
	return out, err
}

func (s *store) order(ctx context.Context, project, uid string) (*Order, error) {
	l, err := s.find(ctx, project, `o.uid = $2`, uid)
	if err == nil && len(l) == 0 {
		err = errNoOrder
	}
	if err != nil {
		return nil, err
	}
	return l[0], nil
}

// browserHash is what is kept of a browser's cookie or a link's secret.
func browserHash(secret string) []byte {
	h := sha256.Sum256([]byte("tiffin payments:" + secret))
	return h[:]
}

// asker is who a request may speak for.
type asker struct {
	Subject string // user:<id> or the site's own: firm:12
	Email   string // verified, so orders paid from it count
	Browser string // the cookie's secret
}

func (a asker) nobody() bool { return a.Subject == "" && a.Email == "" && a.Browser == "" }

// of are the paid orders that are the asker's, the latest first. What was
// bought for a user or a firm is theirs, never the payer's: an address or a
// browser only brings orders that name nobody else.
func (s *store) of(ctx context.Context, project string, a asker) ([]*Order, error) {
	return s.ofStatus(ctx, project, a, "paid")
}

func (s *store) ofStatus(ctx context.Context, project string, a asker, status string) ([]*Order, error) {
	if a.nobody() {
		return nil, nil
	}
	return s.find(ctx, project, `o.status = $6 AND (
		($2 <> '' AND o.subject = $2)
		OR (o.subject = '' AND $3 <> '' AND o.email = $3)
		OR (o.subject = '' AND $4 <> '' AND o.id IN (SELECT b.order_id FROM sales.browsers b WHERE b.project_id = $1 AND b.hash = $5)))
		ORDER BY o.id DESC LIMIT 500`, a.Subject, a.Email, a.Browser, browserHash(a.Browser), status)
}

// waiting is the asker's unpaid checkout with the same terms, if it can still be paid.
func (s *store) waiting(ctx context.Context, project string, a asker, terms string, now time.Time) (*Order, error) {
	if a.Subject == "" && a.Browser == "" {
		return nil, nil
	}
	l, err := s.find(ctx, project, `o.status = 'open' AND o.terms = $2 AND o.session_url <> '' AND o.session_ends > $3 AND (
		($4 <> '' AND o.subject = $4)
		OR (o.subject = '' AND $5 <> '' AND o.id IN (SELECT b.order_id FROM sales.browsers b WHERE b.project_id = $1 AND b.hash = $6)))
		ORDER BY o.id DESC LIMIT 1`, terms, now.Add(5*time.Minute), a.Subject, a.Browser, browserHash(a.Browser))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return l[0], nil
}

// create writes a new order, and the browser it was started in when it is for
// nobody else.
func (s *store) create(ctx context.Context, project string, o *Order, browser string) error {
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO sales.orders (project_id, uid, source, live, offer, name, gives, price, every, every_count, lasts, until, quantity, amount, currency,
			email, subject, ref, host, back, terms, session, session_url, session_ends, intent, subscription, customer, status, created_at, paid_at, closes_at, next_check, remind)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33) RETURNING id`,
			tx.Project, o.ID, o.Account, o.Live, o.Offer, o.Name, o.Gives, o.Price, o.Every, max(o.Count, 1), o.Lasts, o.Until, o.Quantity, o.Amount, o.Currency,
			o.Email, o.For, o.Ref, o.Host, o.back, o.terms, o.session, o.sessionURL, o.sessionEnds, o.Intent, o.Subscription, o.Customer, o.Status, o.CreatedAt, o.PaidAt, o.ClosesAt, o.nextCheck, o.remind).Scan(&o.id); err != nil {
			return err
		}
		if browser == "" || o.For != "" {
			return nil
		}
		return addBrowser(ctx, tx, browser, []int64{o.id})
	})
}

func addBrowser(ctx context.Context, tx platdb.Tx, browser string, orders []int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO sales.browsers (project_id, hash, order_id) SELECT $1, $2, unnest($3::bigint[]) ON CONFLICT DO NOTHING`, tx.Project, browserHash(browser), orders)
	return err
}

// claim ties an order nobody started in a browser yet to this one; false
// when another browser was first.
func (s *store) claim(ctx context.Context, project string, o *Order, browser string) (mine bool, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM sales.orders WHERE project_id = $1 AND id = $2 FOR UPDATE`, tx.Project, o.id); err != nil {
			return err
		}
		var others int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM sales.browsers WHERE project_id = $1 AND order_id = $2 AND hash <> $3`, tx.Project, o.id, browserHash(browser)).Scan(&others); err != nil {
			return err
		}
		if mine = others == 0; !mine {
			return nil
		}
		return addBrowser(ctx, tx, browser, []int64{o.id})
	})
	return mine, err
}

// started keeps the checkout Stripe made for an order.
func (s *store) started(ctx context.Context, project string, o *Order) error {
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sales.orders SET session = $3, session_url = $4, session_ends = $5, next_check = $6 WHERE project_id = $1 AND id = $2 AND session = ''`,
			tx.Project, o.id, o.session, o.sessionURL, o.sessionEnds, o.nextCheck)
		return err
	})
}

// change lets fn work on an order as it now is, held against others, and
// writes what fn made of it with the notices it asks for.
func (s *store) change(ctx context.Context, project string, id int64, fn func(tx platdb.Tx, o *Order) ([]notice, error)) (o *Order, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		l, err := where(ctx, tx, `o.id = $2 FOR UPDATE`, id)
		if err != nil {
			return err
		}
		if len(l) == 0 {
			return errNoOrder
		}
		o = l[0]
		notes, err := fn(tx, o)
		if err != nil {
			return err
		}
		if len(notes) > 0 {
			o.Version++
		}
		if _, err := tx.Exec(ctx, `UPDATE sales.orders SET email=$3, intent=$4, subscription=$5, customer=$6, status=$7, paid_at=$8, total=$9, refunded=$10, dispute=$11, closes_at=$12,
			ended_at=$13, sub_status=$14, paid_until=$15, cancels_at=$16, version=$17, next_check=$18, checks=$19, currency=$20, every=$21, offer=$22, gives=$23, price=$24, name=$25, every_count=$26, told_open=$27, remind=$28, lapsed_at=$29 WHERE project_id=$1 AND id=$2`,
			tx.Project, o.id, o.Email, o.Intent, o.Subscription, o.Customer, o.Status, o.PaidAt, o.Total, o.Refunded, o.Dispute, o.ClosesAt, o.EndedAt, o.SubStatus, o.PaidUntil,
			o.CancelsAt, o.Version, o.nextCheck, o.checks, o.Currency, o.Every, o.Offer, o.Gives, o.Price, o.Name, max(o.Count, 1), o.toldOpen, o.remind, o.lapsedAt); err != nil {
			return err
		}
		for _, n := range notes {
			n.Body.Version = o.Version
			b, err := json.Marshal(n.Body)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sales.notices (project_id, order_id, kind, event, body, created_at, next_try) VALUES ($1, $2, $3, $4, $5, $6, $6)`, tx.Project, o.id, n.Kind, n.Event, b, n.at); err != nil {
				return err
			}
		}
		return nil
	})
	return o, err
}

// openUntil is the latest end of the timed passes the same buyer has open for
// exactly what o gives, so that buying again adds to them.
func openUntil(ctx context.Context, tx platdb.Tx, o *Order, now time.Time) (time.Time, error) {
	l, err := where(ctx, tx, `o.id <> $2 AND o.live = $3 AND o.status = 'paid' AND o.closes_at > $4 AND o.gives @> $5 AND o.gives <@ $5 AND (
		($6 <> '' AND o.subject = $6)
		OR ($6 = '' AND o.subject = '' AND ($7 <> '' AND o.email = $7 OR o.id IN (SELECT b.order_id FROM sales.browsers b WHERE b.project_id = $1
			AND b.hash IN (SELECT c.hash FROM sales.browsers c WHERE c.project_id = $1 AND c.order_id = $2)))))`, o.id, o.Live, now, o.Gives, o.For, o.Email)
	if err != nil {
		return now, err
	}
	end := now
	for _, x := range l {
		if x.open(now, true) && x.ClosesAt.After(end) {
			end = *x.ClosesAt
		}
	}
	return end, nil
}

type due struct {
	project string
	uid     string
}

// toCheck takes the orders whose time to ask Stripe again has come. Each is
// put off at once, so that one which can't be asked about never holds up the
// others.
func (s *store) toCheck(ctx context.Context, now time.Time, limit int) (out []due, err error) {
	err = s.db.Every(ctx, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE sales.orders o SET next_check = $2 FROM core.projects p WHERE p.id = o.project_id AND (o.project_id, o.id) IN (
			SELECT d.project_id, d.id FROM sales.orders d WHERE d.next_check <= $1 ORDER BY d.next_check LIMIT $3) RETURNING p.name, o.uid`, now, now.Add(30*time.Minute), limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (d due, err error) { return d, r.Scan(&d.project, &d.uid) })
		return err
	})
	return out, err
}

func (s *store) counts(ctx context.Context, project string) (paid, subs int64, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE sub_status IN ('active', 'trialing', 'past_due')) FROM sales.orders WHERE project_id = $1 AND status = 'paid' AND live`, tx.Project).Scan(&paid, &subs)
	})
	if errors.Is(err, platform.ErrDatabaseStarting) {
		err = nil
	}
	return paid, subs, err
}

// ---- links ----

// addLink keeps a link's secret, good once until ends.
func (s *store) addLink(ctx context.Context, project, secret, email string, ends, now time.Time) error {
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sales.links WHERE project_id = $1 AND ends_at < $2`, tx.Project, now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sales.links (project_id, hash, email, ends_at) VALUES ($1, $2, $3, $4)`, tx.Project, browserHash(secret), email, ends)
		return err
	})
}

// useLink spends a link: the browser gets every order paid from its address
// that names nobody else.
func (s *store) useLink(ctx context.Context, project, secret, browser string, now time.Time) (ok bool, orders []*Order, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		var email string
		err := tx.QueryRow(ctx, `DELETE FROM sales.links WHERE project_id = $1 AND hash = $2 AND ends_at > $3 RETURNING email`, tx.Project, browserHash(secret), now).Scan(&email)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		ok = true
		if orders, err = where(ctx, tx, `o.status = 'paid' AND o.subject = '' AND o.email = $2 ORDER BY o.id DESC`, email); err != nil {
			return err
		}
		ids := make([]int64, 0, len(orders))
		for _, o := range orders {
			ids = append(ids, o.id)
		}
		return addBrowser(ctx, tx, browser, ids)
	})
	return ok, orders, err
}

// ---- notices ----

// notice is something to send about an order.
type notice struct {
	id    int64
	uid   string // the order's
	Kind  string // email, app
	Event string // paid, changed, ended
	Body  Notice
	at    time.Time
	tries int
}

type waitingNotice struct {
	project string
	notice
}

const noticeColumns = `n.id, o.uid, n.kind, n.event, n.body, n.created_at, n.tries`

func (n *notice) scan(r pgx.CollectableRow, more ...any) error {
	var b []byte
	if err := r.Scan(append(more, &n.id, &n.uid, &n.Kind, &n.Event, &b, &n.at, &n.tries)...); err != nil {
		return err
	}
	return json.Unmarshal(b, &n.Body)
}

func (s *store) toSend(ctx context.Context, now time.Time, limit int) (out []waitingNotice, err error) {
	err = s.db.Every(ctx, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.name, `+noticeColumns+` FROM sales.notices n JOIN sales.orders o ON o.project_id = n.project_id AND o.id = n.order_id
			JOIN core.projects p ON p.id = n.project_id WHERE n.sent_at IS NULL AND n.next_try <= $1 ORDER BY n.id LIMIT $2`, now, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (w waitingNotice, err error) { return w, w.scan(r, &w.project) })
		return err
	})
	return out, err
}

// sent saves how sending went: next zero with an error means given up.
func (s *store) sent(ctx context.Context, project string, id int64, at *time.Time, failure string, next time.Time) error {
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		var n any = next
		if next.IsZero() {
			n = "infinity"
		}
		_, err := tx.Exec(ctx, `UPDATE sales.notices SET sent_at = $3, error = $4, next_try = $5, tries = tries + 1 WHERE project_id = $1 AND id = $2`, tx.Project, id, at, failure, n)
		return err
	})
}

// again puts notices for the app up once more.
func (s *store) again(ctx context.Context, project string, since time.Time, uid string, now time.Time) (n int64, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sales.notices n SET sent_at = NULL, next_try = $4, tries = 0, error = '' FROM sales.orders o
			WHERE n.project_id = $1 AND o.project_id = $1 AND o.id = n.order_id AND n.kind = 'app' AND n.created_at >= $2 AND ($3 = '' OR o.uid = $3)`, tx.Project, since, uid, now)
		n = tag.RowsAffected()
		return err
	})
	return n, err
}

// purge drops what is of no more use: checkouts nobody paid, spent links.
func (s *store) purge(ctx context.Context, now time.Time) error {
	return s.db.Every(ctx, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sales.orders WHERE status = 'expired' AND created_at < $1`, now.AddDate(0, 0, -90)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM sales.links WHERE ends_at < $1`, now)
		return err
	})
}

func cleanEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func gives(orders []*Order, name string, now time.Time, grace, live bool) *Order {
	for _, o := range orders {
		if o.Live == live && slices.Contains(o.Gives, name) && o.open(now, grace) {
			return o
		}
	}
	return nil
}

// seller is the project with an order of one of these Stripe ids.
func (s *store) seller(ctx context.Context, source string, ids []string) (project string, err error) {
	err = s.db.Every(ctx, func(tx platdb.Tx) error {
		err := tx.QueryRow(ctx, `SELECT p.name FROM sales.orders o JOIN core.projects p ON p.id = o.project_id WHERE o.source = $2 AND (
			(o.session <> '' AND o.session = ANY($1)) OR (o.intent <> '' AND o.intent = ANY($1)) OR (o.subscription <> '' AND o.subscription = ANY($1))) LIMIT 1`, ids, source).Scan(&project)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	return project, err
}
