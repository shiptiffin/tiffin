package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

// analyticsMove brings analytics.db and attribution.db over. It is not
// registered yet: rehearsal.go tries it on a copy first.
func analyticsMove(live func(ctx context.Context, project string) bool) platdb.Move {
	return platdb.Move{Name: "analytics", File: "analytics/attribution.db", Attach: map[string]string{"stats": "analytics/analytics.db"},
		Copy: func(ctx context.Context, m *platdb.Mover) error { return moveAnalytics(ctx, m, live) },
		Tables: []string{"people.touches", "people.people", "people.signups", "core.connections", "sales.products", "sales.prices", "sales.checkouts", "sales.payments",
			"sales.payment_lines", "sales.refunds", "sales.disputes", "sales.subscriptions", "sales.subscription_items", "sales.subscription_changes",
			"analytics.visits", "analytics.visit_people", "analytics.events", "analytics.daily", "analytics.vitals"}}
}

type scanFn = func(...any) error

// tables gathers rows for tables that are small enough to hold.
type tables struct {
	m     *platdb.Mover
	rows  map[string][][]any
	ids   map[string]int64
	keyed map[string]int64 // what a row stands for: its id
}

// id is the row that key stands for in table, new the first time.
func (t *tables) id(table, key string) (id int64, isNew bool) {
	k := table + "\x00" + key
	if id := t.keyed[k]; id != 0 {
		return id, false
	}
	t.ids[table]++
	t.keyed[k] = t.ids[table]
	return t.ids[table], true
}

func (t *tables) add(table string, row ...any) { t.rows[table] = append(t.rows[table], row) }

// each reads rows of the old files; project ids replace their names, and
// those of deleted projects are left behind.
func (t *tables) each(ctx context.Context, from, query string, into []any, fn func(uid string)) error {
	var project string
	rows, err := t.m.Old.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(append([]any{&project}, into...)...); err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		if uid, ok := t.m.ID(project); ok {
			fn(uid)
		} else {
			t.m.Rows[from+", left behind"]++
		}
	}
	return rows.Err()
}

func (t *tables) touch(uid string, v Touch) *int64 {
	if v == (Touch{}) {
		return nil
	}
	id, isNew := t.id("people.touches", fmt.Sprintf("%s|%+v", uid, v))
	if isNew {
		var visit *int64
		if v.Session != 0 {
			visit = &v.Session
		}
		T := platdb.Text
		t.add("people.touches", uid, id, visit, nullTime(v.At), T(v.Source), T(v.RefHost), T(v.UTMSource), T(v.UTMMedium), T(v.UTMCampaign), T(v.Landing), T(v.Country))
	}
	return &id
}

// touchScan reads the columns prefix+(at, source, ...) of a table.
type touchScan struct {
	at int64
	t  Touch
}

func (s *touchScan) into() []any {
	return []any{&s.at, &s.t.Source, &s.t.RefHost, &s.t.UTMSource, &s.t.UTMMedium, &s.t.UTMCampaign, &s.t.Landing, &s.t.Country}
}

func (s *touchScan) touch() Touch {
	t := s.t
	t.At = fromMS(s.at)
	return t
}

func moveAnalytics(ctx context.Context, m *platdb.Mover, live func(context.Context, string) bool) error {
	t := &tables{m: m, rows: map[string][][]any{}, ids: map[string]int64{}, keyed: map[string]int64{}}
	if err := t.people(ctx); err != nil {
		return err
	}
	if err := t.sales(ctx, live); err != nil {
		return err
	}
	visits, err := t.visits(ctx)
	if err != nil {
		return err
	}
	for _, w := range []struct {
		table string
		cols  []string
	}{
		{"people.touches", []string{"project_id", "id", "visit_id", "at", "source", "ref_host", "utm_source", "utm_medium", "utm_campaign", "landing", "country"}},
		{"people.people", []string{"project_id", "id", "cookie", "first_at", "touch_id"}},
		{"people.signups", []string{"project_id", "user_id", "at", "app", "matched", "touch_id", "first_touch_id"}},
		{"core.connections", []string{"project_id", "id", "provider", "live"}},
		{"sales.products", []string{"project_id", "id", "connection_id", "external_id", "name", "active"}},
		{"sales.checkouts", []string{"project_id", "external_id", "returned_at", "touch_id"}},
		{"sales.payments", []string{"project_id", "id", "connection_id", "external_id", "at", "kind", "amount", "currency", "account_amount", "account_currency", "customer", "payment_intent",
			"invoice", "subscription", "checkout", "billing_reason", "named_user", "user_id", "matched_by", "unmatched", "first_from", "first_touch_id", "last_from", "last_touch_id"}},
		{"sales.payment_lines", []string{"project_id", "payment_id", "line", "product_id"}},
		{"sales.refunds", []string{"project_id", "id", "connection_id", "external_id", "payment_id", "named_payment", "at", "amount", "currency", "account_amount", "account_currency", "status"}},
		{"sales.subscriptions", []string{"project_id", "id", "connection_id", "external_id", "customer", "named_user", "status", "monthly", "currency", "paid_share", "discount_ends_at",
			"started_at", "ended_at", "updated_at"}},
		{"sales.subscription_items", []string{"project_id", "subscription_id", "item", "product_id"}},
		{"sales.subscription_changes", []string{"project_id", "subscription_id", "at", "status", "monthly", "currency"}},
		{"analytics.visits", []string{"project_id", "id", "app", "started_at", "country", "browser", "os", "device"}},
		{"analytics.visit_people", []string{"project_id", "visit_id", "person_id", "first_at"}},
	} {
		if err := m.Put(ctx, w.table, w.cols, t.rows[w.table]); err != nil {
			return err
		}
	}
	for table, last := range t.ids { // new rows count on from here
		if _, err := m.Tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence($1, 'id'), $2)`, table, last); err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
	}
	return moveEvents(ctx, m, visits)
}

func (t *tables) people(ctx context.Context) error {
	var id string
	var first touchScan
	if err := t.each(ctx, "first visits", `SELECT project, id, at, source, ref_host, utm_source, utm_medium, utm_campaign, landing, country FROM first_visits`,
		append([]any{&id}, first.into()...), func(uid string) {
			n, _ := t.id("people.people", uid+"|"+id)
			v := first.touch()
			t.add("people.people", uid, n, id, nullTime(v.At), t.touch(uid, v))
		}); err != nil {
		return err
	}
	var user, app, matched string
	var at, session int64
	var visit, ft touchScan
	return t.each(ctx, "sign-ups", `SELECT project, user_id, at, app, matched, session, 0, source, ref_host, utm_source, utm_medium, utm_campaign, landing, country,
		first_at, first_source, first_ref_host, first_utm_source, first_utm_medium, first_utm_campaign, first_landing, first_country FROM signups`,
		append(append([]any{&user, &at, &app, &matched, &session}, visit.into()...), ft.into()...), func(uid string) {
			v := visit.touch()
			v.Session = session
			var firstTouch *int64
			if ft.at != 0 {
				firstTouch = t.touch(uid, ft.touch())
			}
			t.add("people.signups", uid, platdb.Text(user), fromMS(at), app, matched, t.touch(uid, v), firstTouch)
		})
}

func (t *tables) sales(ctx context.Context, live func(context.Context, string) bool) error {
	liveOf := map[string]bool{}
	names, err := t.m.State.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, n := range names {
		if uid, ok := t.m.ID(n); ok {
			liveOf[uid] = live(ctx, n)
		}
	}
	conn := func(uid, provider string) int64 {
		id, isNew := t.id("core.connections", uid+"|"+provider)
		if isNew {
			t.add("core.connections", uid, id, provider, provider != providerStripe || liveOf[uid])
		}
		return id
	}

	var id, name, kind, ref, product string
	var active bool
	if err := t.each(ctx, "products", `SELECT project, id, name, active FROM stripe_products`, []any{&id, &name, &active}, func(uid string) {
		n, _ := t.id("sales.products", uid+"|"+id)
		t.add("sales.products", uid, n, conn(uid, providerStripe), id, platdb.Text(name), active)
	}); err != nil {
		return err
	}
	index := map[string]itemIndex{}
	productID := func(uid, ext string) int64 {
		n, isNew := t.id("sales.products", uid+"|"+ext)
		if isNew {
			t.add("sales.products", uid, n, conn(uid, providerStripe), ext, "", true)
		}
		return n
	}
	if err := t.each(ctx, "items", `SELECT project, kind, ref, product FROM stripe_items ORDER BY project, kind, ref, product`, []any{&kind, &ref, &product}, func(uid string) {
		if index[uid] == nil {
			index[uid] = itemIndex{}
		}
		k := [2]string{kind, ref}
		index[uid][k] = append(index[uid][k], product)
	}); err != nil {
		return err
	}

	var at, session int64
	var back touchScan
	if err := t.each(ctx, "checkouts", `SELECT project, checkout_id, at, session, visit_at, source, ref_host, utm_source, utm_medium, utm_campaign, landing, country FROM checkouts`,
		append([]any{&id, &at, &session}, back.into()...), func(uid string) {
			v := back.touch()
			v.Session = session
			t.add("sales.checkouts", uid, platdb.Text(id), fromMS(at), t.touch(uid, v))
		}); err != nil {
		return err
	}

	T := platdb.Text
	pays := map[string][]*payment{}
	rows, err := t.m.Old.QueryContext(ctx, `SELECT `+paymentCols+`, project FROM payments ORDER BY at, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var project string
		p, err := scanPayment(withLast{rows, &project})
		if err != nil {
			return err
		}
		if uid, ok := t.m.ID(project); ok {
			pays[uid] = append(pays[uid], p)
		} else {
			t.m.Rows["payments, left behind"]++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for uid, list := range pays {
		for _, p := range list {
			if p.Kind == kindRefund {
				continue
			}
			if p.Status != "succeeded" {
				return fmt.Errorf("payment %s is %s", p.ID, p.Status)
			}
			n, _ := t.id("sales.payments", uid+"|"+p.ID)
			_, ext := externalID(p.ID)
			t.add("sales.payments", uid, n, conn(uid, p.Provider), T(ext), p.At, p.Kind, p.Amount, p.Currency, p.AccountAmount, p.AccountCurrency, p.Customer, p.PaymentIntent, p.Invoice,
				p.Subscription, p.Checkout, p.BillingReason, T(p.RefUser), T(p.UserID), p.MatchedBy, T(p.Unmatched), p.FirstFrom, t.touch(uid, p.First), p.LastFrom, t.touch(uid, p.Last))
			for i, ext := range index[uid].productsOf(p) {
				t.add("sales.payment_lines", uid, n, i+1, productID(uid, ext))
			}
		}
		for _, p := range list {
			if p.Kind != kindRefund {
				continue
			}
			n, _ := t.id("sales.refunds", uid+"|"+p.ID)
			_, ext := externalID(p.ID)
			var parent *int64
			named := ""
			if p.Parent != "" {
				_, named = externalID(p.Parent)
				if id := t.keyed["sales.payments\x00"+uid+"|"+p.Parent]; id != 0 {
					parent = &id
				}
			}
			t.add("sales.refunds", uid, n, conn(uid, p.Provider), T(ext), parent, T(named), p.At, -p.Amount, p.Currency, -p.AccountAmount, p.AccountCurrency, refundStatus(p.Status))
		}
	}

	var customer, status, currency, user string
	var monthly, started, ended, updated, ends int64
	var share float64
	return t.each(ctx, "subscriptions", `SELECT s.project, s.id, s.customer, s.status, s.currency, s.monthly, s.ref_user, s.started, s.ended, s.updated, coalesce(d.factor, 1), coalesce(d.ends, 0)
		FROM subscriptions s LEFT JOIN subscription_discounts d ON d.project = s.project AND d.id = s.id`,
		[]any{&id, &customer, &status, &currency, &monthly, &user, &started, &ended, &updated, &share, &ends}, func(uid string) {
			n, _ := t.id("sales.subscriptions", uid+"|"+id)
			t.add("sales.subscriptions", uid, n, conn(uid, providerStripe), id, customer, T(user), status, monthly, currency, share, nullTime(fromMS(ends)), nullTime(fromMS(started)),
				nullTime(fromMS(ended)), nullTime(fromMS(updated)))
			for i, ext := range index[uid][[2]string{itemSub, id}] {
				t.add("sales.subscription_items", uid, n, i+1, productID(uid, ext))
			}
			if updated != 0 {
				when := updated
				if status == "canceled" && ended != 0 {
					when = ended
				}
				t.add("sales.subscription_changes", uid, n, fromMS(when), status, monthly, currency)
			}
		})
}

// withLast scans a row that has one more column at its end.
type withLast struct {
	scanner
	last any
}

func (w withLast) Scan(into ...any) error { return w.scanner.Scan(append(into, w.last)...) }

// ---- visits and events ----

type visitKey struct {
	project string
	session int64
	app     string
}

type movedVisit struct {
	uid                          string
	id, ts                       int64
	country, browser, os, device string
	people                       map[string]int64 // who was there, and since when
}

// visits works out the visits from their events: a visit is as its first
// event found it. Visits of two apps never share a number since v0.20; those
// from before get one of their own.
func (t *tables) visits(ctx context.Context) (map[visitKey]*movedVisit, error) {
	out := map[visitKey]*movedVisit{}
	var project, app, person, country, browser, os, device string
	var ts, session int64
	rows, err := t.m.Old.QueryContext(ctx, `SELECT project, session, app, ts, person, country, browser, os, device FROM stats.events`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&project, &session, &app, &ts, &person, &country, &browser, &os, &device); err != nil {
			return nil, err
		}
		uid, ok := t.m.ID(project)
		if !ok {
			continue
		}
		k := visitKey{project, session, app}
		v := out[k]
		if v == nil {
			v = &movedVisit{uid: uid, id: session, ts: ts}
			out[k] = v
		}
		if ts <= v.ts || v.browser == "" && browser != "" {
			v.country, v.browser, v.os, v.device = country, browser, os, device
		}
		v.ts = min(v.ts, ts)
		if person != "" {
			if at, ok := v.people[person]; !ok || ts < at {
				if v.people == nil {
					v.people = map[string]int64{}
				}
				v.people[person] = ts
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	keys := make([]visitKey, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.project != b.project {
			return a.project < b.project
		}
		if a.session != b.session {
			return a.session < b.session
		}
		return a.app < b.app
	})
	for i, k := range keys {
		v := out[k]
		if i > 0 && keys[i-1].project == k.project && keys[i-1].session == k.session {
			h := fnv.New64a()
			fmt.Fprintf(h, "%d|%s", k.session, k.app)
			v.id = int64(h.Sum64() >> 1)
			t.m.Rows["visits given a number of their own"]++
		}
		t.add("analytics.visits", v.uid, v.id, k.app, fromMS(v.ts), v.country, v.browser, v.os, v.device)
		for person, at := range v.people {
			n, isNew := t.id("people.people", v.uid+"|"+person)
			if isNew {
				t.add("people.people", v.uid, n, person, nil, nil)
			}
			t.add("analytics.visit_people", v.uid, v.id, n, fromMS(at))
		}
	}
	return out, nil
}

func moveEvents(ctx context.Context, m *platdb.Mover, visits map[visitKey]*movedVisit) error {
	T := platdb.Text
	if err := m.Copy(ctx, "analytics.events", []string{"project_id", "id", "visit_id", "at", "kind", "name", "host", "path", "source", "ref_host", "utm_source", "utm_medium", "utm_campaign",
		"visitor", "props", "sent_by"},
		`SELECT project, app, id, session, ts, kind, name, host, path, ref_source, ref_host, utm_source, utm_medium, utm_campaign, visitor, props, src FROM stats.events ORDER BY id`,
		func(scan scanFn) ([]any, error) {
			var project, app, kind, name, host, path, source, refHost, uSource, uMedium, uCampaign, props, src string
			var id, session, ts, visitor int64
			if err := scan(&project, &app, &id, &session, &ts, &kind, &name, &host, &path, &source, &refHost, &uSource, &uMedium, &uCampaign, &visitor, &props, &src); err != nil {
				return nil, err
			}
			v := visits[visitKey{project, session, app}]
			if v == nil {
				return nil, nil
			}
			var p any
			if props = jsonText(props); props != "" {
				var o map[string]json.RawMessage
				if json.Unmarshal([]byte(props), &o) != nil {
					m.Rows["events whose details were not readable"]++
				} else {
					p = props
				}
			}
			return []any{v.uid, id, v.id, fromMS(ts), kind, T(name), T(host), T(path), T(source), T(refHost), T(uSource), T(uMedium), T(uCampaign), visitor, p, src}, nil
		}); err != nil {
		return err
	}
	day := func(s string) (time.Time, error) { return time.Parse("2006-01-02", s) }
	if err := m.Copy(ctx, "analytics.daily", []string{"project_id", "app", "day", "visitors", "pageviews", "visits", "bounces", "duration_ms", "events", "updated_at"},
		`SELECT project, app, day, visitors, pageviews, sessions, bounces, duration_ms, events, updated_at FROM stats.daily`, func(scan scanFn) ([]any, error) {
			var project, app, d string
			var n [7]int64
			err := scan(&project, &app, &d, &n[0], &n[1], &n[2], &n[3], &n[4], &n[5], &n[6])
			uid, ok := m.ID(project)
			if err != nil || !ok {
				return nil, err
			}
			on, err := day(d)
			return []any{uid, app, on, n[0], n[1], n[2], n[3], n[4], n[5], fromMS(n[6])}, err
		}); err != nil {
		return err
	}
	if err := m.Copy(ctx, "analytics.vitals", []string{"project_id", "app", "day", "path", "metric", "bucket", "samples"},
		`SELECT project, app, day, path, metric, bucket, n FROM stats.vitals`, func(scan scanFn) ([]any, error) {
			var project, app, d, path, metric string
			var bucket int32
			var n int64
			err := scan(&project, &app, &d, &path, &metric, &bucket, &n)
			uid, ok := m.ID(project)
			if err != nil || !ok {
				return nil, err
			}
			on, err := day(d)
			return []any{uid, app, on, T(path), metric, bucket, n}, err
		}); err != nil {
		return err
	}

	// Salts and keys live in the platform state from now on.
	keep := func(ns, query string, kv func(scan scanFn) (string, []byte, error)) error {
		rows, err := m.Old.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			k, v, err := kv(rows.Scan)
			if err != nil {
				return err
			}
			if k != "" {
				if err := m.State.KVPut(ctx, ns, k, v); err != nil {
					return err
				}
			}
		}
		return rows.Err()
	}
	if err := keep(saltNS, `SELECT day, salt FROM stats.salts`, func(scan scanFn) (d string, salt []byte, err error) {
		return d, salt, scan(&d, &salt)
	}); err != nil {
		return err
	}
	return keep(keyNS, `SELECT project, app, key FROM stats.keys`, func(scan scanFn) (string, []byte, error) {
		var project, app, key string
		if err := scan(&project, &app, &key); err != nil {
			return "", nil, err
		}
		if _, ok := m.ID(project); !ok {
			return "", nil, nil
		}
		v, _ := json.Marshal([2]string{project, app})
		return key, v, nil
	})
}
