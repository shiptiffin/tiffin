package desk

import (
	"context"
	"encoding/json"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

// The conversations of before v0.43, from desk/desk.db.
func init() {
	platdb.RegisterMove(platdb.Move{Name: "support", File: "desk/desk.db", Copy: moveIn,
		Tables: []string{"support.conversations", "support.messages", "support.replies", "support.knowledge", "support.spend"}})
}

func moveIn(ctx context.Context, m *platdb.Mover) error {
	type scan = func(...any) error
	ms := func(n int64) time.Time { return time.UnixMilli(n).UTC() }
	T := platdb.Text
	if err := m.Copy(ctx, "support.conversations", []string{"project_id", "id", "app", "host", "page", "started_at", "last_at", "email", "test", "waiting", "visit"},
		`SELECT project, id, app, host, page, started, last, email, test, waiting, visit FROM chats`, func(scan scan) ([]any, error) {
			var pr, id, app, host, page, email, visit string
			var start, last int64
			var test, waiting bool
			err := scan(&pr, &id, &app, &host, &page, &start, &last, &email, &test, &waiting, &visit)
			uid, ok := m.ID(pr)
			if err != nil || !ok {
				return nil, err
			}
			return []any{uid, id, app, T(host), T(page), ms(start), ms(last), T(email), test, waiting, visit}, nil
		}); err != nil {
		return err
	}
	// Their order is kept, not their ids: new ones count on from these.
	if err := m.Copy(ctx, "support.messages", []string{"project_id", "conversation", "at", "page", "question", "reply", "answered", "kind", "topic"},
		`SELECT project, chat, at, page, question, reply, answered, kind, topic FROM messages ORDER BY id`, func(scan scan) ([]any, error) {
			var pr, chat, page, question, reply, kind, topic string
			var at int64
			var answered bool
			err := scan(&pr, &chat, &at, &page, &question, &reply, &answered, &kind, &topic)
			uid, ok := m.ID(pr)
			if err != nil || !ok {
				return nil, err
			}
			return []any{uid, chat, ms(at), T(page), T(question), T(reply), answered, kind, T(topic)}, nil
		}); err != nil {
		return err
	}
	if err := m.Copy(ctx, "support.replies", []string{"project_id", "conversation", "at", "author", "recipient", "subject", "body", "message"},
		`SELECT project, chat, at, author, recipient, subject, body, message FROM replies ORDER BY id`, func(scan scan) ([]any, error) {
			var pr, chat, author, to, subject, body, message string
			var at int64
			err := scan(&pr, &chat, &at, &author, &to, &subject, &body, &message)
			uid, ok := m.ID(pr)
			if err != nil || !ok {
				return nil, err
			}
			return []any{uid, chat, ms(at), T(author), T(to), T(subject), T(body), message}, nil
		}); err != nil {
		return err
	}
	if err := m.Copy(ctx, "support.knowledge", []string{"project_id", "at", "title", "pages", "body"},
		`SELECT project, at, title, pages, body FROM knowledge`, func(scan scan) ([]any, error) {
			var pr, title, raw, body string
			var at int64
			err := scan(&pr, &at, &title, &raw, &body)
			uid, ok := m.ID(pr)
			if err != nil || !ok {
				return nil, err
			}
			pages := []string{}
			if err := json.Unmarshal([]byte(T(raw)), &pages); err != nil {
				return nil, err
			}
			return []any{uid, ms(at), T(title), pages, T(body)}, nil
		}); err != nil {
		return err
	}
	return m.Copy(ctx, "support.spend", []string{"project_id", "day", "calls", "micros"},
		`SELECT project, day, calls, micros FROM spend`, func(scan scan) ([]any, error) {
			var pr, day string
			var calls int
			var micros float64
			err := scan(&pr, &day, &calls, &micros)
			uid, ok := m.ID(pr)
			if err != nil || !ok {
				return nil, err
			}
			d, err := time.Parse(time.DateOnly, day)
			return []any{uid, d, calls, micros}, err
		})
}
