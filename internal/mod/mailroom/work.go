package mailroom

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/letter"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
)

const (
	movedMost = 7 // days put off for other emails before one is left out
	triesMost = 6 // tries to have the site write an email
	oneDay    = 20 * time.Hour
	oneTurn   = 20 * time.Second // a project's, before the next one has its
)

// send is a row of mail.sends with who it is for.
type send struct {
	id      int64
	uid     string
	email   string
	cause   string
	about   about
	at      time.Time
	moved   int
	tries   int
	state   string
	why     string
	version int
	taken   bool
	created time.Time
	project string
	p       person
}

const sendColumns = `d.id, d.uid, d.email, d.cause, d.about, d.at, d.moved, d.tries, d.state, d.why, d.version, d.taken, d.created_at, ` + personColumns

func (d *send) fields() []any {
	return append([]any{&d.id, &d.uid, &d.email, &d.cause, &d.about, &d.at, &d.moved, &d.tries, &d.state, &d.why, &d.version, &d.taken, &d.created}, d.p.fields()...)
}

func oneSend(ctx context.Context, tx platdb.Tx, cond string, args ...any) (*send, error) {
	d := &send{}
	err := tx.QueryRow(ctx, `SELECT `+sendColumns+` FROM mail.sends d JOIN mail.people p ON p.project_id = d.project_id AND p.id = d.person_id WHERE d.project_id = $1 AND `+cond,
		append([]any{tx.Project}, args...)...).Scan(d.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

// run plans and sends, forever.
func (m *Module) run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-m.db.Ready():
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	var tidied time.Time
	m.going = true // the last run may have ended while it sent
	for {
		if err := m.round(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, platform.ErrDatabaseStarting) {
			m.p.Log.Error("mailroom", "err", err)
		}
		if now := m.now(); now.Sub(tidied) > 6*time.Hour {
			tidied = now
			if err := m.tidy(ctx); err != nil && !errors.Is(err, platform.ErrDatabaseStarting) {
				m.p.Log.Error("mailroom: tidying", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		case <-tick.C:
		}
	}
}

// round looks after every project with a mailroom once.
func (m *Module) round(ctx context.Context) error {
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return err
	}
	held, err := m.held(ctx)
	if err != nil {
		return err
	}
	rooms := 0
	for _, x := range projects {
		s, err := m.spec(ctx, x)
		if errors.Is(err, state.ErrNoProject) || err == nil && s == nil {
			continue
		}
		rooms++
		if err == nil {
			err = m.plan(ctx, s)
		}
		if err == nil && held == "" {
			err = m.work(ctx, s)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, platform.ErrDatabaseStarting) {
			return err
		}
		if err != nil {
			m.p.Log.Error("mailroom: a project", "project", x, "err", err)
		}
	}
	if held != "" || rooms == 0 || !m.going {
		return nil
	}
	m.going = false
	return m.keepMark(ctx)
}

// work sends what is due for one project, as much as fits now. A site that is
// slow to write its emails takes its own turn, not everybody's.
func (m *Module) work(ctx context.Context, s *shop) error {
	if err := m.follow(ctx, s); err != nil {
		return err
	}
	perMinute, perHour, err := m.pace(ctx, s.project)
	if err != nil {
		return err
	}
	for began := time.Now(); ; {
		if time.Since(began) > oneTurn {
			m.wake()
			return nil
		}
		var d *send
		err := m.db.In(ctx, s.project, func(tx platdb.Tx) (err error) {
			now := platdb.MS(m.now())
			var minute, hour int
			if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE done_at > $2), count(*) FROM mail.sends WHERE project_id = $1 AND state IN ('handed', 'sent') AND done_at > $3`, tx.Project, now.Add(-time.Minute), now.Add(-time.Hour)).Scan(&minute, &hour); err != nil {
				return err
			}
			d, err = oneSend(ctx, tx, `d.state = 'planned' AND d.next_try <= $2 AND $4::boolean AND (d.about ? 'atOnce' OR $3::boolean)
				AND NOT EXISTS (SELECT 1 FROM mail.pauses x WHERE x.project_id = $1 AND x.name IN ('', d.email) AND (x.name = '' OR d.email <> ''))
				ORDER BY NOT d.about ? 'atOnce', d.email = '', d.next_try, d.id LIMIT 1`, now, minute < perMinute, hour < perHour)
			return err
		})
		if err != nil || d == nil {
			return err
		}
		d.project = s.project
		if err := m.one(ctx, s, d); err != nil {
			return fmt.Errorf("%s: %w", d.uid, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// one sends one planned email, puts it off, or leaves it out.
func (m *Module) one(ctx context.Context, s *shop, d *send) error {
	now := platdb.MS(m.now())
	why, put := "", time.Time{}
	err := m.db.In(ctx, s.project, func(tx platdb.Tx) (err error) {
		if why, err = m.against(ctx, tx, s, d); err != nil || why != "" {
			return err
		}
		if why = m.tooLate(s, d, now); why != "" {
			return nil
		}
		if !movable(s, d) {
			return nil
		}
		var today bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mail.sends WHERE project_id = $1 AND person_id = $2 AND state IN ('handed', 'sent') AND done_at > $3 AND NOT about ? 'atOnce')`,
			tx.Project, d.p.id, now.Add(-oneDay)).Scan(&today); err != nil {
			return err
		}
		if !today {
			return nil
		}
		if d.moved >= movedMost {
			why = "They got another email from you every day for a week."
			return nil
		}
		put = d.at.AddDate(0, 0, d.moved+1) // the same time of day
		if put.Before(now) {
			put = now.Add(oneDay)
		}
		_, err = tx.Exec(ctx, `UPDATE mail.sends SET next_try = $3, moved = moved + 1 WHERE project_id = $1 AND id = $2 AND state = 'planned'`, tx.Project, d.id, put)
		return err
	})
	if err != nil || !put.IsZero() {
		return err
	}
	if why != "" {
		return m.leftOut(ctx, d, why)
	}
	msg, why, err := m.compose(ctx, s, d)
	if why != "" {
		return m.leftOut(ctx, d, why)
	}
	if err == nil {
		// While it was written it may have been cancelled, or changed. From
		// here on it can't be: it is this version that goes.
		mine := false
		if err := m.db.In(ctx, s.project, func(tx platdb.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE mail.sends SET state = 'handed', taken = false, subject = $4, done_at = $5, next_try = $6, error = '' WHERE project_id = $1 AND id = $2 AND version = $3 AND state = 'planned'`,
				tx.Project, d.id, d.version, msg.Subject, now, now.Add(5*time.Second))
			mine = tag.RowsAffected() > 0
			return err
		}); err != nil || !mine {
			return err
		}
		m.going = true
		if !m.marked { // the first one ever: a backup from before it has to be known as one
			if _, ok, err := m.p.DB.KVGet(ctx, kvNS, "mark"); err != nil || !ok && m.keepMark(ctx) != nil {
				return m.again(ctx, d, now.Add(time.Minute), 0, "")
			}
			m.marked = true
		}
		if _, err = m.once(ctx, s.project, d.uid, *msg); err == nil {
			// A crash before this line sends nothing twice: email knows the
			// id, and follow asks it.
			m.p.Solved(ctx, m.problem(s.project, "send", "", ""))
			return m.took(ctx, d)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var full *email.RateLimitError
	if errors.As(err, &full) {
		return m.again(ctx, d, now.Add(max(full.RetryAfter, time.Second)), 0, "")
	}
	if d.tries+1 >= triesMost {
		m.p.Report(ctx, m.problem(s.project, "send", "An email could not be written or sent", d.email+": "+err.Error()))
		return m.leftOut(ctx, d, "It could not be sent: "+err.Error())
	}
	return m.again(ctx, d, now.Add(time.Minute<<(2*d.tries)), 1, err.Error())
}

// took notes that email has it.
func (m *Module) took(ctx context.Context, d *send) error {
	return m.db.In(ctx, d.project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE mail.sends SET taken = true WHERE project_id = $1 AND id = $2`, tx.Project, d.id)
		return err
	})
}

// again plans it for later. What email took is not planned any more.
func (m *Module) again(ctx context.Context, d *send, at time.Time, tries int, failure string) error {
	return m.db.In(ctx, d.project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE mail.sends SET state = 'planned', done_at = NULL, next_try = $3, tries = tries + $4, error = $5 WHERE project_id = $1 AND id = $2 AND version = $6 AND (state = 'planned' OR state = 'handed' AND NOT taken)`, tx.Project, d.id, at, tries, platdb.Text(failure), d.version)
		return err
	})
}

func (m *Module) leftOut(ctx context.Context, d *send, why string) error {
	return m.db.In(ctx, d.project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE mail.sends SET state = 'skipped', why = $3, done_at = $4 WHERE project_id = $1 AND id = $2 AND version = $5 AND state IN ('planned', 'handed')`, tx.Project, d.id, platdb.Text(why), platdb.MS(m.now()), d.version)
		return err
	})
}

// movable: an email that is about no day may wait one, so that nobody gets
// two at once. An answer to what somebody just did doesn't wait.
func movable(s *shop, d *send) bool {
	if d.about.AtOnce {
		return false
	}
	switch kind, _ := s.room.Emails[d.email].Start(); kind {
	case "joins", "buys", "abandons":
		return true
	}
	return d.email == ""
}

func (m *Module) tooLate(s *shop, d *send, now time.Time) string {
	if d.email == "" {
		return ""
	}
	most, due := lateOther, d.at.AddDate(0, 0, d.moved)
	if kind, _ := s.room.Emails[d.email].Start(); kind == "date" || kind == "ends" {
		most = late
	}
	if now.Sub(due) > most+time.Duration(d.tries)*time.Hour {
		return "Its time had passed: it was due on " + due.Format("January 2") + "."
	}
	return ""
}

// against says what is against an email right now, "" nothing.
func (m *Module) against(ctx context.Context, tx platdb.Tx, s *shop, d *send) (string, error) {
	topic := ""
	var spec manifest.MailEmail
	if d.email == "" {
		var state string
		err := tx.QueryRow(ctx, `SELECT state, topic FROM mail.announcements WHERE project_id = $1 AND uid = $2`, tx.Project, d.cause).Scan(&state, &topic)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && state == "stopped" {
			return "You stopped the announcement.", nil
		}
		if err != nil {
			return "", err
		}
	} else {
		var ok bool
		if spec, ok = s.room.Emails[d.email]; !ok {
			return "The email is not in the project's config any more.", nil
		}
		topic = s.room.TopicOf(spec)
	}
	if d.p.stopped != nil {
		return "They unsubscribed from everything.", nil
	}
	no, err := m.saidNo(ctx, tx.Project, d.p.Email, topic)
	if err != nil {
		return "", err
	}
	if no {
		return "They unsubscribed.", nil
	}
	kind, of := spec.Start()
	if topic != "" || d.email == "" {
		on, err := topicsOf(ctx, tx, d.p.id)
		if err != nil {
			return "", err
		}
		for t := range on { // a no that a restored platform database lost
			if no, err := m.saidNo(ctx, tx.Project, d.p.Email, t); err != nil {
				return "", err
			} else if no {
				delete(on, t)
			}
		}
		if _, ok := on[topic]; !ok && topic != "" || len(on) == 0 {
			return "They unsubscribed.", nil
		}
	}
	if d.email == "" {
		return "", nil
	}
	if spec.Unless != "" {
		has, err := bought(ctx, tx, d.p.Email, spec.Unless, s.live())
		if err != nil || has {
			return "They already bought " + s.offerName(spec.Unless) + ".", err
		}
	}
	switch kind {
	case "date":
		if d.p.Facts[of] != d.about.Day {
			return "They changed the date.", nil
		}
	case "buys":
		back, err := refunded(ctx, tx, d.about.Order)
		if err != nil || back {
			return "The order was refunded.", err
		}
	case "abandons":
		var has bool // also what they gave back
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sales.orders o WHERE o.project_id = $1 AND o.email = $2 AND o.live = $4 AND o.status = 'paid' AND (o.offer = $3 OR $3 = ANY(o.gives)))`,
			tx.Project, d.p.Email, of, s.live()).Scan(&has); err != nil || has {
			return "They bought it after all.", err
		}
		if s.pay == nil {
			return "The offer is not for sale any more.", nil
		}
		if o, ok := s.pay.Offers[of]; !ok || o.Server || o.Price == manifest.PriceAny {
			return "The offer is not for sale any more.", nil
		}
	case "ends":
		var until *time.Time
		err := tx.QueryRow(ctx, `SELECT CASE WHEN subscription = '' THEN closes_at ELSE cancels_at END FROM sales.orders WHERE project_id = $1 AND uid = $2 AND ended_at IS NULL AND NOT (total > 0 AND refunded >= total)`, tx.Project, d.about.Order).Scan(&until)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if dayOf(until) != d.about.Until {
			return "It does not end then any more.", nil
		}
		var longer bool
		const end = `CASE WHEN %[1]s.subscription = '' THEN %[1]s.closes_at ELSE %[1]s.cancels_at END`
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sales.orders o JOIN sales.orders x ON x.project_id = $1 AND x.uid = $2
			WHERE o.project_id = $1 AND o.uid <> $2 AND o.live = x.live AND o.status = 'paid' AND o.ended_at IS NULL AND o.gives @> x.gives AND NOT (o.total > 0 AND o.refunded >= o.total)
			AND (o.email = x.email OR o.subject <> '' AND o.subject = x.subject)
			AND (o.subscription = '' OR o.sub_status IN ('active', 'trialing', 'past_due')) AND coalesce(`+fmt.Sprintf(end, "o")+`, 'infinity') > `+fmt.Sprintf(end, "x")+`)`, tx.Project, d.about.Order).Scan(&longer)
		if err != nil || longer {
			return "They have it for longer already.", err
		}
	}
	return "", nil
}

// bought: a paid order of the address, not given back, of the offer or of
// something that gives it.
func bought(ctx context.Context, tx platdb.Tx, address, what string, live bool) (has bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sales.orders o WHERE o.project_id = $1 AND o.email = $2 AND o.live = $4 AND o.status = 'paid' AND (o.offer = $3 OR $3 = ANY(o.gives)) AND NOT (o.total > 0 AND o.refunded >= o.total))`,
		tx.Project, address, what, live).Scan(&has)
	return has, err
}

func refunded(ctx context.Context, tx platdb.Tx, order string) (back bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sales.orders o WHERE o.project_id = $1 AND o.uid = $2 AND (o.total > 0 AND o.refunded >= o.total OR o.dispute IN ('open', 'lost') OR o.ended_at IS NOT NULL))`, tx.Project, order).Scan(&back)
	return back, err
}

// follow asks email how the messages it has got on.
func (m *Module) follow(ctx context.Context, s *shop) error {
	for {
		var l []*send
		now := platdb.MS(m.now())
		if err := m.db.In(ctx, s.project, func(tx platdb.Tx) error {
			rows, err := tx.Query(ctx, `SELECT `+sendColumns+` FROM mail.sends d JOIN mail.people p ON p.project_id = d.project_id AND p.id = d.person_id
				WHERE d.project_id = $1 AND d.state = 'handed' AND d.next_try <= $2 ORDER BY d.next_try LIMIT 200`, tx.Project, now)
			if err != nil {
				return err
			}
			l, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (*send, error) {
				d := &send{project: s.project}
				return d, r.Scan(d.fields()...)
			})
			return err
		}); err != nil || len(l) == 0 {
			return err
		}
		for _, d := range l {
			st, why := m.status(ctx, s.project, d.uid)
			var err error
			switch {
			case st == "" && !d.taken: // the box stopped before email had it
				err = m.again(ctx, d, now, 0, "")
			case st == "": // it came back from a backup without the message
				err = m.leftOut(ctx, d, "Whether it went is not known: this server has no record of it any more.")
			case st == email.StatusQueued:
				err = m.db.In(ctx, s.project, func(tx platdb.Tx) error {
					_, err := tx.Exec(ctx, `UPDATE mail.sends SET next_try = $3, taken = true WHERE project_id = $1 AND id = $2`, tx.Project, d.id, now.Add(time.Minute))
					return err
				})
			case st == email.StatusSuppressed, st == email.StatusFailed, st == email.StatusBounced:
				if why == "" {
					why = "The address does not take mail."
				}
				err = m.leftOut(ctx, d, why)
			default:
				err = m.db.In(ctx, s.project, func(tx platdb.Tx) error {
					_, err := tx.Exec(ctx, `UPDATE mail.sends SET state = 'sent', taken = true WHERE project_id = $1 AND id = $2 AND state = 'handed'`, tx.Project, d.id)
					return err
				})
			}
			if err != nil {
				return err
			}
		}
		if len(l) < 200 {
			return nil
		}
	}
}

// ---- what email asks ----

// MayLeave is asked right before a message goes (email.Mailroom).
func (m *Module) MayLeave(ctx context.Context, project, id string) (why string, err error) {
	if held, err := m.held(ctx); err != nil || held != "" {
		return "", errors.Join(err, errors.New("held: "+held))
	}
	s, err := m.spec(ctx, project)
	if errors.Is(err, state.ErrNoProject) || err == nil && s == nil {
		return "The project has no mailroom any more.", nil
	}
	if err != nil {
		return "", err
	}
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		d, err := oneSend(ctx, tx, `d.uid = $2`, id)
		if err != nil {
			return err
		}
		if d == nil {
			why = "The person was deleted."
			return nil
		}
		if d.state == "skipped" {
			why = d.why
			return nil
		}
		var paused bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mail.pauses WHERE project_id = $1 AND (name = '' OR name = $2))`, tx.Project, d.email).Scan(&paused); err != nil {
			return err
		}
		if paused {
			return errors.New("paused")
		}
		if why, err = m.against(ctx, tx, s, d); err == nil && why == "" {
			why = m.tooLate(s, d, platdb.MS(m.now())) // it waited in a pause, or for the relay
		}
		return err
	})
	return why, err
}

const (
	complaintsDay   = 3
	complaintsShare = 0.003
	complaintsOf    = 300
)

// Heard takes a complaint, or a mail service's own unsubscribe, for a no.
// Too many complaints stop the project's mail until its owner has looked.
func (m *Module) Heard(ctx context.Context, project, id, _, event string) error {
	var d *send
	err := m.db.In(ctx, project, func(tx platdb.Tx) (err error) {
		d, err = oneSend(ctx, tx, `d.uid = $2`, id)
		return err
	})
	if errors.Is(err, state.ErrNoProject) || err == nil && d == nil {
		return nil
	}
	if err != nil {
		return err
	}
	what := "stopped"
	if event == "complaint" {
		what = "complained"
	}
	if _, err := m.leave(ctx, project, d.p.uid, nil, "mail service", what); err != nil || what == "stopped" {
		return err
	}
	now := platdb.MS(m.now())
	return m.db.In(ctx, project, func(tx platdb.Tx) error {
		var day, month, sent int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE at > $2), count(*) FILTER (WHERE at > $3),
			(SELECT count(*) FROM mail.sends WHERE project_id = $1 AND state = 'sent' AND done_at > $3) FROM mail.history WHERE project_id = $1 AND what = 'complained'`,
			tx.Project, now.Add(-24*time.Hour), now.AddDate(0, 0, -30)).Scan(&day, &month, &sent); err != nil {
			return err
		}
		if day < complaintsDay && (sent < complaintsOf || float64(month) < complaintsShare*float64(sent)) {
			return nil
		}
		why := fmt.Sprintf("%d people marked your emails as spam in the last 30 days, of %d sent. Mail services stop delivering for a sender with that many, sign-in links included.", month, sent)
		if _, err := tx.Exec(ctx, `INSERT INTO mail.pauses (project_id, name, at, why) VALUES ($1, '', $2, $3) ON CONFLICT DO NOTHING`, tx.Project, now, why); err != nil {
			return err
		}
		m.p.Report(ctx, m.problem(project, "complaints", "The mailroom stopped sending: too many people marked it as spam", why))
		return nil
	})
}

// ---- a restored or copied box ----

type mark struct {
	Home string `json:"home"` // the machine
	Word string `json:"word"` // as in mail.mark of the platform database
	Next string `json:"next"` // or this, while it changes
}

const cameBack = "It was restored from a backup, so emails sent since then might go out again."

// held says why nothing may be sent from this box, "" when it may. A box
// that was restored from a backup, or is a copy of another, does not know
// what went out since; its owner has to say that it is the one.
func (m *Module) held(ctx context.Context) (string, error) {
	m.markMu.Lock()
	defer m.markMu.Unlock()
	why, _, err := m.p.DB.KVGet(ctx, kvNS, "held")
	if err != nil || len(why) > 0 {
		return string(why), err
	}
	b, known, err := m.p.DB.KVGet(ctx, kvNS, "mark")
	if err != nil {
		return "", err
	}
	var was mark
	if known {
		if err := json.Unmarshal(b, &was); err != nil {
			return "", err
		}
	}
	// A restore of the box's state says so (backup's adoptState): then both
	// databases are of the same, older day.
	_, restored, err := m.p.DB.KVGet(ctx, kvNS, "restored")
	if err != nil {
		return "", err
	}
	word, err := m.word(ctx)
	if err != nil {
		return "", err
	}
	reason := ""
	switch {
	case known && was.Home != m.home():
		reason = "This server has the data of another one. If the other still runs, both would send the same emails."
	case restored, word != was.Word && (word != was.Next || word == ""):
		reason = cameBack
	default:
		return "", nil
	}
	m.p.Report(ctx, m.problem("", "held", "The mailroom waits for you before it sends anything", reason))
	return reason, m.p.DB.KVPut(ctx, kvNS, "held", []byte(reason))
}

func (m *Module) word(ctx context.Context) (word string, err error) {
	err = m.db.Every(ctx, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT coalesce((SELECT word FROM mail.mark), '')`).Scan(&word)
	})
	return word, err
}

// keepMark changes the word in both databases, so that a copy of either from
// before what just went out is known as one.
func (m *Module) keepMark(ctx context.Context) error {
	m.markMu.Lock()
	defer m.markMu.Unlock()
	word, err := m.word(ctx)
	if err != nil {
		return err
	}
	x := mark{m.home(), word, rand.Text()}
	put := func() error {
		b, _ := json.Marshal(x)
		return m.p.DB.KVPut(ctx, kvNS, "mark", b)
	}
	if err := put(); err != nil {
		return err
	}
	if err := m.db.Every(ctx, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO mail.mark (word) VALUES ($1) ON CONFLICT (one) DO UPDATE SET word = $1`, x.Next)
		return err
	}); err != nil {
		return err
	}
	x.Word, x.Next = x.Next, ""
	return put()
}

// release lets a held box send again.
func (m *Module) release(ctx context.Context) error {
	if err := m.keepMark(ctx); err != nil {
		return err
	}
	if err := m.p.DB.KVDelete(ctx, kvNS, "restored"); err != nil {
		return err
	}
	m.p.Solved(ctx, m.problem("", "held", "", ""))
	defer m.wake()
	return m.p.DB.KVDelete(ctx, kvNS, "held")
}

// tidy drops people who never confirmed, and noes of projects that are gone.
func (m *Module) tidy(ctx context.Context) error {
	now := platdb.MS(m.now())
	err := m.db.Every(ctx, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE mail.joins SET asked_at = NULL, asked = '{}' WHERE asked_at < $1`, now.Add(-askGood)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM mail.people p WHERE p.created_at < $1 AND p.stopped_at IS NULL AND (p.asked_at IS NULL OR p.asked_at < $1)
			AND NOT EXISTS (SELECT 1 FROM mail.joins j WHERE j.project_id = p.project_id AND j.person_id = p.id AND (j.joined_at IS NOT NULL OR j.asked_at IS NOT NULL))
			AND NOT EXISTS (SELECT 1 FROM mail.sends d WHERE d.project_id = p.project_id AND d.person_id = p.id)
			AND NOT EXISTS (SELECT 1 FROM sales.orders o WHERE o.project_id = p.project_id AND o.email = p.email AND o.status = 'paid')
			AND NOT EXISTS (SELECT 1 FROM support.conversations c WHERE c.project_id = p.project_id AND lower(c.email) = p.email)`, now.Add(-askGood))
		return err
	})
	if err != nil {
		return err
	}
	all, err := m.p.DB.KVList(ctx, kvNS)
	if err != nil {
		return err
	}
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return err
	}
	var uids []string
	for _, x := range projects {
		uid, err := m.p.DB.ProjectUID(ctx, x)
		if err != nil {
			return err
		}
		uids = append(uids, uid)
	}
	for k := range all {
		if part := strings.Split(k, "/"); len(part) == 4 && part[0] == "no" && !slices.Contains(uids, part[1]) {
			if err := m.p.DB.KVDelete(ctx, kvNS, k); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- writing an email ----

// Written is what the site's write path answers.
type Written struct {
	Subject string `json:"subject"`
	Preview string `json:"preview"`
	Words   string `json:"words"`
	HTML    string `json:"html"`
	Text    string `json:"text"`
	Skip    string `json:"skip"`
}

// asked is what the write path is asked.
type asked struct {
	Type    string            `json:"type"` // email
	ID      string            `json:"id"`
	Email   string            `json:"email"`
	To      askedPerson       `json:"to"`
	Facts   map[string]string `json:"facts"`
	Offer   string            `json:"offer,omitempty"`
	Order   string            `json:"order,omitempty"`
	Until   string            `json:"until,omitempty"`
	Data    map[string]any    `json:"data,omitempty"`
	Preview bool              `json:"preview,omitempty"` // for the owner to look at, about somebody made up
}

type askedPerson struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// compose makes the message. why: it should not go, for this reason.
func (m *Module) compose(ctx context.Context, s *shop, d *send) (msg *email.Message, why string, err error) {
	if d.email == "" {
		var a Written
		err := m.db.In(ctx, s.project, func(tx platdb.Tx) error {
			return tx.QueryRow(ctx, `SELECT subject, preview, words FROM mail.announcements WHERE project_id = $1 AND uid = $2`, tx.Project, d.cause).Scan(&a.Subject, &a.Preview, &a.Words)
		})
		if err != nil {
			return nil, "", err
		}
		return m.lay(ctx, s, d, a, false)
	}
	spec := s.room.Emails[d.email]
	if spec.Words != "" {
		return m.lay(ctx, s, d, Written{Subject: spec.Subject, Preview: spec.Preview, Words: spec.Words}, false)
	}
	w, err := m.askWords(ctx, s, d, false)
	if err != nil {
		return nil, "", err
	}
	if w.Skip != "" {
		return nil, w.Skip, nil
	}
	return m.lay(ctx, s, d, *w, false)
}

func (m *Module) askWords(ctx context.Context, s *shop, d *send, preview bool) (*Written, error) {
	b, err := json.Marshal(asked{Type: "email", ID: d.uid, Email: d.email, To: askedPerson{d.p.uid, d.p.Email, d.p.Name}, Facts: d.p.Facts,
		Offer: d.about.Offer, Order: d.about.Order, Until: d.about.Until, Data: d.about.Data, Preview: preview})
	if err != nil {
		return nil, err
	}
	raw, err := m.write(ctx, s.project, s.room.Write, b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.room.Write, err)
	}
	var w Written
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, fmt.Errorf("%s did not answer with JSON: %w", s.room.Write, err)
	}
	if w.Skip != "" {
		if w.Skip = oneLine(w.Skip, 300); w.Skip == "" {
			w.Skip = "Your site left it out."
		}
		return &w, nil
	}
	if strings.TrimSpace(w.Subject) == "" || w.Words == "" && w.HTML == "" && w.Text == "" {
		return nil, fmt.Errorf("%s answered without a subject, or without words, html or text", s.room.Write)
	}
	return &w, nil
}

// values are what {name} and the like stand for.
func (m *Module) values(s *shop, d *send) map[string]string {
	v := map[string]string{"site": s.brand.Name, "email": d.p.Email, "name": d.p.Name}
	for k, x := range d.p.Facts {
		v[k] = x
		if t, err := time.Parse(time.DateOnly, x); err == nil {
			v[k] = m.day(t)
		}
	}
	if d.about.Offer != "" {
		v["offer"] = s.offerName(d.about.Offer)
	}
	if t, err := time.Parse(time.DateOnly, d.about.Until); err == nil {
		v["until"] = m.day(t)
	}
	for k, x := range d.about.Data {
		switch x := x.(type) {
		case string:
			v[k] = x
		case float64, bool, json.Number:
			v[k] = fmt.Sprint(x)
		}
	}
	return v
}

// day is a date as people say it: January 20, with the year when it is far off.
func (m *Module) day(t time.Time) string {
	if d := t.Sub(m.now()); d > 300*24*time.Hour || d < -300*24*time.Hour {
		return t.Format("January 2, 2006")
	}
	return t.Format("January 2")
}

// lay puts what was written in the site's look, with why it came and the way
// out under it.
func (m *Module) lay(ctx context.Context, s *shop, d *send, w Written, sample bool) (msg *email.Message, why string, err error) {
	topic, because := "", ""
	spec := s.room.Emails[d.email]
	if d.email == "" {
		because = "you signed up for emails"
		if t, ok := strings.CutPrefix(d.cause, "topic:"); ok { // not saved yet
			topic = t
		} else if err := m.db.In(ctx, s.project, func(tx platdb.Tx) error {
			err := tx.QueryRow(ctx, `SELECT topic FROM mail.announcements WHERE project_id = $1 AND uid = $2`, tx.Project, d.cause).Scan(&topic)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}); err != nil {
			return nil, "", err
		}
	} else {
		topic = s.room.TopicOf(spec)
		switch kind, _ := spec.Start(); kind {
		case "buys", "ends":
			because = "you bought " + s.offerName(d.about.Offer)
		case "abandons":
			because = "you asked for a reminder at checkout"
		case "app":
			because = "you use " + s.brand.Name
		}
	}
	if topic != "" {
		because = "you signed up for " + s.room.Topics[topic].Name
	}
	home := "https://" + s.brand.Host
	stop, err := m.stopLink(ctx, home, d.p.uid, topic)
	if err != nil {
		return nil, "", err
	}
	if sample {
		stop = home + basePath + "/stop"
	}
	line := "You get this because " + letter.Plain(because)
	if !strings.Contains(because, s.brand.Name) {
		line += " at " + letter.Plain(s.brand.Name)
	}
	foot := []string{line + ". [Unsubscribe](" + stop + ")"}
	if a := s.address(); a != "" {
		foot = append(foot, letter.Plain(a))
	}
	msg = &email.Message{To: []string{d.p.Email}, Headers: map[string]string{"List-Unsubscribe": "<" + stop + ">", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click"}}
	v := m.values(s, d)
	var missing *letter.MissingError
	if msg.Subject, err = letter.Fill(w.Subject, v); err == nil {
		if w.Words != "" {
			l := letter.Letter{Brand: s.brand.Letter(), Words: w.Words, Values: v, Preview: w.Preview, Foot: foot}
			msg.HTML, msg.Text, err = l.Render()
		} else {
			msg.HTML, msg.Text = letter.Append(w.HTML, w.Text, foot, home)
		}
	}
	if errors.As(err, &missing) {
		return nil, "There was " + missing.Error() + ".", nil
	}
	return msg, "", err
}

// stopLink is the way out of a topic ("": of everything), good for ever.
func (m *Module) stopLink(ctx context.Context, home, person, topic string) (string, error) {
	mac, err := m.mac(ctx, "stop:"+person+":"+topic, 24)
	return home + basePath + "/stop?k=" + person + "." + topic + "." + mac, err
}

// appOf is the app that serves the site.
func (m *Module) appOf(ctx context.Context, project, host string) (string, error) {
	if site, ok := m.sites.Lookup(ctx, host, "/"); ok {
		return site.App, nil
	}
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return "", err
	}
	for a := range res {
		if change.Kind(a) == change.KindApp {
			return change.Name(a), nil
		}
	}
	return "", errors.New("the project has no app")
}
