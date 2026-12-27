package desk

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/page"
)

// store keeps the conversations in the platform database, schema support
// (internal/mod/platdb/sql).
type store struct{ db *platdb.DB }

// Knowledge is what the assistant read on the site.
type Knowledge struct {
	At    time.Time `json:"at" doc:"When the site was last read"`
	Title string    `json:"title" doc:"The home page's title"`
	Pages []string  `json:"pages" doc:"Pages it read"`
	Chars int       `json:"chars" doc:"How much text it kept"`
	body  string
}

func (s *store) knowledge(ctx context.Context, project string) (Knowledge, error) {
	k := Knowledge{Pages: []string{}}
	err := s.db.In(ctx, project, func(tx platdb.Tx) error {
		err := tx.QueryRow(ctx, `SELECT at, title, pages, body FROM support.knowledge WHERE project_id = $1`, tx.Project).Scan(&k.At, &k.Title, &k.Pages, &k.body)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	k.At, k.Chars = k.At.UTC(), len(k.body)
	return k, err
}

func (s *store) putKnowledge(ctx context.Context, project string, k Knowledge) error {
	pages := []string{}
	for _, p := range k.Pages {
		pages = append(pages, platdb.Text(p))
	}
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO support.knowledge (project_id, at, title, pages, body) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (project_id) DO UPDATE SET at = excluded.at, title = excluded.title, pages = excluded.pages, body = excluded.body`,
			tx.Project, platdb.MS(k.At), platdb.Text(k.Title), pages, platdb.Text(k.body))
		return err
	})
}

func (s *store) touchKnowledge(ctx context.Context, project string) error {
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO support.knowledge (project_id, at, title, pages, body) VALUES ($1, $2, '', '{}', '')
			ON CONFLICT (project_id) DO UPDATE SET at = excluded.at`, tx.Project, platdb.MS(time.Now()))
		return err
	})
}

// Chat is one visitor's conversation.
type Chat struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	App       string    `json:"app"`
	Host      string    `json:"host"`
	Page      string    `json:"page" doc:"Where it began"`
	StartedAt time.Time `json:"startedAt"`
	LastAt    time.Time `json:"lastAt"`
	Email     string    `json:"email,omitempty" doc:"Left by the visitor to get a reply"`
	Test      bool      `json:"test,omitempty" doc:"Asked by the owner with desk ask"`
	Waiting   bool      `json:"waiting" doc:"The visitor left an address and nobody has written back yet"`
	Visit     string    `json:"visit,omitempty" doc:"The visit it is part of: analytics journeys --visit shows what they did before and after. Empty when the visitor asked not to be tracked."`
	Messages  []Message `json:"messages"`
	Replies   []Reply   `json:"replies" doc:"What the team wrote back by email"`
	From      string    `json:"from,omitempty" doc:"The address a reply is sent from (one conversation only)"`
	AnswersTo string    `json:"answersTo,omitempty" doc:"Where the visitor's answer to a reply arrives (one conversation only). Empty: set it before replying, with desk set --reply-to."`
}

// Reply is an email the team sent to a visitor.
type Reply struct {
	At      time.Time `json:"at"`
	By      string    `json:"by" doc:"Who wrote it"`
	To      string    `json:"to"`
	Subject string    `json:"subject"`
	Text    string    `json:"text"`
	Message string    `json:"message" doc:"The email's ID (msg_...), for email messages get"`
	Status  string    `json:"status,omitempty" doc:"How far the email got: queued, sent, failed, ..."`
}

// Message is a question and its answer.
type Message struct {
	At       time.Time `json:"at"`
	Page     string    `json:"page" doc:"The page it was asked on"`
	Question string    `json:"question"`
	Reply    string    `json:"reply"`
	Answered bool      `json:"answered" doc:"false: the assistant didn't know"`
	Kind     string    `json:"kind" enum:"question,problem,request,feedback,other" doc:"problem: something doesn't work. request: something the product doesn't offer."`
	Topic    string    `json:"topic" doc:"What it is about, in a few words"`
}

// wantsPerson reports that the assistant's answer isn't the end of it: the
// chat then offers a reply by email.
func (m Message) wantsPerson() bool { return !m.Answered || m.Kind == "problem" || m.Kind == "request" }

// chat reads one conversation: of a project, or with project "" whoever's it
// is. nil: there is none.
func (s *store) chat(ctx context.Context, project, id string) (*Chat, error) {
	var out []*Chat
	err := s.db.For(ctx, project, func(tx platdb.Tx) (err error) {
		out, err = load(ctx, tx, []string{platdb.Text(id)})
		return err
	})
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return out[0], nil
}

// load reads whole conversations, in the order of ids.
func load(ctx context.Context, tx platdb.Tx, ids []string) ([]*Chat, error) {
	out, by := []*Chat{}, map[string]*Chat{}
	rows, err := tx.Query(ctx, `SELECT c.id, p.name, c.app, c.host, c.page, c.started_at, c.last_at, c.email, c.test, c.waiting, c.visit
		FROM support.conversations c JOIN core.projects p ON p.id = c.project_id
		WHERE c.id = ANY ($1) ORDER BY array_position($1, c.id)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		c := &Chat{Messages: []Message{}, Replies: []Reply{}}
		if err := rows.Scan(&c.ID, &c.Project, &c.App, &c.Host, &c.Page, &c.StartedAt, &c.LastAt, &c.Email, &c.Test, &c.Waiting, &c.Visit); err != nil {
			return nil, err
		}
		c.StartedAt, c.LastAt = c.StartedAt.UTC(), c.LastAt.UTC()
		out, by[c.ID] = append(out, c), c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `SELECT conversation, at, page, question, reply, answered, kind, topic FROM support.messages WHERE conversation = ANY ($1) ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var m Message
		if err := rows.Scan(&id, &m.At, &m.Page, &m.Question, &m.Reply, &m.Answered, &m.Kind, &m.Topic); err != nil {
			return nil, err
		}
		m.At = m.At.UTC()
		if c := by[id]; c != nil {
			c.Messages = append(c.Messages, m)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `SELECT conversation, at, author, recipient, subject, body, message FROM support.replies WHERE conversation = ANY ($1) ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r Reply
		if err := rows.Scan(&id, &r.At, &r.By, &r.To, &r.Subject, &r.Text, &r.Message); err != nil {
			return nil, err
		}
		r.At = r.At.UTC()
		if c := by[id]; c != nil {
			c.Replies = append(c.Replies, r)
		}
	}
	return out, rows.Err()
}

// one reports a write that found nothing to change.
func one(what string, n int64, err error) error {
	if err == nil && n == 0 {
		return fmt.Errorf("%s: the conversation is gone", what)
	}
	return err
}

// addReply keeps an email the team sent: the visitor is no longer waiting.
func (s *store) addReply(ctx context.Context, c *Chat, r Reply) error {
	return s.db.In(ctx, c.Project, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO support.replies (project_id, conversation, at, author, recipient, subject, body, message) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			tx.Project, c.ID, platdb.MS(r.At), platdb.Text(r.By), platdb.Text(r.To), platdb.Text(r.Subject), platdb.Text(r.Text), r.Message); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE support.conversations SET waiting = false, last_at = $3 WHERE project_id = $1 AND id = $2`, tx.Project, c.ID, platdb.MS(r.At))
		return err
	})
}

func (s *store) setWaiting(ctx context.Context, c *Chat, waiting bool) error {
	return s.db.In(ctx, c.Project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE support.conversations SET waiting = $3 WHERE project_id = $1 AND id = $2`, tx.Project, c.ID, waiting)
		return one("set waiting", tag.RowsAffected(), err)
	})
}

// waiting counts the visitors of a project nobody has written back to.
func (s *store) waiting(ctx context.Context, project string) (n int, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM support.conversations WHERE project_id = $1 AND waiting AND NOT test`, tx.Project).Scan(&n)
	})
	return
}

// add keeps a message. One without a good answer, from a visitor whose
// address we have, waits for a person.
func (s *store) add(ctx context.Context, c *Chat, m Message) error {
	at := platdb.MS(m.At)
	return s.db.In(ctx, c.Project, func(tx platdb.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO support.conversations AS c (project_id, id, app, host, page, started_at, last_at, test, visit) VALUES ($1, $2, $3, $4, $5, $6, $6, $7, $8)
			ON CONFLICT (project_id, id) DO UPDATE SET last_at = excluded.last_at, waiting = c.waiting OR (c.email <> '' AND $9)`,
			tx.Project, c.ID, c.App, platdb.Text(c.Host), platdb.Text(c.Page), at, c.Test, c.Visit, m.wantsPerson()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO support.messages (project_id, conversation, at, page, question, reply, answered, kind, topic) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			tx.Project, c.ID, at, platdb.Text(m.Page), platdb.Text(m.Question), platdb.Text(m.Reply), m.Answered, m.Kind, platdb.Text(m.Topic))
		return err
	})
}

func (s *store) setEmail(ctx context.Context, c *Chat, email string) error {
	return s.db.In(ctx, c.Project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE support.conversations SET email = $3, waiting = true WHERE project_id = $1 AND id = $2`, tx.Project, c.ID, platdb.Text(email))
		return one("set email", tag.RowsAffected(), err)
	})
}

type chatFilter struct {
	project string // empty: every project
	since   time.Time
	show    string // waiting, unanswered, replied; empty: all
	kind    string
	words   []string // each must be somewhere in the conversation
	before  []string // the last row's key: last, id
	limit   int
}

var likeText = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// chats lists conversations, the latest activity first.
func (s *store) chats(ctx context.Context, f chatFilter) ([]*Chat, error) {
	where, args := `NOT c.test`, []any{}
	// and adds a condition; each ? in it stands for the value v.
	and := func(cond string, v any) {
		if v != nil {
			args = append(args, v)
			cond = strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args)))
		}
		where += ` AND ` + cond
	}
	if !f.since.IsZero() {
		and(`c.last_at >= ?`, f.since)
	}
	const messages, replies = `EXISTS (SELECT FROM support.messages m WHERE m.project_id = c.project_id AND m.conversation = c.id`, `EXISTS (SELECT FROM support.replies r WHERE r.project_id = c.project_id AND r.conversation = c.id`
	switch f.show {
	case "waiting":
		and(`c.waiting`, nil)
	case "unanswered":
		and(messages+` AND NOT m.answered)`, nil)
	case "replied":
		and(replies+`)`, nil)
	}
	if f.kind != "" {
		and(messages+` AND m.kind = ?)`, f.kind)
	}
	for _, w := range f.words {
		and(`(c.email ILIKE ? OR c.host ILIKE ? OR c.page ILIKE ? OR `+messages+` AND (m.question ILIKE ? OR m.reply ILIKE ? OR m.topic ILIKE ?)) OR `+replies+` AND r.body ILIKE ?))`,
			`%`+likeText.Replace(platdb.Text(w))+`%`)
	}
	if len(f.before) == 2 {
		last, err := strconv.ParseInt(f.before[0], 10, 64)
		if err != nil {
			return nil, page.ErrBadCursor
		}
		args = append(args, time.UnixMilli(last), platdb.Text(f.before[1]))
		and(fmt.Sprintf(`(c.last_at, c.id) < ($%d, $%d)`, len(args)-1, len(args)), nil)
	}
	out := []*Chat{}
	err := s.db.For(ctx, f.project, func(tx platdb.Tx) error {
		if f.project != "" {
			and(`c.project_id = ?`, tx.Project)
		}
		args = append(args, f.limit)
		rows, err := tx.Query(ctx, `SELECT c.id FROM support.conversations c WHERE `+where+` ORDER BY c.last_at DESC, c.id DESC LIMIT $`+strconv.Itoa(len(args)), args...)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(ids) == 0 {
			return err
		}
		out, err = load(ctx, tx, ids)
		return err
	})
	return out, err
}

// Topic is something visitors keep asking about.
type Topic struct {
	Project    string `json:"project"`
	Topic      string `json:"topic"`
	Kind       string `json:"kind" enum:"question,problem,request,feedback,other"`
	Messages   int    `json:"messages"`
	Unanswered int    `json:"unanswered"`
	Example    string `json:"example" doc:"The latest one, in the visitor's words"`
}

func (s *store) topics(ctx context.Context, project string, since time.Time, limit int) ([]Topic, error) {
	out := []Topic{}
	err := s.db.For(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.name, lower(m.topic) AS t, m.kind, count(*), count(*) FILTER (WHERE NOT m.answered), (array_agg(m.question ORDER BY m.id DESC))[1]
			FROM support.messages m
			JOIN support.conversations c ON c.project_id = m.project_id AND c.id = m.conversation
			JOIN core.projects p ON p.id = m.project_id
			WHERE m.at >= $1 AND NOT c.test GROUP BY p.name, t, m.kind ORDER BY count(*) DESC, max(m.id) DESC LIMIT $2`, since, limit)
		if err != nil {
			return err
		}
		var t Topic
		_, err = pgx.ForEachRow(rows, []any{&t.Project, &t.Topic, &t.Kind, &t.Messages, &t.Unanswered, &t.Example}, func() error { out = append(out, t); return nil })
		return err
	})
	return out, err
}

type usage struct {
	Calls   int
	Dollars float64
}

func today() string { return time.Now().UTC().Format(time.DateOnly) }

// spent is what a project ("": all of them) used on a day.
func (s *store) spent(ctx context.Context, project, day string) (u usage, err error) {
	err = s.db.For(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT coalesce(sum(calls), 0), coalesce(sum(micros), 0) / 1e6 FROM support.spend WHERE day = $1::text::date`, day).Scan(&u.Calls, &u.Dollars)
	})
	return
}

func (s *store) spend(ctx context.Context, project string, micros float64) error {
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO support.spend AS s (project_id, day, calls, micros) VALUES ($1, $2::text::date, 1, $3)
			ON CONFLICT (project_id, day) DO UPDATE SET calls = s.calls + 1, micros = s.micros + excluded.micros`, tx.Project, today(), micros)
		return err
	})
}

func (s *store) counts(ctx context.Context, project string, since time.Time) (chats, messages, unanswered, contacts int, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE email <> '') FROM support.conversations WHERE project_id = $1 AND NOT test AND last_at >= $2`, tx.Project, since).
			Scan(&chats, &contacts); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE NOT m.answered) FROM support.messages m
			JOIN support.conversations c ON c.project_id = m.project_id AND c.id = m.conversation
			WHERE m.project_id = $1 AND NOT c.test AND m.at >= $2`, tx.Project, since).Scan(&messages, &unanswered)
	})
	return
}

func (s *store) deleteChat(ctx context.Context, c *Chat) error {
	return s.db.In(ctx, c.Project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM support.conversations WHERE project_id = $1 AND id = $2`, tx.Project, c.ID)
		return err
	})
}

func (s *store) purge(ctx context.Context, before time.Time) error {
	return s.db.Every(ctx, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM support.conversations WHERE last_at < $1`, before)
		return err
	})
}
