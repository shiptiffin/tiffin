package mailroom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/ids"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

var errNobody = errors.New("no such person")

// person is a row of mail.people.
type person struct {
	id      int64
	uid     string
	Email   string
	Name    string
	Facts   map[string]string
	created time.Time
	stopped *time.Time
	asked   *time.Time
	asks    int
}

const personColumns = `p.id, p.uid, p.email, p.name, p.facts, p.created_at, p.stopped_at, p.asked_at, p.asks`

func (p *person) fields() []any {
	return []any{&p.id, &p.uid, &p.Email, &p.Name, &p.Facts, &p.created, &p.stopped, &p.asked, &p.asks}
}

func onePerson(ctx context.Context, tx platdb.Tx, cond string, args ...any) (*person, error) {
	p := &person{}
	err := tx.QueryRow(ctx, `SELECT `+personColumns+` FROM mail.people p WHERE p.project_id = $1 AND `+cond, append([]any{tx.Project}, args...)...).Scan(p.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNobody
	}
	if p.Facts == nil {
		p.Facts = map[string]string{}
	}
	return p, err
}

// personFor finds or makes the person of an address, held against others.
func personFor(ctx context.Context, tx platdb.Tx, address string, now time.Time) (*person, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO mail.people (project_id, uid, email, created_at) VALUES ($1, $2, $3, $4) ON CONFLICT (project_id, email) DO NOTHING`,
		tx.Project, ids.NewAt("psn", now), address, now); err != nil {
		return nil, err
	}
	return onePerson(ctx, tx, `p.email = $2 FOR UPDATE`, address)
}

func note(ctx context.Context, tx platdb.Tx, person int64, at time.Time, what, topic, how, page, words string) error {
	_, err := tx.Exec(ctx, `INSERT INTO mail.history (project_id, person_id, at, what, topic, how, page, words) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, tx.Project, person, at, what, topic, how, page, words)
	return err
}

// signup is what somebody typed, or the site's server says of them.
type signup struct {
	Email string            `json:"-"`
	Name  string            `json:"name,omitempty"`
	Facts map[string]string `json:"facts,omitempty"`
	Page  string            `json:"page,omitempty"`
	Back  string            `json:"back,omitempty"`
	How   string            `json:"how,omitempty"`
	Words string            `json:"words,omitempty"` // what they were told they would get
}

func cleanAddress(s string) (string, bool) {
	a, err := mail.ParseAddress(strings.TrimSpace(s))
	if err != nil || len(a.Address) > 254 || !strings.Contains(a.Address[strings.LastIndexByte(a.Address, '@')+1:], ".") {
		return "", false
	}
	return strings.ToLower(platdb.Text(a.Address)), true
}

// oneLine is text a person typed: one line of printable characters.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n]))
	}
	return s
}

// facts keeps the fields a topic asks for, each checked as its kind.
func facts(t manifest.MailTopic, get func(string) string) (map[string]string, error) {
	out := map[string]string{}
	for name, kind := range t.Asks {
		v := oneLine(get(name), 200)
		if v == "" {
			continue
		}
		switch kind {
		case "date":
			d, err := time.Parse(time.DateOnly, v)
			if err != nil || d.Year() < 1900 || d.Year() > 2200 {
				return nil, fmt.Errorf("%s: write the date as 2027-01-20", name)
			}
		case "number":
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return nil, fmt.Errorf("%s: that is not a number", name)
			}
		}
		out[name] = v
	}
	return out, nil
}

const (
	asksMost = 3 // confirmation emails in a row
	asksGap  = 10 * time.Minute
	askGood  = 7 * 24 * time.Hour
)

// pending is a signup that waits for a yes: only the link of the last email
// about it, which names at, gives that.
type pending struct {
	uid  string
	at   time.Time
	send bool // a confirmation email should go
}

// ask puts a signup down until the address confirms it. An email about it
// goes not again and again to somebody who does not answer; without one what
// was asked before stands, so that nobody confirms what they were not told.
// Nothing here changes what a confirmed person agreed to or gave.
func (m *Module) ask(ctx context.Context, project, topic string, in signup) (x pending, err error) {
	now := platdb.MS(m.now())
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		p, err := personFor(ctx, tx, in.Email, now)
		if err != nil {
			return err
		}
		x = pending{uid: p.uid, at: now}
		var before *time.Time // asked for this topic already
		var was signup
		if err := tx.QueryRow(ctx, `SELECT asked_at, asked FROM mail.joins WHERE project_id = $1 AND person_id = $2 AND topic = $3`, tx.Project, p.id, topic).Scan(&before, &was); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		same := before != nil && was.Name == in.Name && maps.Equal(was.Facts, in.Facts)
		if p.asked == nil || now.Sub(*p.asked) >= 24*time.Hour {
			p.asks, x.send = 0, true
		} else if p.asks < asksMost && (!same || now.Sub(*p.asked) >= asksGap) {
			x.send = true
		}
		if !x.send {
			return nil
		}
		if before != nil && !x.at.After(*before) { // at names it: two at once are two
			x.at = before.Add(time.Millisecond)
		}
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail.joins (project_id, person_id, topic, asked_at, asked) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (project_id, person_id, topic) DO UPDATE SET asked_at = $4, asked = $5`, tx.Project, p.id, topic, x.at, b); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mail.people SET asked_at = $3, asks = $4 WHERE project_id = $1 AND id = $2`, tx.Project, p.id, now, p.asks+1); err != nil {
			return err
		}
		return note(ctx, tx, p.id, now, "asked", topic, in.How, in.Page, in.Words)
	})
	return x, err
}

// unask takes back a signup whose email could not be sent, so that trying
// again works.
func (m *Module) unask(ctx context.Context, project, topic string, x pending) error {
	return m.db.In(ctx, project, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE mail.joins j SET asked_at = NULL, asked = '{}' FROM mail.people p WHERE j.project_id = $1 AND p.project_id = $1 AND p.id = j.person_id AND p.uid = $2 AND j.topic = $3 AND j.asked_at = $4`, tx.Project, x.uid, topic, x.at); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE mail.people SET asks = greatest(asks - 1, 0) WHERE project_id = $1 AND uid = $2`, tx.Project, x.uid)
		return err
	})
}

// join makes what was asked so. With in nil it is what the form took down at
// that time. ok false: there was nothing to confirm.
func (m *Module) join(ctx context.Context, project, topic string, who func(platdb.Tx, time.Time) (*person, error), in *signup, at time.Time) (p *person, back string, ok bool, err error) {
	now, puid, already := platdb.MS(m.now()), "", false
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		puid = tx.Project
		if p, err = who(tx, now); err != nil {
			return err
		}
		var asked, joined, left *time.Time
		var b []byte
		err := tx.QueryRow(ctx, `SELECT asked_at, asked, joined_at, left_at FROM mail.joins WHERE project_id = $1 AND person_id = $2 AND topic = $3 FOR UPDATE`, tx.Project, p.id, topic).Scan(&asked, &b, &joined, &left)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		is := joined != nil && left == nil && p.stopped == nil
		s := in
		if s == nil {
			s = &signup{}
			if err := json.Unmarshal(b, s); err != nil && b != nil {
				return err
			}
			back = s.Back
			// They said no after they asked, and a restored platform database
			// does not know. A link from before that is no yes.
			no, err := m.noSince(ctx, tx.Project, p.Email, topic)
			if err != nil {
				return err
			}
			if asked == nil || !asked.Equal(at) { // the button pressed twice, or of an email before the last
				ok, already = is && no.IsZero(), true
				return nil
			}
			if !no.IsZero() && !no.Before(at) {
				return nil
			}
		}
		ok = true
		changed := false
		if s.Name != "" && s.Name != p.Name {
			p.Name, changed = s.Name, true
		}
		for k, v := range s.Facts {
			if p.Facts[k] != v {
				p.Facts[k], changed = v, true
			}
		}
		if p.stopped != nil { // yes to this one is no yes to the others
			if _, err := tx.Exec(ctx, `UPDATE mail.joins SET left_at = $3 WHERE project_id = $1 AND person_id = $2 AND left_at IS NULL`, tx.Project, p.id, *p.stopped); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE mail.people SET name = $3, facts = $4, stopped_at = NULL, asked_at = NULL, asks = 0 WHERE project_id = $1 AND id = $2`, tx.Project, p.id, p.Name, p.Facts); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail.joins (project_id, person_id, topic, joined_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (project_id, person_id, topic) DO UPDATE SET asked_at = NULL, asked = '{}', left_at = NULL, joined_at = CASE WHEN $5 THEN joins.joined_at ELSE $4 END`,
			tx.Project, p.id, topic, now, is); err != nil {
			return err
		}
		how := s.How
		if in == nil {
			how = "link"
		}
		switch {
		case !is:
			return note(ctx, tx, p.id, now, "joined", topic, how, s.Page, s.Words)
		case changed:
			return note(ctx, tx, p.id, now, "changed", topic, how, s.Page, "")
		}
		return nil
	})
	if err != nil || !ok || already {
		return p, back, ok, err
	}
	for _, t := range []string{"", topic} {
		if err = m.keepNo(ctx, puid, p.Email, t, false); err != nil {
			return p, back, ok, err
		}
	}
	m.wake()
	return p, back, true, nil
}

// leave takes a person off topics, or off everything (none named), and drops
// what waits for a yes there. at is the time it is noted under, zero when
// they were off already.
func (m *Module) leave(ctx context.Context, project, uid string, topics []string, how, what string) (at time.Time, err error) {
	now, puid, address := platdb.MS(m.now()), "", ""
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		p, err := onePerson(ctx, tx, `p.uid = $2`, uid)
		if err != nil {
			return err
		}
		puid, address = tx.Project, p.Email
		return nil
	})
	if err != nil {
		return at, err
	}
	// First where a restored platform database can't lose it.
	for _, t := range topics {
		if err := m.keepNo(ctx, puid, address, t, true); err != nil {
			return at, err
		}
	}
	if len(topics) == 0 {
		if err := m.keepNo(ctx, puid, address, "", true); err != nil {
			return at, err
		}
	}
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		p, err := onePerson(ctx, tx, `p.uid = $2 FOR UPDATE`, uid)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mail.joins SET asked_at = NULL, asked = '{}' WHERE project_id = $1 AND person_id = $2 AND asked_at IS NOT NULL AND (cardinality($3::text[]) = 0 OR topic = ANY($3))`, tx.Project, p.id, append([]string{}, topics...)); err != nil {
			return err
		}
		if len(topics) == 0 {
			// Said again, it is a no of its own: the undo of the first does not reach it.
			if _, err := tx.Exec(ctx, `UPDATE mail.people SET stopped_at = $3 WHERE project_id = $1 AND id = $2`, tx.Project, p.id, now); err != nil {
				return err
			}
			if p.stopped != nil {
				return nil
			}
			at = now
			return note(ctx, tx, p.id, now, what, "", how, "", "")
		}
		for _, t := range topics {
			on, err := topicsOf(ctx, tx, p.id)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE mail.joins SET left_at = $4 WHERE project_id = $1 AND person_id = $2 AND topic = $3 AND joined_at IS NOT NULL`, tx.Project, p.id, t, now); err != nil {
				return err
			}
			if _, ok := on[t]; !ok {
				continue
			}
			at = now
			if err := note(ctx, tx, p.id, now, "left", t, how, "", ""); err != nil {
				return err
			}
		}
		return nil
	})
	return at, err
}

// back undoes one leave, by the time it was noted under. ok false: there is
// nothing of it left to undo.
func (m *Module) back(ctx context.Context, project, uid string, at time.Time) (ok bool, err error) {
	now, puid, address := platdb.MS(m.now()), "", ""
	var topics, noes []string
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		p, err := onePerson(ctx, tx, `p.uid = $2 FOR UPDATE`, uid)
		if err != nil {
			return err
		}
		puid, address = tx.Project, p.Email
		rows, err := tx.Query(ctx, `UPDATE mail.joins SET left_at = NULL WHERE project_id = $1 AND person_id = $2 AND left_at = $3 RETURNING topic`, tx.Project, p.id, at)
		if err != nil {
			return err
		}
		if topics, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		noes = topics
		if p.stopped != nil && p.stopped.Equal(at) {
			if _, err := tx.Exec(ctx, `UPDATE mail.people SET stopped_at = NULL WHERE project_id = $1 AND id = $2`, tx.Project, p.id); err != nil {
				return err
			}
			on, err := topicsOf(ctx, tx, p.id)
			if err != nil {
				return err
			}
			topics, noes = slices.Collect(maps.Keys(on)), append(noes, "")
		}
		if ok = len(noes) > 0; !ok {
			return nil
		}
		slices.Sort(topics)
		return note(ctx, tx, p.id, now, "back", strings.Join(topics, ", "), "link", "", "")
	})
	if err != nil || !ok {
		return ok, err
	}
	for _, t := range noes {
		if err := m.keepNo(ctx, puid, address, t, false); err != nil {
			return ok, err
		}
	}
	m.wake()
	return ok, nil
}

// topicsOf are the topics a person is on.
func topicsOf(ctx context.Context, tx platdb.Tx, person int64) (map[string]time.Time, error) {
	rows, err := tx.Query(ctx, `SELECT topic, joined_at FROM mail.joins WHERE project_id = $1 AND person_id = $2 AND joined_at IS NOT NULL AND left_at IS NULL`, tx.Project, person)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	var t string
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&t, &at}, func() error { out[t] = at.UTC(); return nil })
	return out, err
}
