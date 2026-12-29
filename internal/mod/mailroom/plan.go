package mailroom

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/ids"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

const (
	// dateHour is when emails about a day go: morning in America, afternoon
	// in Europe.
	dateHour = 15
	// late is how long after its day an email about a date still makes sense,
	// and lateOther one that waits for no date.
	late      = 24 * time.Hour
	lateOther = 3 * 24 * time.Hour
)

// about is what an email needs to know of its cause.
type about struct {
	Offer  string         `json:"offer,omitempty"`
	Order  string         `json:"order,omitempty"`
	Until  string         `json:"until,omitempty"` // 2027-01-20
	Day    string         `json:"day,omitempty"`   // the date a person gave
	AtOnce bool           `json:"atOnce,omitempty"`
	Data   map[string]any `json:"data,omitempty"` // from the app
}

type planned struct {
	person int64
	email  string // the person's address
	cause  string
	about  about
	at     time.Time
	stamp  time.Time // for the message's id, when at may differ the next time
}

// begin notes since when each email is there. One that starts with something
// else now is a new email; one that is gone takes what was planned with it.
func (m *Module) begin(ctx context.Context, tx platdb.Tx, room *manifest.Mailroom) error {
	now := platdb.MS(m.now())
	names := []string{}
	for name, e := range room.Emails {
		names = append(names, name)
		kind, of := e.Start()
		starts := kind + ":" + of
		var before string
		err := tx.QueryRow(ctx, `INSERT INTO mail.emails AS e (project_id, name, since, starts) VALUES ($1, $2, $3, $4)
			ON CONFLICT (project_id, name) DO UPDATE SET name = excluded.name RETURNING e.starts`, tx.Project, name, now, starts).Scan(&before)
		if err != nil {
			return err
		}
		if before == starts {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE mail.emails SET since = $3, starts = $4 WHERE project_id = $1 AND name = $2`, tx.Project, name, now, starts); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mail.sends WHERE project_id = $1 AND email = $2 AND state = 'planned'`, tx.Project, name); err != nil {
			return err
		}
	}
	for _, q := range []string{`DELETE FROM mail.sends WHERE project_id = $1 AND email <> '' AND state = 'planned' AND email <> ALL($2)`,
		`DELETE FROM mail.emails WHERE project_id = $1 AND name <> ALL($2)`, `DELETE FROM mail.pauses WHERE project_id = $1 AND name <> '' AND name <> ALL($2)`} {
		if _, err := tx.Exec(ctx, q, tx.Project, names); err != nil {
			return err
		}
	}
	return nil
}

// plan writes down which emails are due to whom, from what is known now.
// Doing it twice adds nothing.
func (m *Module) plan(ctx context.Context, s *shop) error {
	m.planMu.Lock()
	defer m.planMu.Unlock()
	now := platdb.MS(m.now())
	return m.db.In(ctx, s.project, func(tx platdb.Tx) error {
		if err := m.begin(ctx, tx, s.room); err != nil {
			return err
		}
		if err := meet(ctx, tx, s.live(), now); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT name, since FROM mail.emails WHERE project_id = $1`, tx.Project)
		if err != nil {
			return err
		}
		since := map[string]time.Time{}
		var name string
		var at time.Time
		if _, err := pgx.ForEachRow(rows, []any{&name, &at}, func() error { since[name] = at; return nil }); err != nil {
			return err
		}
		names := make([]string, 0, len(s.room.Emails))
		for name := range s.room.Emails {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if s.room.Emails[name].App {
				continue
			}
			l, err := m.due(ctx, tx, s, name, since[name], now)
			if err == nil {
				err = put(ctx, tx, name, l, now)
			}
			if err != nil {
				return fmt.Errorf("plan %s: %w", name, err)
			}
		}
		return m.startAnnouncements(ctx, tx, now)
	})
}

// meet makes people of everybody who bought, and of who left an address at
// the front desk.
func meet(ctx context.Context, tx platdb.Tx, live bool, now time.Time) error {
	rows, err := tx.Query(ctx, `SELECT x.email, min(x.at) FROM (
			SELECT o.email, o.paid_at AS at FROM sales.orders o WHERE o.project_id = $1 AND o.status = 'paid' AND o.live AND $2 AND o.paid_at IS NOT NULL
			UNION ALL SELECT lower(c.email), c.started_at FROM support.conversations c WHERE c.project_id = $1 AND NOT c.test) x
		WHERE x.email <> '' AND NOT EXISTS (SELECT 1 FROM mail.people p WHERE p.project_id = $1 AND p.email = x.email)
		AND NOT EXISTS (SELECT 1 FROM mail.forgotten f WHERE f.project_id = $1 AND f.hash = sha256(convert_to(x.email, 'UTF8'))) GROUP BY x.email LIMIT 5000`, tx.Project, live)
	if err != nil {
		return err
	}
	var uids, emails []string
	var ats []time.Time
	var e string
	var at time.Time
	if _, err := pgx.ForEachRow(rows, []any{&e, &at}, func() error {
		uids, emails, ats = append(uids, ids.NewAt("psn", now)), append(emails, e), append(ats, at)
		return nil
	}); err != nil || len(uids) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO mail.people (project_id, uid, email, created_at) SELECT $1, u, e, a FROM unnest($2::text[], $3::text[], $4::timestamptz[]) AS x(u, e, a) ON CONFLICT DO NOTHING`, tx.Project, uids, emails, ats)
	return err
}

// due finds what an email's start has set off since it is there and is not
// written down yet.
func (m *Module) due(ctx context.Context, tx platdb.Tx, s *shop, name string, since, now time.Time) ([]planned, error) {
	e := s.room.Emails[name]
	kind, of := e.Start()
	after, _ := manifest.ParseWait(e.After) // checked with the config
	before, _ := manifest.ParseWait(e.Before)
	when := func(t time.Time) time.Time {
		if before.N > 0 {
			return before.Until(t)
		}
		return after.From(t)
	}
	morning := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), dateHour, 0, 0, 0, time.UTC)
	}
	// An email about a day goes to everybody whose day is ahead, unless the
	// time to write was before the email was there, or is long gone.
	floor := now.Add(-late)
	if since.After(floor) {
		floor = since
	}
	first := floor.Add(-dateHour * time.Hour) // the first day still worth it
	if before.N > 0 {
		first = before.From(first)
	} else {
		first = after.Until(first)
	}
	if d := first.UTC().Truncate(24 * time.Hour); d.Before(first) {
		first = d.AddDate(0, 0, 1)
	} else {
		first = d
	}
	const none = ` AND NOT EXISTS (SELECT 1 FROM mail.sends d WHERE d.project_id = $1 AND d.person_id = p.id AND d.email = $2 AND d.cause = `
	var out []planned
	switch kind {
	case "joins":
		rows, err := tx.Query(ctx, `SELECT p.id, p.email, j.joined_at FROM mail.joins j JOIN mail.people p ON p.project_id = $1 AND p.id = j.person_id
			WHERE j.project_id = $1 AND j.topic = $3 AND j.joined_at >= $4 AND j.left_at IS NULL AND p.stopped_at IS NULL`+none+`'joins') LIMIT 5000`, tx.Project, name, of, since)
		if err != nil {
			return nil, err
		}
		var x planned
		var at time.Time
		_, err = pgx.ForEachRow(rows, []any{&x.person, &x.email, &at}, func() error {
			x.cause, x.at, x.about = "joins", when(at), about{AtOnce: after.N == 0}
			out = append(out, x)
			return nil
		})
		return out, err
	case "date":
		// A date that was changed takes the email planned for the old one along.
		if _, err := tx.Exec(ctx, `DELETE FROM mail.sends d USING mail.people p WHERE d.project_id = $1 AND p.project_id = $1 AND p.id = d.person_id AND d.email = $2 AND d.state = 'planned' AND d.cause <> 'date:' || coalesce(p.facts->>$3, '')`,
			tx.Project, name, of); err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `SELECT p.id, p.email, p.facts->>$3 FROM mail.joins j JOIN mail.people p ON p.project_id = $1 AND p.id = j.person_id
			WHERE j.project_id = $1 AND j.topic = $4 AND j.joined_at IS NOT NULL AND j.left_at IS NULL AND p.stopped_at IS NULL AND p.facts->>$3 ~ '^\d{4}-\d\d-\d\d$'
			AND p.facts->>$3 >= $5`+none+`'date:' || (p.facts->>$3)) ORDER BY 3 LIMIT 5000`, tx.Project, name, of, s.room.TopicOf(e), first.Format(time.DateOnly))
		if err != nil {
			return nil, err
		}
		var x planned
		var day string
		_, err = pgx.ForEachRow(rows, []any{&x.person, &x.email, &day}, func() error {
			t, err := time.Parse(time.DateOnly, day)
			if err != nil {
				return nil
			}
			x.at, x.cause, x.about = when(morning(t)), "date:"+day, about{Day: day}
			out = append(out, x)
			return nil
		})
		return out, err
	case "buys":
		offer := of
		if of == manifest.AnyOffer {
			offer = ""
		}
		rows, err := tx.Query(ctx, `SELECT p.id, p.email, o.uid, o.offer, o.paid_at, CASE WHEN o.subscription = '' THEN o.closes_at ELSE coalesce(o.cancels_at, o.paid_until) END FROM sales.orders o JOIN mail.people p ON p.project_id = $1 AND p.email = o.email
			WHERE o.project_id = $1 AND o.status = 'paid' AND o.live AND $5 AND o.paid_at >= $4 AND ($3 = '' OR o.offer = $3) AND o.source <> '' AND p.stopped_at IS NULL`+none+`o.uid) LIMIT 5000`,
			tx.Project, name, offer, since, s.live())
		if err != nil {
			return nil, err
		}
		var x planned
		var order, bought string
		var at time.Time
		var until *time.Time
		_, err = pgx.ForEachRow(rows, []any{&x.person, &x.email, &order, &bought, &at, &until}, func() error {
			x.cause, x.at, x.about = order, when(at), about{Order: order, Offer: bought, Until: dayOf(until), AtOnce: after.N == 0}
			out = append(out, x)
			return nil
		})
		return out, err
	case "ends":
		rows, err := tx.Query(ctx, `SELECT p.id, p.email, o.uid, u.t FROM sales.orders o JOIN mail.people p ON p.project_id = $1 AND p.email = o.email
			CROSS JOIN LATERAL (SELECT CASE WHEN o.subscription = '' THEN o.closes_at ELSE o.cancels_at END AS t) u
			WHERE o.project_id = $1 AND o.status = 'paid' AND o.live AND $4 AND o.offer = $3 AND o.ended_at IS NULL AND u.t >= $5 AND p.stopped_at IS NULL`+
			none+`o.uid || ':' || to_char(u.t AT TIME ZONE 'UTC', 'YYYY-MM-DD')) ORDER BY u.t LIMIT 5000`, tx.Project, name, of, s.live(), first)
		if err != nil {
			return nil, err
		}
		var x planned
		var order string
		var until time.Time
		_, err = pgx.ForEachRow(rows, []any{&x.person, &x.email, &order, &until}, func() error {
			x.at, x.cause, x.about = when(morning(until.UTC())), order+":"+dayOf(&until), about{Order: order, Offer: of, Until: dayOf(&until)}
			out = append(out, x)
			return nil
		})
		return out, err
	case "abandons": // once per person and offer, whatever the email is called
		rows, err := tx.Query(ctx, `SELECT DISTINCT ON (o.email) o.email, o.uid, o.created_at, o.lapsed_at FROM sales.orders o
			WHERE o.project_id = $1 AND o.offer = $2 AND o.live AND $4 AND o.remind AND o.lapsed_at >= $3 AND o.email <> ''
			AND NOT EXISTS (SELECT 1 FROM mail.forgotten f WHERE f.project_id = $1 AND f.hash = sha256(convert_to(o.email, 'UTF8')))
			AND NOT EXISTS (SELECT 1 FROM mail.people p WHERE p.project_id = $1 AND p.email = o.email AND (p.stopped_at IS NOT NULL
				OR EXISTS (SELECT 1 FROM mail.sends d WHERE d.project_id = $1 AND d.person_id = p.id AND d.cause = 'offer:' || $2))) ORDER BY o.email, o.id DESC LIMIT 1000`,
			tx.Project, of, since, s.live())
		if err != nil {
			return nil, err
		}
		var x planned
		var order string
		var began, lapsed time.Time
		if _, err := pgx.ForEachRow(rows, []any{&x.email, &order, &began, &lapsed}, func() error {
			x.cause, x.at, x.about = "offer:"+of, when(began), about{Order: order, Offer: of}
			if x.at.Before(lapsed) {
				x.at = lapsed
			}
			out = append(out, x)
			return nil
		}); err != nil {
			return nil, err
		}
		for i := range out {
			p, err := personFor(ctx, tx, out[i].email, now)
			if err != nil {
				return nil, err
			}
			out[i].person = p.id
		}
		return out, nil
	}
	return nil, nil
}

func dayOf(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.DateOnly)
}

// messageID is the same whenever the same email is planned again, also after
// a restore: email then knows that it went.
func messageID(projectUID, email, address, cause string, at time.Time) string {
	return ids.From("msg", at, projectUID+"\n"+email+"\n"+address+"\n"+cause)
}

// put writes planned emails down. email is "" for an announcement.
func put(ctx context.Context, tx platdb.Tx, email string, l []planned, now time.Time) error {
	for part := range slices.Chunk(l, 1000) {
		uids, people, causes, abouts, ats := []string{}, []int64{}, []string{}, []string{}, []time.Time{}
		for _, x := range part {
			b, err := json.Marshal(x.about)
			if err != nil {
				return err
			}
			at, stamp := platdb.MS(x.at), platdb.MS(x.at)
			if !x.stamp.IsZero() {
				stamp = x.stamp
			}
			uids, people, causes, abouts, ats = append(uids, messageID(tx.Project, email, x.email, x.cause, stamp)), append(people, x.person), append(causes, x.cause), append(abouts, string(b)), append(ats, at)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail.sends (project_id, uid, person_id, email, cause, about, at, next_try, created_at)
			SELECT $1, u, p, $2, c, a::jsonb, t, t, $3 FROM unnest($4::text[], $5::bigint[], $6::text[], $7::text[], $8::timestamptz[]) AS x(u, p, c, a, t) ON CONFLICT DO NOTHING`,
			tx.Project, email, now, uids, people, causes, abouts, ats); err != nil {
			return err
		}
	}
	return nil
}

// ---- announcements ----

// audience is who gets an announcement: everybody on its topic, or on any.
const audience = `FROM mail.people p WHERE p.project_id = $1 AND p.stopped_at IS NULL AND EXISTS (SELECT 1 FROM mail.joins j
	WHERE j.project_id = $1 AND j.person_id = p.id AND j.joined_at IS NOT NULL AND j.left_at IS NULL AND ($2 = '' OR j.topic = $2))`

// startAnnouncements starts the ones whose time has come, and closes those
// that are through.
func (m *Module) startAnnouncements(ctx context.Context, tx platdb.Tx, now time.Time) error {
	rows, err := tx.Query(ctx, `SELECT uid FROM mail.announcements WHERE project_id = $1 AND state = 'scheduled' AND at <= $2`, tx.Project, now)
	if err != nil {
		return err
	}
	l, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, uid := range l {
		if _, err := startAnnouncement(ctx, tx, uid, now); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE mail.announcements a SET state = 'sent', done_at = $2 WHERE a.project_id = $1 AND a.state = 'sending'
		AND NOT EXISTS (SELECT 1 FROM mail.sends d WHERE d.project_id = $1 AND d.cause = a.uid AND d.state IN ('planned', 'handed'))`, tx.Project, now)
	return err
}

// startAnnouncement writes down who gets one: whoever is on its list now.
func startAnnouncement(ctx context.Context, tx platdb.Tx, uid string, now time.Time) (people int64, err error) {
	var topic string
	x := planned{cause: uid, at: now}
	if err := tx.QueryRow(ctx, `UPDATE mail.announcements SET state = 'sending' WHERE project_id = $1 AND uid = $2 AND state = 'scheduled' RETURNING topic, created_at`, tx.Project, uid).Scan(&topic, &x.stamp); err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, `SELECT p.id, p.email `+audience, tx.Project, topic)
	if err != nil {
		return 0, err
	}
	var to []planned
	if _, err := pgx.ForEachRow(rows, []any{&x.person, &x.email}, func() error { to = append(to, x); return nil }); err != nil {
		return 0, err
	}
	return int64(len(to)), put(ctx, tx, "", to, now)
}
