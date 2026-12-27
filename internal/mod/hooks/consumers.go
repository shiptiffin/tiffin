package hooks

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/platform"
)

// The box's own modules read events too: sales come from Stripe's. The inbox
// keeps how far each of them is with every event, apart from the app's
// delivery, so neither waits for the other and nothing is lost while a
// consumer's database is down.

type consumer struct {
	name string
	fn   func(context.Context, Event) error
}

var (
	consumersMu sync.Mutex
	consumers   []consumer
)

// Subscribe has fn called with every event routed to a project, from any
// source, and again on replay or after a failure (so fn must be idempotent:
// an event's ID and EventID stay the same). Events come one at a time, oldest
// first. Call from init.
//
// fn answers Skip for an event that is not for it, GiveUp for a failure that
// trying again can't mend. Any other error has it tried again, at most
// maxRouteTrys times; platform.ErrDatabaseStarting never counts as a try.
func Subscribe(name string, fn func(context.Context, Event) error) {
	consumersMu.Lock()
	defer consumersMu.Unlock()
	consumers = append(consumers, consumer{name, fn})
}

// Skip: the event is not for this consumer.
//
//lint:ignore ST1012 it is an answer, not a failure
var Skip = errors.New("not for this consumer")

type giveUp struct{ error }

func (g giveUp) Unwrap() error { return g.error }

// GiveUp marks an error that trying again can't mend.
func GiveUp(err error) error { return giveUp{err} }

// States of an event with a consumer.
const (
	takeWaiting = "waiting"
	takeDone    = "done"
	takeFailed  = "failed"
)

func consumersNow() []consumer {
	consumersMu.Lock()
	defer consumersMu.Unlock()
	return append([]consumer(nil), consumers...)
}

// hand puts an event up for every consumer (again, on a replay).
func (m *Module) hand(ctx context.Context, rec *record) error {
	for _, c := range consumersNow() {
		if err := m.st.hand(ctx, rec, c.name); err != nil {
			return err
		}
	}
	if m.inline {
		m.takeAll(ctx)
		return nil
	}
	select {
	case m.taking <- struct{}{}:
	default:
	}
	return nil
}

func (m *Module) takeLoop(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		m.takeAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-m.taking:
		case <-tick.C:
		}
	}
}

// takeAll gives the consumers the events whose turn has come.
func (m *Module) takeAll(ctx context.Context) {
	for _, c := range consumersNow() {
		for ctx.Err() == nil {
			evs, err := m.st.toTake(ctx, c.name, m.now(), 50)
			if err != nil {
				m.p.Log.Error("hooks: events to take", "consumer", c.name, "err", err)
			}
			if len(evs) == 0 || !m.takeSome(ctx, c, evs) {
				break
			}
		}
	}
}

// takeSome works evs; false when the consumer's database is away, so the
// rest wait too.
func (m *Module) takeSome(ctx context.Context, c consumer, evs []waiting) bool {
	for _, w := range evs {
		ectx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		rec, err := m.st.get(ectx, w.event)
		if err == nil {
			rec.Project = w.project // the event's own row may not have it yet: process saves it last
			err = c.fn(ectx, rec.event())
		}
		cancel()
		if ctx.Err() != nil {
			return false // stopping: it is still up when the box starts
		}
		state, tries, text, next := takeDone, w.tries+1, "", time.Time{}
		var g giveUp
		switch {
		case err == nil:
		case errors.Is(err, Skip), errors.Is(err, errNoEvent):
			state = ""
		case errors.Is(err, platform.ErrDatabaseStarting):
			return false
		case errors.As(err, &g), tries >= maxRouteTrys:
			state, text = takeFailed, err.Error()
			m.p.Log.Error("hooks: consumer", "consumer", c.name, "project", rec.Project, "event", PublicID(rec.ID), "type", rec.Type, "err", err)
			m.p.Report(ctx, platform.Problem{Project: rec.Project, Source: "webhook", Group: rec.Source, Where: rec.Type,
				Title: "A webhook from " + rec.Source + " could not be read by " + c.name, Detail: text})
		default:
			state, text, next = takeWaiting, err.Error(), m.now().Add(backoff(tries))
		}
		if err := m.st.took(ctx, w.event, c.name, state, tries, text, next); err != nil {
			m.p.Log.Error("hooks: save a consumer's progress", "consumer", c.name, "event", PublicID(w.event), "err", err)
			return false
		}
	}
	return true
}

// Progress is how far a consumer is with a project's events of the last 30
// days (the inbox keeps no more).
type Progress struct {
	Received, Waiting, Failed int64
	Last                      time.Time
}

// ProgressOf reads a consumer's progress on a project's events.
func ProgressOf(ctx context.Context, consumer, project string) (Progress, error) {
	if mod.st == nil {
		return Progress{}, nil
	}
	return mod.st.progress(ctx, consumer, project)
}

// Again puts a stored event up for one consumer, by the sender's event id.
// One the inbox no longer has is left out: nothing can be read from it.
func Again(ctx context.Context, consumer, project, eventID string) error {
	if mod.st == nil {
		return errors.New("the webhook inbox is not open")
	}
	recs, err := mod.st.query(ctx, `SELECT `+cols+` FROM events WHERE event_id = ? AND project = ?`, eventID, project)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if err := mod.st.hand(ctx, r, consumer); err != nil {
			return err
		}
	}
	return nil
}

type waiting struct {
	event   int64
	project string
	tries   int
}

func (s *store) hand(ctx context.Context, r *record, consumer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO taken (event, consumer, project, received_at, state) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(event, consumer) DO UPDATE SET project = excluded.project, state = excluded.state, tries = 0, error = '', next_try = 0`,
		r.ID, consumer, r.Project, r.ReceivedAt.UnixMilli(), takeWaiting)
	return err
}

func (s *store) toTake(ctx context.Context, consumer string, now time.Time, limit int) ([]waiting, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT event, project, tries FROM taken WHERE state = ? AND next_try <= ? AND consumer = ? ORDER BY event LIMIT ?`,
		takeWaiting, now.UnixMilli(), consumer, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []waiting
	for rows.Next() {
		var w waiting
		if err := rows.Scan(&w.event, &w.project, &w.tries); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// took saves how a consumer did; state "" forgets the event for it.
func (s *store) took(ctx context.Context, event int64, consumer, state string, tries int, errText string, next time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM taken WHERE event = ? AND consumer = ?`, event, consumer)
		return err
	}
	var at int64
	if !next.IsZero() {
		at = next.UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE taken SET state = ?, tries = ?, error = ?, next_try = ? WHERE event = ? AND consumer = ?`, state, tries, errText, at, event, consumer)
	return err
}

func (s *store) progress(ctx context.Context, consumer, project string) (Progress, error) {
	var p Progress
	var last sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(state = ?), 0), coalesce(sum(state = ?), 0), max(received_at) FROM taken WHERE consumer = ? AND project = ?`,
		takeWaiting, takeFailed, consumer, project).Scan(&p.Received, &p.Waiting, &p.Failed, &last)
	if last.Valid {
		p.Last = time.UnixMilli(last.Int64).UTC()
	}
	return p, err
}
