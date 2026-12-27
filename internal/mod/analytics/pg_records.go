package analytics

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/state"
)

// pgRecords is records on the platform database, schemas people and sales
// (internal/mod/platdb/sql/004_people.sql, 006_sales.sql).
type pgRecords struct {
	db *platdb.DB
	// live says whether the project's Stripe connection is to real money.
	live func(ctx context.Context, project string) bool
}

func newPGRecords(db *platdb.DB, live func(context.Context, string) bool) *pgRecords {
	return &pgRecords{db: db, live: live}
}

func (s *pgRecords) close() error { return nil } // the database is platdb's

// in runs fn with a project's rows. A project that was deleted has none, and
// takes no more.
func (s *pgRecords) in(ctx context.Context, project string, fn func(platdb.Tx) error) error {
	if err := s.db.In(ctx, project, fn); !errors.Is(err, state.ErrNoProject) {
		return err
	}
	return nil
}

// write is in with one writer at a time per project, so that what is read
// first still holds when it is written.
func (s *pgRecords) write(ctx context.Context, project string, fn func(platdb.Tx) error) error {
	return s.in(ctx, project, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('sales:' || $1, 0))`, tx.Project); err != nil {
			return err
		}
		return fn(tx)
	})
}

func execAll(ctx context.Context, tx platdb.Tx, args []any, stmts ...string) error {
	for _, q := range stmts {
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			return err
		}
	}
	return nil
}

// nullTime is NULL for no time.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = platdb.MS(t)
	return &t
}

func timeOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

// ---- where a visit came from ----

// saveTouch gives t its row: the one it was read from, the one its visit
// already has, or a new one. The zero Touch has none.
func saveTouch(ctx context.Context, tx platdb.Tx, t *Touch) (*int64, error) {
	if t.ID != 0 {
		var there bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM people.touches WHERE project_id = $1 AND id = $2)`, tx.Project, t.ID).Scan(&there); err != nil {
			return nil, err
		}
		if there {
			return &t.ID, nil
		}
		t.ID = 0
	}
	if *t == (Touch{}) {
		return nil, nil
	}
	var visit *int64
	if t.Session != 0 {
		visit = &t.Session
	}
	args := []any{tx.Project, visit, nullTime(t.At), platdb.Text(t.Source), platdb.Text(t.RefHost), platdb.Text(t.UTMSource), platdb.Text(t.UTMMedium),
		platdb.Text(t.UTMCampaign), platdb.Text(t.Landing), platdb.Text(t.Country)}
	if visit != nil {
		err := tx.QueryRow(ctx, `SELECT id FROM people.touches WHERE project_id = $1 AND visit_id = $2 AND at IS NOT DISTINCT FROM $3 AND source = $4 AND ref_host = $5
			AND utm_source = $6 AND utm_medium = $7 AND utm_campaign = $8 AND landing = $9 AND country = $10 LIMIT 1`, args...).Scan(&t.ID)
		if err == nil {
			return &t.ID, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	err := tx.QueryRow(ctx, `INSERT INTO people.touches (project_id, visit_id, at, source, ref_host, utm_source, utm_medium, utm_campaign, landing, country)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, args...).Scan(&t.ID)
	return &t.ID, err
}

// touchFrom reads the columns touchSelect gives.
type touchFrom struct {
	id, visit *int64
	at        *time.Time
	text      [7]*string
}

func touchSelect(alias string) string {
	return strings.ReplaceAll(`#.id, #.visit_id, #.at, #.source, #.ref_host, #.utm_source, #.utm_medium, #.utm_campaign, #.landing, #.country`, "#", alias)
}

func (f *touchFrom) into() []any {
	out := []any{&f.id, &f.visit, &f.at}
	for i := range f.text {
		out = append(out, &f.text[i])
	}
	return out
}

func (f *touchFrom) touch() Touch {
	if f.id == nil {
		return Touch{}
	}
	t := Touch{ID: *f.id, At: timeOf(f.at)}
	if f.visit != nil {
		t.Session = *f.visit
	}
	for i, dst := range []*string{&t.Source, &t.RefHost, &t.UTMSource, &t.UTMMedium, &t.UTMCampaign, &t.Landing, &t.Country} {
		if f.text[i] != nil {
			*dst = *f.text[i]
		}
	}
	return t
}

// ---- people ----

func (s *pgRecords) putSignup(ctx context.Context, project string, su Signup) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		visit, err := saveTouch(ctx, tx, &su.Visit)
		if err != nil {
			return err
		}
		var first *int64
		if su.First != nil {
			if first, err = saveTouch(ctx, tx, su.First); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO people.signups (project_id, user_id, at, app, matched, touch_id, first_touch_id) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (project_id, user_id) DO NOTHING`, tx.Project, platdb.Text(su.UserID), platdb.MS(su.At), su.App, su.Matched, visit, first)
		return err
	})
}

func (s *pgRecords) signup(ctx context.Context, project, userID string) (out *Signup, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		var su Signup
		var v, f touchFrom
		err := tx.QueryRow(ctx, `SELECT s.user_id, s.at, s.app, s.matched, `+touchSelect("v")+`, `+touchSelect("f")+` FROM people.signups s
			LEFT JOIN people.touches v ON v.project_id = s.project_id AND v.id = s.touch_id LEFT JOIN people.touches f ON f.project_id = s.project_id AND f.id = s.first_touch_id
			WHERE s.project_id = $1 AND s.user_id = $2`, tx.Project, platdb.Text(userID)).
			Scan(append(append([]any{&su.UserID, &su.At, &su.App, &su.Matched}, v.into()...), f.into()...)...)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		su.At, su.Visit = su.At.UTC(), v.touch()
		if f.id != nil {
			t := f.touch()
			t.Session = 0
			su.First = &t
		}
		out = &su
		return nil
	})
	return out, err
}

func (s *pgRecords) forgetUser(ctx context.Context, project, userID string) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		return execAll(ctx, tx, []any{tx.Project, platdb.Text(userID)},
			`DELETE FROM people.signups WHERE project_id = $1 AND $2 IN ('', user_id)`,
			`UPDATE sales.payments SET user_id = '', named_user = '' WHERE project_id = $1 AND ($2 = '' OR user_id = $2 OR named_user = $2)`,
			`UPDATE sales.subscriptions SET named_user = '' WHERE project_id = $1 AND $2 IN ('', named_user)`)
	})
}

func (s *pgRecords) putFirstVisit(ctx context.Context, project, id string, t Touch) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		var known bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM people.people WHERE project_id = $1 AND cookie = $2 AND first_at IS NOT NULL)`, tx.Project, id).Scan(&known); err != nil || known {
			return err
		}
		touch, err := saveTouch(ctx, tx, &t)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO people.people (project_id, cookie, first_at, touch_id) VALUES ($1, $2, $3, $4)
			ON CONFLICT (project_id, cookie) DO UPDATE SET first_at = excluded.first_at, touch_id = excluded.touch_id`, tx.Project, id, platdb.MS(t.At), touch)
		return err
	})
}

func (s *pgRecords) firstVisit(ctx context.Context, project, id string) (out *Touch, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		var at time.Time
		var f touchFrom
		err := tx.QueryRow(ctx, `SELECT p.first_at, `+touchSelect("t")+` FROM people.people p LEFT JOIN people.touches t ON t.project_id = p.project_id AND t.id = p.touch_id
			WHERE p.project_id = $1 AND p.cookie = $2 AND p.first_at IS NOT NULL`, tx.Project, id).Scan(append([]any{&at}, f.into()...)...)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		t := f.touch()
		t.At, t.Session = at.UTC(), 0
		out = &t
		return nil
	})
	return out, err
}

func (s *pgRecords) firstSeen(ctx context.Context, project string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	err := s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT cookie, first_at FROM people.people WHERE project_id = $1 AND first_at IS NOT NULL`, tx.Project)
		if err != nil {
			return err
		}
		var id string
		var at time.Time
		_, err = pgx.ForEachRow(rows, []any{&id, &at}, func() error { out[id] = at.UTC(); return nil })
		return err
	})
	return out, err
}

func (s *pgRecords) forgetFirstVisit(ctx context.Context, project, id string) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE people.people SET first_at = NULL, touch_id = NULL WHERE project_id = $1 AND cookie = $2`, tx.Project, id)
		return err
	})
}

func (s *pgRecords) putCheckout(ctx context.Context, project, id string, t Touch, at time.Time) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		touch, err := saveTouch(ctx, tx, &t)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO sales.checkouts (project_id, external_id, returned_at, touch_id) VALUES ($1, $2, $3, $4) ON CONFLICT (project_id, external_id) DO NOTHING`,
			tx.Project, platdb.Text(id), platdb.MS(at), touch)
		return err
	})
}

func (s *pgRecords) checkout(ctx context.Context, project, id string) (t Touch, ok bool, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		var f touchFrom
		err := tx.QueryRow(ctx, `SELECT `+touchSelect("t")+` FROM sales.checkouts c LEFT JOIN people.touches t ON t.project_id = c.project_id AND t.id = c.touch_id
			WHERE c.project_id = $1 AND c.external_id = $2`, tx.Project, platdb.Text(id)).Scan(f.into()...)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		t, ok = f.touch(), err == nil
		return err
	})
	return t, ok, err
}

// purge forgets, in every project, checkout returns no payment came of, first
// visits past the cookie's life, and what nothing points at any more.
func (s *pgRecords) purge(ctx context.Context, now time.Time) error {
	return s.db.Every(ctx, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sales.checkouts c WHERE returned_at < $1
			AND NOT EXISTS (SELECT 1 FROM sales.payments p WHERE p.project_id = c.project_id AND p.checkout = c.external_id)`, platdb.MS(now.Add(-checkoutKeep))); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE people.people SET first_at = NULL, touch_id = NULL WHERE first_at < $1`, platdb.MS(now.Add(-firstVisitKeep))); err != nil {
			return err
		}
		return execAll(ctx, tx, nil,
			`DELETE FROM people.people p WHERE first_at IS NULL AND NOT EXISTS (SELECT 1 FROM analytics.visit_people v WHERE v.project_id = p.project_id AND v.person_id = p.id)`,
			`DELETE FROM people.touches t WHERE created_at < now() - interval '1 day'
				AND NOT EXISTS (SELECT 1 FROM people.people x WHERE x.project_id = t.project_id AND x.touch_id = t.id)
				AND NOT EXISTS (SELECT 1 FROM people.signups x WHERE x.project_id = t.project_id AND x.touch_id = t.id)
				AND NOT EXISTS (SELECT 1 FROM people.signups x WHERE x.project_id = t.project_id AND x.first_touch_id = t.id)
				AND NOT EXISTS (SELECT 1 FROM sales.checkouts x WHERE x.project_id = t.project_id AND x.touch_id = t.id)
				AND NOT EXISTS (SELECT 1 FROM sales.payments x WHERE x.project_id = t.project_id AND x.first_touch_id = t.id)
				AND NOT EXISTS (SELECT 1 FROM sales.payments x WHERE x.project_id = t.project_id AND x.last_touch_id = t.id)`)
	})
}

func (s *pgRecords) deletePeople(ctx context.Context, project string) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		return execAll(ctx, tx, []any{tx.Project}, `DELETE FROM people.signups WHERE project_id = $1`, `DELETE FROM sales.checkouts WHERE project_id = $1`,
			`DELETE FROM people.people WHERE project_id = $1`)
	})
}

func (s *pgRecords) deleteProject(ctx context.Context, project string) error {
	if err := s.deleteSales(ctx, project); err != nil {
		return err
	}
	if err := s.deletePeople(ctx, project); err != nil {
		return err
	}
	return s.write(ctx, project, func(tx platdb.Tx) error {
		return execAll(ctx, tx, []any{tx.Project}, `DELETE FROM people.touches WHERE project_id = $1`)
	})
}

func (s *pgRecords) projectRows(ctx context.Context, project string) (map[string]int64, error) {
	out := map[string]int64{}
	err := s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT 'signups', count(*) FROM people.signups WHERE project_id = $1
			UNION ALL SELECT 'checkouts', count(*) FROM sales.checkouts WHERE project_id = $1
			UNION ALL SELECT 'first_visits', count(*) FROM people.people WHERE project_id = $1 AND first_at IS NOT NULL
			UNION ALL SELECT 'payments', count(*) FROM sales.payments WHERE project_id = $1
			UNION ALL SELECT 'refunds', count(*) FROM sales.refunds WHERE project_id = $1
			UNION ALL SELECT 'disputes', count(*) FROM sales.disputes WHERE project_id = $1
			UNION ALL SELECT 'products', count(*) FROM sales.products WHERE project_id = $1
			UNION ALL SELECT 'subscriptions', count(*) FROM sales.subscriptions WHERE project_id = $1`, tx.Project)
		if err != nil {
			return err
		}
		var name string
		var n int64
		_, err = pgx.ForEachRow(rows, []any{&name, &n}, func() error { out[name] = n; return nil })
		return err
	})
	return out, err
}

// ---- payments and refunds ----

// externalID splits a payment's id into its provider and that provider's own
// id: payments of the project's server are app:<id> in answers.
func externalID(id string) (provider, external string) {
	if own, ok := strings.CutPrefix(id, "app:"); ok {
		return providerApp, own
	}
	return providerStripe, id
}

// connection is the row for the account a project's data comes from.
func (s *pgRecords) connection(ctx context.Context, tx platdb.Tx, project, provider string) (id int64, err error) {
	live := provider != providerStripe || s.live == nil || s.live(ctx, project)
	err = tx.QueryRow(ctx, `SELECT id FROM core.connections WHERE project_id = $1 AND provider = $2 AND account = '' AND live = $3`, tx.Project, provider, live).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO core.connections (project_id, provider, live) VALUES ($1, $2, $3)
			ON CONFLICT (project_id, provider, account, live) DO UPDATE SET live = excluded.live RETURNING id`, tx.Project, provider, live).Scan(&id)
	}
	return id, err
}

// pgPayments is payments and refunds as one list, refunds negative and with
// their payment's customer, match and credit; $1 is the project.
var pgPayments = `(SELECT p.id AS row_id, c.provider, p.external_id, p.kind, p.at, p.amount, p.currency, p.account_amount, p.account_currency, 'succeeded' AS status,
		'' AS parent, p.customer, p.payment_intent, p.invoice, p.subscription, p.checkout, p.named_user, p.billing_reason, p.user_id, p.matched_by, p.unmatched,
		p.first_from, p.last_from, p.first_touch_id, p.last_touch_id
	FROM sales.payments p JOIN core.connections c ON c.project_id = p.project_id AND c.id = p.connection_id WHERE p.project_id = $1
	UNION ALL
	SELECT r.id, c.provider, r.external_id, 'refund', r.at, -r.amount, r.currency, -r.account_amount, r.account_currency, r.status,
		coalesce(p.external_id, r.named_payment), coalesce(p.customer, ''), '', '', coalesce(p.subscription, ''), '', '', '', coalesce(p.user_id, ''), coalesce(p.matched_by, ''),
		coalesce(p.unmatched, ''), coalesce(p.first_from, ''), coalesce(p.last_from, ''), p.first_touch_id, p.last_touch_id
	FROM sales.refunds r JOIN core.connections c ON c.project_id = r.project_id AND c.id = r.connection_id
		LEFT JOIN sales.payments p ON p.project_id = r.project_id AND p.id = r.payment_id WHERE r.project_id = $1)`

var pgPaymentCols = `x.provider, x.external_id, x.kind, x.at, x.amount, x.currency, x.account_amount, x.account_currency, x.status, x.parent, x.customer, x.payment_intent,
	x.invoice, x.subscription, x.checkout, x.named_user, x.billing_reason, x.user_id, x.matched_by, x.unmatched, x.first_from, x.last_from, ` + touchSelect("f") + `, ` + touchSelect("l")

func queryPayments(ctx context.Context, tx platdb.Tx, tail string, args ...any) ([]*payment, error) {
	rows, err := tx.Query(ctx, `SELECT `+pgPaymentCols+` FROM `+pgPayments+` AS x LEFT JOIN people.touches f ON f.project_id = $1 AND f.id = x.first_touch_id
		LEFT JOIN people.touches l ON l.project_id = $1 AND l.id = x.last_touch_id WHERE `+tail, append([]any{tx.Project}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*payment, error) {
		var p payment
		var f, l touchFrom
		err := r.Scan(append(append([]any{&p.Provider, &p.ID, &p.Kind, &p.At, &p.Amount, &p.Currency, &p.AccountAmount, &p.AccountCurrency, &p.Status, &p.Parent, &p.Customer,
			&p.PaymentIntent, &p.Invoice, &p.Subscription, &p.Checkout, &p.RefUser, &p.BillingReason, &p.UserID, &p.MatchedBy, &p.Unmatched, &p.FirstFrom, &p.LastFrom},
			f.into()...), l.into()...)...)
		p.At, p.First, p.Last = p.At.UTC(), f.touch(), l.touch()
		p.First.Session, p.Last.Session = 0, 0
		if p.Provider == providerApp {
			p.ID = "app:" + p.ID
			if p.Parent != "" {
				p.Parent = "app:" + p.Parent
			}
		}
		p.Renewal = p.Kind == kindRenewal && !renewalReasons[p.BillingReason]
		return &p, err
	})
}

func onePayment(ctx context.Context, tx platdb.Tx, id string) (*payment, error) {
	provider, external := externalID(platdb.Text(id))
	ps, err := queryPayments(ctx, tx, `x.provider = $2 AND x.external_id = $3 LIMIT 1`, provider, external)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return ps[0], nil
}

func (s *pgRecords) getPayment(ctx context.Context, project, id string) (p *payment, err error) {
	if id == "" {
		return nil, nil
	}
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		p, err = onePayment(ctx, tx, id)
		return err
	})
	return p, err
}

// putPayment saves a payment as it now is; see attrStore.putPayment for what
// it keeps of the row it finds.
func (s *pgRecords) putPayment(ctx context.Context, project string, p payment) (*payment, error) {
	err := s.write(ctx, project, func(tx platdb.Tx) error {
		conn, err := s.connection(ctx, tx, project, p.Provider)
		if err != nil {
			return err
		}
		if p.Kind == kindRefund {
			return putRefund(ctx, tx, conn, &p)
		}
		old, err := onePayment(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if old != nil {
			p.keep(old)
		}
		_, external := externalID(p.ID)
		first, err := saveTouch(ctx, tx, &p.First)
		if err != nil {
			return err
		}
		last, err := saveTouch(ctx, tx, &p.Last)
		if err != nil {
			return err
		}
		kind := p.Kind
		if p.Renewal {
			kind = kindRenewal
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO sales.payments AS p (project_id, connection_id, external_id, at, kind, amount, currency, account_amount, account_currency,
				customer, payment_intent, invoice, subscription, checkout, billing_reason, named_user, user_id, matched_by, unmatched, first_from, first_touch_id, last_from, last_touch_id)
			VALUES ($1, coalesce((SELECT connection_id FROM sales.payments e JOIN core.connections c ON c.project_id = e.project_id AND c.id = e.connection_id
					WHERE e.project_id = $1 AND e.external_id = $3 AND c.provider = $24 LIMIT 1), $2),
				$3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23)
			ON CONFLICT (project_id, connection_id, external_id) DO UPDATE SET at = excluded.at, kind = excluded.kind, amount = excluded.amount, currency = excluded.currency,
				account_amount = excluded.account_amount, account_currency = excluded.account_currency, customer = excluded.customer, payment_intent = excluded.payment_intent,
				invoice = excluded.invoice, subscription = excluded.subscription, checkout = excluded.checkout, billing_reason = excluded.billing_reason, named_user = excluded.named_user
			RETURNING id`, tx.Project, conn, platdb.Text(external), platdb.MS(p.At), kind, p.Amount, p.Currency, p.AccountAmount, p.AccountCurrency, p.Customer, p.PaymentIntent, p.Invoice,
			p.Subscription, p.Checkout, p.BillingReason, platdb.Text(p.RefUser), p.UserID, p.MatchedBy, p.Unmatched, p.FirstFrom, first, p.LastFrom, last, p.Provider).Scan(&id); err != nil {
			return err
		}
		if err := putLines(ctx, tx, conn, id, p.Lines); err != nil {
			return err
		}
		// Refunds and disputes that came before it.
		return execAll(ctx, tx, []any{tx.Project, id, platdb.Text(external), p.Provider},
			`UPDATE sales.refunds r SET payment_id = $2 FROM core.connections c WHERE r.project_id = $1 AND r.payment_id IS NULL AND r.named_payment = $3
				AND c.project_id = r.project_id AND c.id = r.connection_id AND c.provider = $4`,
			`UPDATE sales.disputes d SET payment_id = $2 FROM core.connections c WHERE d.project_id = $1 AND d.payment_id IS NULL AND d.named_payment = $3
				AND c.project_id = d.project_id AND c.id = d.connection_id AND c.provider = $4`)
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// refundStatus is a refund's status, in our words for those we don't know.
func refundStatus(s string) string {
	switch s {
	case "succeeded", "pending", "requires_action", "failed", "canceled":
		return s
	case "":
		return "succeeded"
	}
	return "pending"
}

func putRefund(ctx context.Context, tx platdb.Tx, conn int64, p *payment) error {
	_, external := externalID(p.ID)
	parent := ""
	if p.Parent != "" {
		_, parent = externalID(p.Parent)
	}
	p.Status = refundStatus(p.Status)
	_, err := tx.Exec(ctx, `INSERT INTO sales.refunds AS r (project_id, connection_id, external_id, payment_id, named_payment, at, amount, currency, account_amount, account_currency, status)
		VALUES ($1, coalesce((SELECT e.connection_id FROM sales.refunds e JOIN core.connections c ON c.project_id = e.project_id AND c.id = e.connection_id
				WHERE e.project_id = $1 AND e.external_id = $3 AND c.provider = $11 LIMIT 1), $2), $3,
			(SELECT q.id FROM sales.payments q JOIN core.connections c ON c.project_id = q.project_id AND c.id = q.connection_id
				WHERE q.project_id = $1 AND q.external_id = $4 AND c.provider = $11 LIMIT 1), $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (project_id, connection_id, external_id) DO UPDATE SET payment_id = coalesce(excluded.payment_id, r.payment_id),
			named_payment = CASE WHEN excluded.named_payment <> '' THEN excluded.named_payment ELSE r.named_payment END, at = excluded.at, amount = excluded.amount,
			currency = excluded.currency, account_amount = excluded.account_amount, account_currency = excluded.account_currency, status = excluded.status`,
		tx.Project, conn, platdb.Text(external), platdb.Text(parent), platdb.MS(p.At), -p.Amount, p.Currency, -p.AccountAmount, p.AccountCurrency, p.Status, p.Provider)
	return err
}

// putLines keeps what a payment was for. The first full account of it stays:
// an invoice and its checkout say the same.
func putLines(ctx context.Context, tx platdb.Tx, conn, payment int64, lines []payLine) error {
	if len(lines) == 0 {
		return nil
	}
	var full bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sales.payment_lines WHERE project_id = $1 AND payment_id = $2 AND amount IS NOT NULL)`, tx.Project, payment).Scan(&full); err != nil || full {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sales.payment_lines WHERE project_id = $1 AND payment_id = $2`, tx.Project, payment); err != nil {
		return err
	}
	for i, l := range lines {
		product, err := productRow(ctx, tx, conn, l.Product, l.ProductName, false, true)
		if err != nil {
			return err
		}
		price, err := priceRow(ctx, tx, conn, product, l.Price)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sales.payment_lines (project_id, payment_id, line, product_id, price_id, description, quantity, amount) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			tx.Project, payment, i+1, product, price, platdb.Text(l.Description), l.Quantity, l.Amount); err != nil {
			return err
		}
	}
	return nil
}

func (s *pgRecords) setMatch(ctx context.Context, project string, p *payment) error {
	if p.Kind == kindRefund {
		return nil // its payment's
	}
	return s.write(ctx, project, func(tx platdb.Tx) error {
		first, err := saveTouch(ctx, tx, &p.First)
		if err != nil {
			return err
		}
		last, err := saveTouch(ctx, tx, &p.Last)
		if err != nil {
			return err
		}
		provider, external := externalID(p.ID)
		_, err = tx.Exec(ctx, `UPDATE sales.payments p SET kind = $4, user_id = $5, matched_by = $6, unmatched = $7, first_from = $8, first_touch_id = $9, last_from = $10, last_touch_id = $11
			FROM core.connections c WHERE p.project_id = $1 AND p.external_id = $3 AND c.project_id = p.project_id AND c.id = p.connection_id AND c.provider = $2`,
			tx.Project, provider, platdb.Text(external), p.Kind, platdb.Text(p.UserID), p.MatchedBy, platdb.Text(p.Unmatched), p.FirstFrom, first, p.LastFrom, last)
		return err
	})
}

func (s *pgRecords) payments(ctx context.Context, project string, q payQuery) (out []*payment, err error) {
	a := args{nil} // $1, the project
	where := `x.status NOT IN ('failed', 'canceled')`
	add := func(cond string, v any) { where += ` AND ` + cond + ` ` + a.add(v) }
	if q.Provider != "" {
		add(`x.provider =`, q.Provider)
	}
	if q.Currency != "" {
		add(`x.account_currency =`, q.Currency)
	}
	if q.User != "" {
		add(`x.user_id =`, q.User)
	}
	if !q.From.IsZero() {
		add(`x.at >=`, platdb.MS(q.From))
	}
	if !q.To.IsZero() {
		add(`x.at <`, platdb.MS(q.To))
	}
	if !q.Refunds {
		where += ` AND x.kind <> 'refund'`
	}
	if q.Unmatched {
		where += ` AND x.matched_by = ''`
	}
	if q.Newest > 0 {
		where += ` ORDER BY x.at DESC, x.external_id COLLATE "C" DESC LIMIT ` + a.add(q.Newest)
	} else {
		where += ` ORDER BY x.at, x.external_id COLLATE "C"`
	}
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		out, err = queryPayments(ctx, tx, where, a[1:]...)
		return err
	})
	return out, err
}

func (s *pgRecords) firstPayment(ctx context.Context, project, id, customer, user string, at time.Time) (p *payment, err error) {
	if customer == "" && user == "" {
		return nil, nil
	}
	provider, external := externalID(platdb.Text(id))
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		ps, err := queryPayments(ctx, tx, `x.kind <> 'refund' AND NOT (x.provider = $2 AND x.external_id = $3) AND x.at <= $4 AND ($5 <> '' AND x.customer = $5 OR $6 <> '' AND x.user_id = $6)
			ORDER BY x.at, x.external_id COLLATE "C" LIMIT 1`, provider, external, platdb.MS(at), customer, platdb.Text(user))
		if err == nil && len(ps) == 1 {
			p = ps[0]
		}
		return err
	})
	return p, err
}

func (s *pgRecords) firstPayments(ctx context.Context, project, provider, currency string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	err := s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT CASE WHEN p.user_id <> '' THEN 'u:' || p.user_id WHEN p.customer <> '' THEN 'c:' || p.customer
				ELSE 'p:' || CASE WHEN c.provider = 'app' THEN 'app:' ELSE '' END || p.external_id END AS who, min(p.at)
			FROM sales.payments p JOIN core.connections c ON c.project_id = p.project_id AND c.id = p.connection_id
			WHERE p.project_id = $1 AND c.provider = $2 AND p.account_currency = $3 GROUP BY who`, tx.Project, provider, currency)
		if err != nil {
			return err
		}
		var who string
		var at time.Time
		_, err = pgx.ForEachRow(rows, []any{&who, &at}, func() error { out[who] = at.UTC(); return nil })
		return err
	})
	return out, err
}

func (s *pgRecords) hasPayments(ctx context.Context, project, provider string) (has bool) {
	_ = s.in(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.connections c WHERE c.project_id = $1 AND c.provider = $2 AND (
			EXISTS (SELECT 1 FROM sales.payments p WHERE p.project_id = $1 AND p.connection_id = c.id) OR EXISTS (SELECT 1 FROM sales.refunds r WHERE r.project_id = $1 AND r.connection_id = c.id)))`,
			tx.Project, provider).Scan(&has)
	})
	return has
}

func (s *pgRecords) putDispute(ctx context.Context, project string, d dispute) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		conn, err := s.connection(ctx, tx, project, d.Provider)
		if err != nil {
			return err
		}
		_, external := externalID(d.Payment)
		_, err = tx.Exec(ctx, `INSERT INTO sales.disputes AS d (project_id, connection_id, external_id, payment_id, named_payment, at, amount, currency, reason, status, updated_at)
			VALUES ($1, $2, $3, (SELECT p.id FROM sales.payments p JOIN core.connections c ON c.project_id = p.project_id AND c.id = p.connection_id
				WHERE p.project_id = $1 AND p.external_id = $4 AND c.provider = $11 LIMIT 1), $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (project_id, connection_id, external_id) DO UPDATE SET payment_id = coalesce(excluded.payment_id, d.payment_id), amount = excluded.amount,
				reason = excluded.reason, status = excluded.status, updated_at = excluded.updated_at WHERE excluded.updated_at >= d.updated_at`,
			tx.Project, conn, d.ID, external, platdb.MS(d.At), d.Amount, d.Currency, d.Reason, d.Status, platdb.MS(d.Updated), d.Provider)
		return err
	})
}

func (s *pgRecords) sales(ctx context.Context, project string) (map[int64]sale, error) {
	out := map[int64]sale{}
	err := s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT t.visit_id, sum(p.amount)::bigint, max(p.currency) FROM sales.checkouts c
			JOIN people.touches t ON t.project_id = c.project_id AND t.id = c.touch_id JOIN sales.payments p ON p.project_id = c.project_id AND p.checkout = c.external_id
			WHERE c.project_id = $1 AND t.visit_id IS NOT NULL AND p.kind = 'payment' GROUP BY t.visit_id`, tx.Project)
		if err != nil {
			return err
		}
		var visit int64
		var v sale
		_, err = pgx.ForEachRow(rows, []any{&visit, &v.amount, &v.currency}, func() error { out[visit] = v; return nil })
		return err
	})
	return out, err
}

func (s *pgRecords) deleteSales(ctx context.Context, project string) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		return execAll(ctx, tx, []any{tx.Project}, `DELETE FROM sales.refunds WHERE project_id = $1`, `DELETE FROM sales.disputes WHERE project_id = $1`,
			`DELETE FROM sales.payments WHERE project_id = $1`, `DELETE FROM sales.subscriptions WHERE project_id = $1`, `DELETE FROM sales.products WHERE project_id = $1`,
			`DELETE FROM core.connections WHERE project_id = $1 AND provider IN ('stripe', 'app')`)
	})
}

// ---- products and prices ----

// productRow is a product's row; a name from the provider's list (catalog)
// replaces one taken from a line, and only that list says it is active.
func productRow(ctx context.Context, tx platdb.Tx, conn int64, external, name string, catalog, active bool) (id int64, err error) {
	err = tx.QueryRow(ctx, `INSERT INTO sales.products AS p (project_id, connection_id, external_id, name, active) VALUES ($1, $2, $3, $4, $6)
		ON CONFLICT (project_id, connection_id, external_id) DO UPDATE SET name = CASE WHEN excluded.name <> '' AND ($5 OR p.name = '') THEN excluded.name ELSE p.name END,
			active = CASE WHEN $5 THEN excluded.active ELSE p.active END RETURNING id`,
		tx.Project, conn, external, platdb.Text(strings.TrimSpace(name)), catalog, active).Scan(&id)
	return id, err
}

func priceRow(ctx context.Context, tx platdb.Tx, conn, product int64, p payPrice) (*int64, error) {
	if p.ID == "" {
		return nil, nil
	}
	var every *string
	if p.Every != "" {
		every = &p.Every
	}
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO sales.prices AS p (project_id, connection_id, external_id, product_id, unit_amount, currency, every, every_count) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (project_id, connection_id, external_id) DO UPDATE SET unit_amount = coalesce(excluded.unit_amount, p.unit_amount),
			currency = CASE WHEN excluded.currency <> '' THEN excluded.currency ELSE p.currency END, every = coalesce(excluded.every, p.every),
			every_count = CASE WHEN excluded.every IS NULL THEN p.every_count ELSE excluded.every_count END RETURNING id`,
		tx.Project, conn, p.ID, product, p.UnitAmount, p.Currency, every, max(p.Count, 1)).Scan(&id)
	return &id, err
}

// putItems notes products when only their ids are known: a payment whose lines
// came with it already says more.
func (s *pgRecords) putItems(ctx context.Context, project, kind, ref string, products []string) error {
	col := map[string]string{itemInvoice: "invoice", itemCheckout: "checkout"}[kind]
	if ref == "" || len(products) == 0 || col == "" {
		return nil // a subscription's are saved with it
	}
	return s.write(ctx, project, func(tx platdb.Tx) error {
		conn, err := s.connection(ctx, tx, project, providerStripe)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT p.id FROM sales.payments p WHERE p.project_id = $1 AND p.`+col+` = $2
			AND NOT EXISTS (SELECT 1 FROM sales.payment_lines l WHERE l.project_id = p.project_id AND l.payment_id = p.id)`, tx.Project, ref)
		if err != nil {
			return err
		}
		payments, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		line := 0
		seen := map[string]bool{}
		for _, ext := range products {
			if ext == "" || seen[ext] {
				continue
			}
			seen[ext] = true
			product, err := productRow(ctx, tx, conn, ext, "", false, true)
			if err != nil {
				return err
			}
			line++
			if _, err := tx.Exec(ctx, `INSERT INTO sales.payment_lines (project_id, payment_id, line, product_id) SELECT $1, unnest($2::bigint[]), $3, $4`, tx.Project, payments, line, product); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *pgRecords) items(ctx context.Context, project string) (itemIndex, error) {
	out := itemIndex{}
	err := s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT 'payment', CASE WHEN c.provider = 'app' THEN 'app:' ELSE '' END || p.external_id, d.external_id FROM sales.payment_lines l
				JOIN sales.payments p ON p.project_id = l.project_id AND p.id = l.payment_id JOIN core.connections c ON c.project_id = p.project_id AND c.id = p.connection_id
				JOIN sales.products d ON d.project_id = l.project_id AND d.id = l.product_id WHERE l.project_id = $1
			UNION SELECT 'sub', s.external_id, d.external_id FROM sales.subscription_items i JOIN sales.subscriptions s ON s.project_id = i.project_id AND s.id = i.subscription_id
				JOIN sales.products d ON d.project_id = i.project_id AND d.id = i.product_id WHERE i.project_id = $1`, tx.Project)
		if err != nil {
			return err
		}
		var kind, ref, product string
		_, err = pgx.ForEachRow(rows, []any{&kind, &ref, &product}, func() error {
			k := [2]string{kind, ref}
			out[k] = append(out[k], product)
			return nil
		})
		return err
	})
	return out, err
}

func (s *pgRecords) putProductName(ctx context.Context, project, id, name string, fromCatalog, active bool) error {
	if id == "" || strings.TrimSpace(name) == "" {
		return nil
	}
	return s.write(ctx, project, func(tx platdb.Tx) error {
		conn, err := s.connection(ctx, tx, project, providerStripe)
		if err == nil {
			_, err = productRow(ctx, tx, conn, id, name, fromCatalog, active)
		}
		return err
	})
}

func (s *pgRecords) products(ctx context.Context, project string) (out []StripeProduct, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT external_id, name, active FROM sales.products WHERE project_id = $1 AND name <> '' ORDER BY external_id COLLATE "C"`, tx.Project)
		if err != nil {
			return err
		}
		var p StripeProduct
		_, err = pgx.ForEachRow(rows, []any{&p.ID, &p.Name, &p.Active}, func() error { out = append(out, p); return nil })
		return err
	})
	return out, err
}

// ---- subscriptions ----

// putSubscription saves a subscription unless newer news of it was applied,
// and notes the change.
func (s *pgRecords) putSubscription(ctx context.Context, project string, sub subscription) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		conn, err := s.connection(ctx, tx, project, providerStripe)
		if err != nil {
			return err
		}
		share := 1.0
		if sub.Discounted {
			share = sub.Share
		}
		var id int64
		newest := true
		err = tx.QueryRow(ctx, `INSERT INTO sales.subscriptions AS s (project_id, connection_id, external_id, customer, named_user, status, monthly, currency, paid_share, discount_ends_at,
				started_at, trial_ends_at, cancels_at, ended_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			ON CONFLICT (project_id, connection_id, external_id) DO UPDATE SET customer = excluded.customer, status = excluded.status, monthly = excluded.monthly, currency = excluded.currency,
				named_user = CASE WHEN excluded.named_user <> '' THEN excluded.named_user ELSE s.named_user END, paid_share = excluded.paid_share, discount_ends_at = excluded.discount_ends_at,
				started_at = excluded.started_at, trial_ends_at = excluded.trial_ends_at, cancels_at = excluded.cancels_at, ended_at = excluded.ended_at, updated_at = excluded.updated_at
			WHERE s.updated_at IS NULL OR excluded.updated_at >= s.updated_at RETURNING id`,
			tx.Project, conn, sub.ID, sub.Customer, platdb.Text(sub.RefUser), sub.Status, sub.Monthly, sub.Currency, share, nullTime(sub.ShareEnds), nullTime(sub.Started), nullTime(sub.TrialEnds),
			nullTime(sub.Cancels), nullTime(sub.Ended), platdb.MS(sub.Updated)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) { // older news: only history takes it
			newest = false
			err = tx.QueryRow(ctx, `SELECT id FROM sales.subscriptions WHERE project_id = $1 AND connection_id = $2 AND external_id = $3`, tx.Project, conn, sub.ID).Scan(&id)
		}
		if err != nil {
			return err
		}
		at := sub.Updated
		if sub.Status == "canceled" && !sub.Ended.IsZero() {
			at = sub.Ended
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sales.subscription_changes (project_id, subscription_id, at, status, monthly, currency, cancels_at)
			SELECT $1, $2, $3, $4, $5, $6, $7 WHERE NOT EXISTS (SELECT 1 FROM (SELECT * FROM sales.subscription_changes WHERE project_id = $1 AND subscription_id = $2 AND at <= $3
				ORDER BY at DESC LIMIT 1) AS last WHERE last.status = $4 AND last.monthly = $5 AND last.currency = $6 AND last.cancels_at IS NOT DISTINCT FROM $7)
			ON CONFLICT (project_id, subscription_id, at) DO UPDATE SET status = excluded.status, monthly = excluded.monthly, currency = excluded.currency, cancels_at = excluded.cancels_at`,
			tx.Project, id, platdb.MS(at), sub.Status, sub.Monthly, sub.Currency, nullTime(sub.Cancels)); err != nil {
			return err
		}
		if !newest || len(sub.Items) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sales.subscription_items WHERE project_id = $1 AND subscription_id = $2`, tx.Project, id); err != nil {
			return err
		}
		for i, it := range sub.Items {
			product, err := productRow(ctx, tx, conn, it.Product, "", false, true)
			if err != nil {
				return err
			}
			price, err := priceRow(ctx, tx, conn, product, it.Price)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sales.subscription_items (project_id, subscription_id, item, product_id, price_id, quantity) VALUES ($1, $2, $3, $4, $5, $6)`,
				tx.Project, id, i+1, product, price, max(it.Quantity, 1)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *pgRecords) setSubscriptionRef(ctx context.Context, project, id, user string) error {
	return s.write(ctx, project, func(tx platdb.Tx) error {
		conn, err := s.connection(ctx, tx, project, providerStripe)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO sales.subscriptions (project_id, connection_id, external_id, status, monthly, currency, named_user) VALUES ($1, $2, $3, 'incomplete', 0, '', $4)
			ON CONFLICT (project_id, connection_id, external_id) DO UPDATE SET named_user = excluded.named_user`, tx.Project, conn, id, platdb.Text(user))
		return err
	})
}

func (s *pgRecords) subscriptionRef(ctx context.Context, project, id string) (user string) {
	_ = s.in(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT named_user FROM sales.subscriptions WHERE project_id = $1 AND external_id = $2 ORDER BY updated_at DESC NULLS LAST LIMIT 1`, tx.Project, id).Scan(&user)
	})
	return user
}

func (s *pgRecords) activeSubscriptions(ctx context.Context, project string, now time.Time) (subs []subscription, rates map[string]float64, err error) {
	rates = map[string]float64{}
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT s.external_id, s.customer, s.status, s.currency, s.monthly, CASE WHEN s.discount_ends_at IS NULL OR s.discount_ends_at > $2 THEN s.paid_share ELSE 1 END,
				p.amount, p.account_amount, p.account_currency
			FROM sales.subscriptions s LEFT JOIN LATERAL (SELECT amount, account_amount, account_currency FROM sales.payments p WHERE p.project_id = s.project_id
				AND p.subscription = s.external_id AND p.subscription <> '' AND p.amount > 0 ORDER BY p.at DESC LIMIT 1) AS p ON true
			WHERE s.project_id = $1 AND s.status IN ('active', 'past_due') AND s.monthly > 0 ORDER BY s.external_id COLLATE "C"`, tx.Project, platdb.MS(now))
		if err != nil {
			return err
		}
		var sub subscription
		var amount, account *int64
		var currency *string
		_, err = pgx.ForEachRow(rows, []any{&sub.ID, &sub.Customer, &sub.Status, &sub.Currency, &sub.Monthly, &sub.Share, &amount, &account, &currency}, func() error {
			subs = append(subs, sub)
			if amount != nil {
				rates[sub.ID+"/"+*currency] = float64(*account) / float64(*amount)
			}
			return nil
		})
		return err
	})
	return subs, rates, err
}
