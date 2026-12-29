package mailroom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/ids"
	"github.com/shiptiffin/tiffin/internal/letter"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/page"
)

// What the owner sees.

// TopicInfo is something people sign up for.
type TopicInfo struct {
	Key    string            `json:"key"`
	Name   string            `json:"name"`
	About  string            `json:"about,omitempty"`
	Asks   map[string]string `json:"asks,omitempty" doc:"The form's other fields and their kind"`
	People int64             `json:"people"`
	Form   string            `json:"form" doc:"Where the site's form posts to; opened in a browser it is a signup page"`
}

// EmailInfo is an email that goes out by itself.
type EmailInfo struct {
	Name    string    `json:"name"`
	Starts  string    `json:"starts" enum:"joins,buys,abandons,ends,date,app"`
	Of      string    `json:"of,omitempty" doc:"The topic, offer or field that sets it off"`
	Start   string    `json:"start" doc:"What sets it off, in words"`
	When    string    `json:"when" doc:"When it goes, in words"`
	Offset  int64     `json:"offset" doc:"Minutes after what sets it off; before it when negative"`
	Unless  string    `json:"unless,omitempty"`
	Topic   string    `json:"topic,omitempty"`
	Subject string    `json:"subject,omitempty" doc:"Empty: the site writes it"`
	Site    bool      `json:"site" doc:"The site's own code writes it"`
	Since   time.Time `json:"since,omitzero" doc:"Nothing that happened before sets it off"`
	Waiting int64     `json:"waiting" doc:"Planned for somebody"`
	Sent    int64     `json:"sent"`
	Skipped int64     `json:"skipped" doc:"Left out, each with a reason"`
	Bought  int64     `json:"bought" doc:"People who bought something in the 7 days after it. Some would have anyway"`
	Paused  bool      `json:"paused"`
}

// Status is how a project's mailroom stands.
type Status struct {
	On       bool        `json:"on" doc:"The project's config has a mailroom"`
	Topics   []TopicInfo `json:"topics"`
	Emails   []EmailInfo `json:"emails"`
	People   int64       `json:"people" doc:"On at least one topic"`
	Joined   int64       `json:"joined" doc:"In the last 30 days"`
	Left     int64       `json:"left" doc:"Unsubscribed in the last 30 days"`
	Sent     int64       `json:"sent" doc:"In the last 30 days"`
	Bought   int64       `json:"bought" doc:"People who bought within 7 days of an email, in the last 30 days"`
	Sells    bool        `json:"sells"`
	From     string      `json:"from,omitempty"`
	Leaves   bool        `json:"leaves" doc:"false: emails are captured in the dev inbox, none goes out"`
	Address  string      `json:"address,omitempty" doc:"The postal address under every email"`
	Paused   bool        `json:"paused" doc:"Nothing goes out for this project"`
	Why      string      `json:"why,omitempty" doc:"Why it was paused, when the box did it"`
	Held     string      `json:"held,omitempty" doc:"Why nothing goes out from this box: tiffin mailroom release"`
	Host     string      `json:"host,omitempty"`
	Problems []string    `json:"problems"`
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// describe says when an email goes.
func (s *shop) describe(name string, e manifest.MailEmail) EmailInfo {
	kind, of := e.Start()
	out := EmailInfo{Name: name, Starts: kind, Of: of, Unless: e.Unless, Topic: s.room.TopicOf(e), Subject: e.Subject, Site: e.Words == ""}
	event := ""
	switch kind {
	case "joins":
		out.Start, event = "Joins "+s.room.Topics[of].Name, "they join"
	case "buys":
		out.Start, event = "Buys "+s.offerName(of), "they buy"
		if of == manifest.AnyOffer {
			out.Start = "Buys anything"
		}
	case "abandons":
		out.Start, event = "Leaves the checkout of "+s.offerName(of), "they left"
	case "ends":
		out.Start, event = s.offerName(of)+" ends", "it ends"
	case "date":
		out.Start, event = fieldLabel(of), "the day"
	case "app":
		out.Start, out.When = "Your code", "When your code says so"
		return out
	}
	a, _ := manifest.ParseWait(e.After)
	b, _ := manifest.ParseWait(e.Before)
	zero := time.Unix(0, 0).UTC()
	switch {
	case a.N > 0:
		out.When, out.Offset = plural(a.N, a.Unit)+" after "+event, int64(a.From(zero).Sub(zero)/time.Minute)
	case b.N > 0:
		out.When, out.Offset = plural(b.N, b.Unit)+" before "+event, int64(b.Until(zero).Sub(zero)/time.Minute)
	case kind == "date" || kind == "ends":
		out.When = "On the day"
	default:
		out.When = "Right away"
	}
	return out
}

// boughtAfter counts people who paid within a week of an email in cond.
const boughtAfter = `(SELECT count(DISTINCT d.person_id) FROM mail.sends d JOIN mail.people p ON p.project_id = $1 AND p.id = d.person_id
	JOIN sales.orders o ON o.project_id = $1 AND o.email = p.email AND o.live AND o.status = 'paid' AND o.source <> '' AND o.paid_at > d.done_at AND o.paid_at < d.done_at + interval '7 days'
	WHERE d.project_id = $1 AND d.state = 'sent' AND NOT (o.total > 0 AND o.refunded >= o.total)`

// notLeft drops what is planned for somebody who said no since. It stays in
// the table, because they may undo that, but it does not go out. $%d is topics.
const notLeft = ` AND NOT (d.state = 'planned' AND EXISTS (SELECT 1 FROM mail.people q WHERE q.project_id = $1 AND q.id = d.person_id AND (q.stopped_at IS NOT NULL
	OR coalesce($%[1]d::jsonb ->> d.email, '') <> '' AND NOT EXISTS (SELECT 1 FROM mail.joins j WHERE j.project_id = $1 AND j.person_id = q.id AND j.topic = $%[1]d::jsonb ->> d.email AND j.joined_at IS NOT NULL AND j.left_at IS NULL))))`

// topics is the topic of every email that has one.
func (s *shop) topics() string {
	out := map[string]string{}
	for k, e := range s.room.Emails {
		if t := s.room.TopicOf(e); t != "" {
			out[k] = t
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (m *Module) overview(ctx context.Context, project string) (*Status, error) {
	s, err := m.spec(ctx, project)
	if err != nil {
		return nil, err
	}
	out := &Status{On: s != nil, Topics: []TopicInfo{}, Emails: []EmailInfo{}, Problems: []string{}}
	if s == nil {
		s = m.bare(ctx, project)
	}
	out.Sells, out.Address, out.Host = s.pay != nil, s.address(), s.brand.Host
	if out.From, err = email.Sender(ctx, m.p, project); err != nil {
		return nil, err
	}
	if out.Leaves, err = email.Leaves(ctx, m.p, project); err != nil {
		return nil, err
	}
	if out.Held, err = m.held(ctx); err != nil {
		return nil, err
	}
	for _, k := range slices.Sorted(maps.Keys(s.room.Topics)) {
		t := s.room.Topics[k]
		out.Topics = append(out.Topics, TopicInfo{Key: k, Name: t.Name, About: t.About, Asks: t.Asks, Form: basePath + "/" + k})
	}
	for k, e := range s.room.Emails {
		out.Emails = append(out.Emails, s.describe(k, e))
	}
	order := []string{"joins", "date", "abandons", "buys", "ends", "app"}
	sort.Slice(out.Emails, func(i, j int) bool {
		a, b := out.Emails[i], out.Emails[j]
		if x, y := slices.Index(order, a.Starts), slices.Index(order, b.Starts); x != y {
			return x < y
		}
		if a.Of != b.Of {
			return a.Of < b.Of
		}
		if a.Offset != b.Offset {
			return a.Offset < b.Offset
		}
		return a.Name < b.Name
	})
	month := platdb.MS(m.now()).AddDate(0, 0, -30)
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) `+strings.Replace(audience, "$2", "''", 2)+`),
			(SELECT count(DISTINCT person_id) FROM mail.history WHERE project_id = $1 AND what = 'joined' AND at > $2),
			(SELECT count(DISTINCT person_id) FROM mail.history WHERE project_id = $1 AND what IN ('left', 'stopped', 'complained') AND at > $2),
			(SELECT count(*) FROM mail.sends WHERE project_id = $1 AND state = 'sent' AND done_at > $2), `+boughtAfter+` AND d.done_at > $2)`, tx.Project, month).
			Scan(&out.People, &out.Joined, &out.Left, &out.Sent, &out.Bought); err != nil {
			return err
		}
		for i := range out.Topics {
			if err := tx.QueryRow(ctx, `SELECT count(*) `+audience, tx.Project, out.Topics[i].Key).Scan(&out.Topics[i].People); err != nil {
				return err
			}
		}
		for i := range out.Emails {
			e := &out.Emails[i]
			err := tx.QueryRow(ctx, `SELECT e.since, EXISTS (SELECT 1 FROM mail.pauses x WHERE x.project_id = $1 AND x.name = $2),
				(SELECT count(*) FROM mail.sends d WHERE d.project_id = $1 AND d.email = $2 AND d.state IN ('planned', 'handed')`+fmt.Sprintf(notLeft, 3)+`),
				(SELECT count(*) FROM mail.sends d WHERE d.project_id = $1 AND d.email = $2 AND d.state = 'sent'),
				(SELECT count(*) FROM mail.sends d WHERE d.project_id = $1 AND d.email = $2 AND d.state = 'skipped'), `+boughtAfter+` AND d.email = $2)
				FROM mail.emails e WHERE e.project_id = $1 AND e.name = $2`, tx.Project, e.Name, s.topics()).Scan(&e.Since, &e.Paused, &e.Waiting, &e.Sent, &e.Skipped, &e.Bought)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			e.Since = e.Since.UTC()
		}
		err := tx.QueryRow(ctx, `SELECT true, why FROM mail.pauses WHERE project_id = $1 AND name = ''`, tx.Project).Scan(&out.Paused, &out.Why)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !out.On {
		return out, nil
	}
	if out.From == "" {
		out.Problems = append(out.Problems, "The project has no email yet: add services.email.")
	} else if !out.Leaves {
		out.Problems = append(out.Problems, "Emails don't leave the box yet. They are captured in the dev inbox, so you can look at them.")
	}
	if out.Address == "" {
		out.Problems = append(out.Problems, "There is no postal address under the emails. US law asks for one; a PO box will do.")
	}
	return out, nil
}

// SendInfo is one email to one person.
type SendInfo struct {
	ID           string     `json:"id"`
	Person       string     `json:"person"`
	To           string     `json:"to"`
	Name         string     `json:"name,omitempty"`
	Email        string     `json:"email,omitempty" doc:"Which email; empty for an announcement"`
	Announcement string     `json:"announcement,omitempty"`
	State        string     `json:"state" enum:"planned,handed,sent,skipped" doc:"handed: on its way out"`
	At           time.Time  `json:"at" doc:"When it is due, or was"`
	DoneAt       *time.Time `json:"doneAt,omitempty"`
	Subject      string     `json:"subject,omitempty"`
	Why          string     `json:"why,omitempty" doc:"Why it was left out"`
	Trouble      string     `json:"trouble,omitempty" doc:"What went wrong the last time; it is tried again"`
}

func (m *Module) sends(ctx context.Context, project, cond string, args ...any) (out []SendInfo, err error) {
	out = []SendInfo{}
	s, err := m.spec(ctx, project)
	if err != nil {
		return nil, err
	}
	if s == nil {
		s = m.bare(ctx, project)
	}
	cond, order, _ := strings.Cut(cond, " ORDER BY ")
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT d.uid, p.uid, p.email, p.name, d.email, CASE WHEN d.email = '' THEN d.cause ELSE '' END, d.state, d.next_try, d.at, d.done_at, d.subject, d.why, d.error
			FROM mail.sends d JOIN mail.people p ON p.project_id = $1 AND p.id = d.person_id WHERE d.project_id = $1 AND `+cond+fmt.Sprintf(notLeft, len(args)+2)+` ORDER BY `+order, append(append([]any{tx.Project}, args...), s.topics())...)
		if err != nil {
			return err
		}
		var x SendInfo
		var next time.Time
		_, err = pgx.ForEachRow(rows, []any{&x.ID, &x.Person, &x.To, &x.Name, &x.Email, &x.Announcement, &x.State, &next, &x.At, &x.DoneAt, &x.Subject, &x.Why, &x.Trouble}, func() error {
			y := x
			if y.At = y.At.UTC(); y.State == "planned" {
				y.At = next.UTC()
			}
			if x.DoneAt != nil {
				t := x.DoneAt.UTC()
				y.DoneAt = &t
			}
			out = append(out, y)
			return nil
		})
		return err
	})
	return out, err
}

// PersonInfo is somebody the project knows.
type PersonInfo struct {
	Project string     `json:"project"`
	ID      string     `json:"id"`
	Email   string     `json:"email"`
	Name    string     `json:"name,omitempty"`
	Topics  []string   `json:"topics" doc:"What they are on"`
	Bought  []string   `json:"bought" doc:"The offers they paid for"`
	Since   time.Time  `json:"since"`
	Stopped *time.Time `json:"stopped,omitempty" doc:"Unsubscribed from everything"`
	Asked   bool       `json:"asked,omitempty" doc:"Signed up and hasn't confirmed yet"`
	seq     int64
}

type peopleFilter struct {
	project, search, topic, show string
	before                       int64
	limit                        int
}

func (m *Module) people(ctx context.Context, f peopleFilter) ([]PersonInfo, error) {
	out := []PersonInfo{}
	err := m.db.For(ctx, f.project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT c.name, p.id, p.uid, p.email, p.name, p.created_at, p.stopped_at,
			ARRAY(SELECT j.topic FROM mail.joins j WHERE j.project_id = p.project_id AND j.person_id = p.id AND j.joined_at IS NOT NULL AND j.left_at IS NULL AND p.stopped_at IS NULL ORDER BY j.topic),
			ARRAY(SELECT DISTINCT o.offer FROM sales.orders o WHERE o.project_id = p.project_id AND o.email = p.email AND o.live AND o.status = 'paid' ORDER BY o.offer),
			EXISTS (SELECT 1 FROM mail.joins j WHERE j.project_id = p.project_id AND j.person_id = p.id AND j.asked_at IS NOT NULL AND (j.joined_at IS NULL OR j.left_at IS NOT NULL))
			FROM mail.people p JOIN core.projects c ON c.id = p.project_id
			WHERE ($1 = '' OR p.project_id::text = $1) AND ($2 = 0 OR p.id < $2) AND ($3 = '' OR p.email LIKE $3 OR lower(p.name) LIKE $3)
			AND ($4 = '' OR p.stopped_at IS NULL AND EXISTS (SELECT 1 FROM mail.joins j WHERE j.project_id = p.project_id AND j.person_id = p.id AND j.topic = $4 AND j.joined_at IS NOT NULL AND j.left_at IS NULL))
			AND ($5 <> 'bought' OR EXISTS (SELECT 1 FROM sales.orders o WHERE o.project_id = p.project_id AND o.email = p.email AND o.live AND o.status = 'paid'))
			AND ($5 <> 'joined' OR p.stopped_at IS NULL AND EXISTS (SELECT 1 FROM mail.joins j WHERE j.project_id = p.project_id AND j.person_id = p.id AND j.joined_at IS NOT NULL AND j.left_at IS NULL))
			AND ($5 <> 'left' OR p.stopped_at IS NOT NULL OR EXISTS (SELECT 1 FROM mail.joins j WHERE j.project_id = p.project_id AND j.person_id = p.id AND j.left_at IS NOT NULL))
			ORDER BY p.id DESC LIMIT $6`, tx.Project, f.before, like(f.search), f.topic, f.show, f.limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x PersonInfo, err error) {
			err = r.Scan(&x.Project, &x.seq, &x.ID, &x.Email, &x.Name, &x.Since, &x.Stopped, &x.Topics, &x.Bought, &x.Asked)
			x.Since = x.Since.UTC()
			return x, err
		})
		return err
	})
	if out == nil {
		out = []PersonInfo{}
	}
	return out, err
}

func like(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s) + "%"
}

// Happened is a line of a person's history.
type Happened struct {
	At    time.Time `json:"at"`
	What  string    `json:"what" enum:"asked,joined,changed,left,stopped,back,complained,bought,wrote"`
	Topic string    `json:"topic,omitempty"`
	How   string    `json:"how,omitempty" doc:"form, link, app, owner, mail program or mail service"`
	Page  string    `json:"page,omitempty"`
	Words string    `json:"words,omitempty" doc:"What they were told they would get, or what they wrote"`
	Order string    `json:"order,omitempty"`
	Chat  string    `json:"chat,omitempty" doc:"The front desk conversation"`
	Total int64     `json:"total,omitempty"`
	Cur   string    `json:"currency,omitempty"`
}

// PersonView is everything about one person.
type PersonView struct {
	PersonInfo
	Facts   map[string]string `json:"facts"`
	History []Happened        `json:"history" doc:"The newest first"`
	Emails  []SendInfo        `json:"emails" doc:"Planned, sent and left out, the newest first"`
}

func (m *Module) view(ctx context.Context, project, uid string) (*PersonView, error) {
	out := &PersonView{History: []Happened{}}
	var p *person
	err := m.db.In(ctx, project, func(tx platdb.Tx) (err error) {
		if p, err = onePerson(ctx, tx, `p.uid = $2`, uid); err != nil {
			return err
		}
		on, err := topicsOf(ctx, tx, p.id)
		if err != nil {
			return err
		}
		out.PersonInfo = PersonInfo{Project: project, ID: p.uid, Email: p.Email, Name: p.Name, Topics: slices.Sorted(maps.Keys(on)), Bought: []string{}, Since: p.created.UTC(), Stopped: p.stopped, Asked: p.asked != nil}
		if out.Topics == nil || p.stopped != nil {
			out.Topics = []string{}
		}
		out.Facts = p.Facts
		rows, err := tx.Query(ctx, `SELECT at, what, topic, how, page, words, ord, chat, total, cur FROM (
			SELECT at, what, topic, how, page, words, '' AS ord, '' AS chat, 0::bigint AS total, '' AS cur, id AS seq FROM mail.history WHERE project_id = $1 AND person_id = $2
			UNION ALL SELECT o.paid_at, 'bought', o.offer, '', '', o.name, o.uid, '', o.total, o.currency, 0 FROM sales.orders o WHERE o.project_id = $1 AND o.email = $3 AND o.live AND o.status = 'paid' AND o.paid_at IS NOT NULL
			UNION ALL SELECT c.started_at, 'wrote', '', '', c.page, coalesce((SELECT left(q.question, 300) FROM support.messages q WHERE q.project_id = $1 AND q.conversation = c.id ORDER BY q.id LIMIT 1), ''), '', c.id, 0, '', 0
				FROM support.conversations c WHERE c.project_id = $1 AND lower(c.email) = $3 AND NOT c.test) x ORDER BY at DESC, seq DESC LIMIT 200`, tx.Project, p.id, p.Email)
		if err != nil {
			return err
		}
		var h Happened
		_, err = pgx.ForEachRow(rows, []any{&h.At, &h.What, &h.Topic, &h.How, &h.Page, &h.Words, &h.Order, &h.Chat, &h.Total, &h.Cur}, func() error {
			y := h
			y.At = h.At.UTC()
			if y.What == "bought" && !slices.Contains(out.Bought, y.Topic) {
				out.Bought = append(out.Bought, y.Topic)
			}
			out.History = append(out.History, y)
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Emails, err = m.sends(ctx, project, `d.person_id = $2 ORDER BY coalesce(d.done_at, d.next_try) DESC, d.id DESC LIMIT 200`, p.id)
	return out, err
}

// forget deletes a person, for good.
func (m *Module) forget(ctx context.Context, project, uid string) error {
	puid, address := "", ""
	if err := m.db.In(ctx, project, func(tx platdb.Tx) error {
		p, err := onePerson(ctx, tx, `p.uid = $2`, uid)
		if err == nil {
			puid, address = tx.Project, p.Email
		}
		return err
	}); err != nil {
		return err
	}
	if err := m.keepNo(ctx, puid, address, "", true); err != nil {
		return err
	}
	return m.db.In(ctx, project, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO mail.forgotten (project_id, hash) VALUES ($1, sha256(convert_to($2, 'UTF8'))) ON CONFLICT DO NOTHING`, tx.Project, address); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM mail.people WHERE project_id = $1 AND uid = $2`, tx.Project, uid)
		return err
	})
}

// ---- looking at an email ----

// Preview is an email as somebody gets it.
type Preview struct {
	Subject string `json:"subject"`
	From    string `json:"from,omitempty"`
	To      string `json:"to" doc:"Somebody made up"`
	HTML    string `json:"html"`
	Text    string `json:"text"`
	Skipped string `json:"skipped,omitempty" doc:"The site would not send it to them, for this reason"`
	People  int64  `json:"people,omitempty" doc:"An announcement: who gets it now"`
	Minutes int64  `json:"minutes,omitempty" doc:"An announcement: how long it takes to go out"`
}

// sample is a made-up person who has everything an email may name.
func (m *Module) sample(s *shop, name string) *send {
	now := m.now().UTC()
	d := &send{uid: "preview", email: name, project: s.project, p: person{uid: "psn_preview", Email: "sam@example.com", Name: "Sam", Facts: map[string]string{}}}
	e := s.room.Emails[name]
	day := now.AddDate(0, 0, 7)
	if w, _ := manifest.ParseWait(e.Before); w.N > 0 {
		day = w.From(now)
	}
	for _, t := range s.room.Topics {
		for f, kind := range t.Asks {
			d.p.Facts[f] = map[string]string{"date": day.Format(time.DateOnly), "number": "7", "text": fieldLabel(f)}[kind]
		}
	}
	kind, of := e.Start()
	d.about.Day = day.Format(time.DateOnly)
	switch kind {
	case "buys", "abandons", "ends":
		if d.about.Offer = of; of == manifest.AnyOffer {
			d.about.Offer = slices.Sorted(maps.Keys(s.pay.Offers))[0]
		}
		d.about.Order, d.about.Until = "order_preview", day.Format(time.DateOnly)
	}
	return d
}

func (m *Module) preview(ctx context.Context, s *shop, name string, a *Written, topic string) (*Preview, error) {
	d := m.sample(s, name)
	from, err := email.Sender(ctx, m.p, s.project)
	if err != nil {
		return nil, err
	}
	w := Written{}
	switch spec := s.room.Emails[name]; {
	case a != nil:
		w = *a
	case spec.Words != "":
		w = Written{Subject: spec.Subject, Preview: spec.Preview, Words: spec.Words}
	default:
		got, err := m.askWords(ctx, s, d, true)
		if err != nil {
			return nil, &refusal{502, "Your site could not write it. " + err.Error()}
		}
		w = *got
	}
	out := &Preview{From: from, To: d.p.Email}
	if w.Skip != "" {
		out.Skipped = oneLine(w.Skip, 300)
		return out, nil
	}
	if spec := s.room.Emails[name]; spec.App { // what the app hands over is not known here
		d.about.Data = map[string]any{}
		for n := range names(w) {
			d.about.Data[n] = "{" + n + "}"
		}
	}
	if a != nil {
		if d.cause = "preview"; topic != "" {
			d.cause = "topic:" + topic
		}
	}
	msg, why, err := m.lay(ctx, s, d, w, true)
	if err != nil {
		return nil, &refusal{422, err.Error()}
	}
	if why != "" {
		out.Skipped = why
		return out, nil
	}
	out.Subject, out.HTML, out.Text = msg.Subject, msg.HTML, msg.Text
	return out, nil
}

// ---- announcements ----

// Announcement is an email to everybody on a topic, once.
type Announcement struct {
	ID        string     `json:"id"`
	Topic     string     `json:"topic,omitempty" doc:"Empty: everybody who signed up for something"`
	Subject   string     `json:"subject"`
	Preview   string     `json:"preview,omitempty"`
	Words     string     `json:"words"`
	State     string     `json:"state" enum:"draft,scheduled,sending,sent,stopped"`
	At        *time.Time `json:"at,omitempty"`
	DoneAt    *time.Time `json:"doneAt,omitempty"`
	ChangedAt time.Time  `json:"changedAt"`
	By        string     `json:"by,omitempty"`
	People    int64      `json:"people" doc:"Whom it goes to, or went to"`
	Sent      int64      `json:"sent"`
	Skipped   int64      `json:"skipped"`
	Left      int64      `json:"left" doc:"People who unsubscribed in the 7 days after they got it"`
	Bought    int64      `json:"bought" doc:"People who bought something in the 7 days after it"`
}

func (m *Module) announcements(ctx context.Context, project, cond string, args ...any) (out []Announcement, err error) {
	out = []Announcement{}
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT a.uid, a.topic, a.subject, a.preview, a.words, a.state, a.at, a.done_at, a.changed_at, a.by,
			CASE WHEN a.state IN ('draft', 'scheduled') THEN (SELECT count(*) `+strings.ReplaceAll(audience, "$2", "a.topic")+`)
				ELSE (SELECT count(*) FROM mail.sends d WHERE d.project_id = $1 AND d.cause = a.uid) END,
			(SELECT count(*) FROM mail.sends d WHERE d.project_id = $1 AND d.cause = a.uid AND d.state = 'sent'),
			(SELECT count(*) FROM mail.sends d WHERE d.project_id = $1 AND d.cause = a.uid AND d.state = 'skipped'),
			(SELECT count(DISTINCT d.person_id) FROM mail.sends d JOIN mail.history h ON h.project_id = $1 AND h.person_id = d.person_id AND h.what IN ('left', 'stopped', 'complained') AND h.at > d.done_at AND h.at < d.done_at + interval '7 days'
				WHERE d.project_id = $1 AND d.cause = a.uid AND d.state IN ('handed', 'sent')), `+boughtAfter+` AND d.cause = a.uid)
			FROM mail.announcements a WHERE a.project_id = $1 AND `+cond, append([]any{tx.Project}, args...)...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x Announcement, err error) {
			err = r.Scan(&x.ID, &x.Topic, &x.Subject, &x.Preview, &x.Words, &x.State, &x.At, &x.DoneAt, &x.ChangedAt, &x.By, &x.People, &x.Sent, &x.Skipped, &x.Left, &x.Bought)
			x.ChangedAt = x.ChangedAt.UTC()
			return x, err
		})
		return err
	})
	if out == nil {
		out = []Announcement{}
	}
	return out, err
}

func (m *Module) announcement(ctx context.Context, project, uid string) (*Announcement, error) {
	l, err := m.announcements(ctx, project, `a.uid = $2`, uid)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, errNoAnnouncement
	}
	return &l[0], nil
}

var errNoAnnouncement = errors.New("no such announcement")

// checkWords says what is wrong with an announcement before it goes.
func (s *shop) checkWords(a Written, topic string) error {
	t, ok := s.room.Topics[topic]
	if topic != "" && !ok {
		return &refusal{422, "There is no topic " + quote(topic) + "."}
	}
	if strings.TrimSpace(a.Subject) == "" {
		return &refusal{422, "Give it a subject."}
	}
	if err := checkLetter(a.Words); err != nil {
		return &refusal{422, err.Error()}
	}
	for n, hasElse := range names(a) {
		_, asked := t.Asks[n]
		if n == "site" || n == "email" || hasElse && (n == "name" || asked) {
			continue
		}
		if n == "name" || asked {
			return &refusal{422, fmt.Sprintf("Not everybody gave their %s: write {%s|something else} so nobody is left out.", n, n)}
		}
		return &refusal{422, fmt.Sprintf("Nothing is known as {%s}.", n)}
	}
	return nil
}

func (m *Module) saveAnnouncement(ctx context.Context, project, uid string, a Written, topic, by string) (_ string, changed time.Time, _ error) {
	now := platdb.MS(m.now())
	changed = now
	made := uid == ""
	if made {
		uid = ids.NewAt("ann", now)
	}
	err := m.db.In(ctx, project, func(tx platdb.Tx) error {
		if made {
			_, err := tx.Exec(ctx, `INSERT INTO mail.announcements (project_id, uid, topic, subject, preview, words, created_at, changed_at, by) VALUES ($1,$2,$3,$4,$5,$6,$7,$7,$8)`, tx.Project, uid, topic, a.Subject, a.Preview, a.Words, now, by)
			return err
		}
		// changed_at tells one draft from the next, also of two at once.
		err := tx.QueryRow(ctx, `UPDATE mail.announcements SET topic = $3, subject = $4, preview = $5, words = $6, changed_at = greatest($7, changed_at + interval '1 millisecond') WHERE project_id = $1 AND uid = $2 AND state = 'draft' RETURNING changed_at`,
			tx.Project, uid, topic, a.Subject, a.Preview, a.Words, now).Scan(&changed)
		if errors.Is(err, pgx.ErrNoRows) {
			err = &refusal{409, "Only a draft can be changed. Stop a scheduled announcement first."}
		}
		return err
	})
	return uid, changed, err
}

var errChanged = &refusal{409, "Somebody changed it since you read it. Look at it once more."}

// goAnnouncement has one go at a time, or now, as it was read: in x's words,
// to that many people.
func (m *Module) goAnnouncement(ctx context.Context, project string, x *Announcement, people int64, at time.Time) error {
	now := platdb.MS(m.now())
	err := m.db.In(ctx, project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE mail.announcements SET state = 'scheduled', at = $4 WHERE project_id = $1 AND uid = $2 AND state = 'draft' AND changed_at = $3`, tx.Project, x.ID, x.ChangedAt, platdb.MS(at))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if x.State != "draft" {
				return &refusal{409, "It is not a draft any more."}
			}
			return errChanged
		}
		var n int64
		if at.After(now) { // whoever is on the list then
			err = tx.QueryRow(ctx, `SELECT count(*) `+audience, tx.Project, x.Topic).Scan(&n)
		} else {
			n, err = startAnnouncement(ctx, tx, x.ID, now)
		}
		if err == nil && n != people {
			err = &refusal{409, fmt.Sprintf("It would go to %d people, not %d.", n, people)}
		}
		return err
	})
	m.wake()
	return err
}

// stopAnnouncement: a scheduled one is a draft again; of one that is going
// out, nobody else gets it.
func (m *Module) stopAnnouncement(ctx context.Context, project, uid string) error {
	now := platdb.MS(m.now())
	return m.db.In(ctx, project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE mail.announcements SET state = CASE state WHEN 'scheduled' THEN 'draft' ELSE 'stopped' END, done_at = CASE state WHEN 'scheduled' THEN NULL ELSE $3::timestamptz END,
			at = CASE state WHEN 'scheduled' THEN NULL ELSE at END WHERE project_id = $1 AND uid = $2 AND state IN ('scheduled', 'sending')`, tx.Project, uid, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return &refusal{409, "It is not going out."}
		}
		_, err = tx.Exec(ctx, `UPDATE mail.sends SET state = 'skipped', why = 'You stopped the announcement.', done_at = $3 WHERE project_id = $1 AND cause = $2 AND state = 'planned'`, tx.Project, uid, now)
		return err
	})
}

func cursorID(c string) (int64, error) {
	l, err := page.Decode(c, 1)
	if err != nil || l == nil {
		return 0, err
	}
	n, err := strconv.ParseInt(l[0], 10, 64)
	if err != nil {
		return 0, page.ErrBadCursor
	}
	return n, nil
}

func names(w Written) map[string]bool { return letter.Names(w.Subject, w.Preview, w.Words) }

func checkLetter(words string) error {
	if err := letter.Check(words); err != nil {
		return errors.New("The words: " + err.Error()) // shown as a sentence
	}
	return nil
}
