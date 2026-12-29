package email

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/ids"
	"github.com/shiptiffin/tiffin/internal/mod/email/templates"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// localQueue is the default in-process queue: queued rows live in the state
// DB and the worker picks up due ones.
type localQueue struct{ m *Module }

func (q *localQueue) Enqueue(_ context.Context, _ string, at time.Time) {
	if d := time.Until(at); d > 0 {
		time.AfterFunc(d, q.m.kick)
		return
	}
	q.m.kick()
}

func (m *Module) kick() {
	m.state()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Module) enqueue(ctx context.Context, id string, at time.Time) {
	m.mu.Lock()
	q := m.queue
	m.mu.Unlock()
	if q == nil {
		q = &localQueue{m: m}
	}
	q.Enqueue(ctx, id, at)
}

// backoffFor is the wait before attempt n+1: 30s, 1m, 2m, ... capped at 1h.
func (m *Module) backoffFor(attempt int) time.Duration {
	if m.backoff != nil {
		return m.backoff(attempt)
	}
	d := 30 * time.Second << max(attempt-1, 0)
	if d > time.Hour || d <= 0 {
		d = time.Hour
	}
	return d
}

func (m *Module) worker(ctx context.Context, p *platform.Platform) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		m.mu.Lock()
		_, local := m.queue.(*localQueue)
		m.mu.Unlock()
		if local {
			due, letters := dueIDs(ctx, p.DB.SQL(), time.Now())
			moving := false
			for _, id := range due {
				if ctx.Err() != nil {
					return
				}
				_, err := m.deliverOne(ctx, p, id)
				if err != nil {
					p.Log.Warn("email: delivery attempt failed", "id", id, "err", err)
				}
				moving = moving || err == nil
			}
			if letters && moving { // the next few, unless something urgent came in
				m.kick()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.wake:
		}
	}
}

// dueIDs are the messages to try now. The mailroom's (letters) only go when
// nothing else waits, a few at a time: a sign-in link never stands behind an
// announcement.
func dueIDs(ctx context.Context, db *sql.DB, now time.Time) (out []string, letters bool) {
	for _, q := range []string{"source <> ? ORDER BY next_at LIMIT 50", "source = ? ORDER BY next_at LIMIT 5"} {
		rows, err := db.QueryContext(ctx, `SELECT id FROM email_messages WHERE status = ? AND next_at <= ? AND `+q, StatusQueued, ts(now), SourceMailroom)
		if err != nil {
			return nil, false
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				out = append(out, id)
			}
		}
		rows.Close()
		if len(out) > 0 {
			return out, letters
		}
		letters = true
	}
	return nil, false
}

// Deliver makes one relay attempt for a queued message and records the
// outcome. It returns when the next attempt is due (zero when the message
// is done: sent, failed for good, or not queued). Queue implementations
// call it for each job.
func Deliver(ctx context.Context, p *platform.Platform, id string) (time.Time, error) {
	return mod.deliverOne(ctx, p, id)
}

var errAllRefused = errors.New("the relay refused every recipient")

func (m *Module) deliverOne(ctx context.Context, p *platform.Platform, id string) (time.Time, error) {
	db := p.DB.SQL()
	rec, err := scanRecord(db.QueryRowContext(ctx, `SELECT `+cols+` FROM email_messages WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && rec.Status != StatusQueued) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	// Recipients suppressed since the message was accepted (a bounce or an
	// unsubscribe while it waited) are dropped before every attempt.
	if rec, err = m.dropSuppressed(ctx, p, rec); err != nil || rec == nil {
		return time.Time{}, err
	}
	attempt := rec.Attempts + 1
	if rec.Source == SourceMailroom {
		if next, on, err := m.gate(ctx, p, rec); !on {
			return next, err
		}
	}
	fail := func(cause error, permanent bool) (time.Time, error) {
		next := time.Now().Add(m.backoffFor(attempt))
		status := StatusQueued
		if permanent || attempt >= MaxAttempts {
			status, next = StatusFailed, time.Time{}
		}
		_, err := db.ExecContext(ctx, `UPDATE email_messages SET attempts = ?, status = ?, next_at = ?, last_error = ? WHERE id = ?`,
			attempt, status, ts(next), cause.Error(), id)
		if err != nil {
			return time.Time{}, err
		}
		if s, ok := m.summary(ctx, p, rec.Project, id); ok {
			_, h := m.state()
			h.publish(rec.Project, s)
		}
		if status == StatusQueued {
			m.enqueue(ctx, id, next)
		} else if rec.Source != SourceMailroom || !errors.As(cause, new(*unsureError)) { // the mailroom shows those
			m.reportFailed(ctx, p, rec.Project, cause.Error(), errors.Is(cause, errAllRefused))
		}
		return next, cause
	}
	relay, err := getRelay(ctx, p)
	if err != nil {
		return time.Time{}, err
	}
	if relay == nil {
		return fail(errors.New("no SMTP relay is configured any more; configure one (PUT /v1/email/relay) and it will be retried"), false)
	}
	raw, err := readRaw(p.DataRoot, rec.Project, id)
	if err != nil {
		return fail(fmt.Errorf("message file is gone: %w", err), true)
	}
	pw, err := relayPassword(ctx, p)
	if err != nil {
		return time.Time{}, err
	}
	// Mark the message so the provider's delivery events find it again.
	raw, headerID := markForRelay(raw, id, p.Domain, relay.provider())
	if err := track(ctx, db, id, rec.Project, relay.provider(), headerID); err != nil {
		return time.Time{}, err
	}
	if rec.Source == SourceMailroom {
		if err := markTrying(ctx, db, id); err != nil {
			return time.Time{}, err
		}
	}
	actx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	res, err := deliver(actx, relay, pw, p.Domain, rec.MailFrom, rec.Rcpt, raw)
	cancel()
	if err != nil {
		var maybe *unsureError
		return fail(err, !isTemporary(err) || rec.Source == SourceMailroom && errors.As(err, &maybe))
	}
	// Permanent per-recipient refusals are hard bounces: suppress them.
	var bounced []string
	for to, why := range res.Rejected {
		bounced = append(bounced, to)
		if err := addSuppression(ctx, db, rec.Project, Suppression{Address: to, Reason: "bounce", Detail: why}); err != nil {
			p.Log.Error("email: suppress a bounced address", "project", rec.Project, "id", id, "err", err)
		}
	}
	sort.Strings(bounced)
	if len(res.Accepted) == 0 {
		return fail(fmt.Errorf("%w (now suppressed): %s", errAllRefused, strings.Join(bounced, ", ")), true)
	}
	note := ""
	if len(bounced) > 0 {
		note = "refused by the relay and suppressed: " + strings.Join(bounced, ", ")
	}
	// An event can beat this update (a fast "delivered"): only a queued
	// message becomes sent.
	if _, err := db.ExecContext(ctx, `UPDATE email_messages SET attempts = ?, status = CASE status WHEN ? THEN ? ELSE status END, next_at = '', last_error = ?, sent_at = ?, rcpt = ? WHERE id = ?`,
		attempt, StatusQueued, StatusSent, note, ts(time.Now()), jsonList(res.Accepted), id); err != nil {
		return time.Time{}, err
	}
	if pid := providerIDFromReply(res.Reply); pid != "" {
		_, _ = db.ExecContext(ctx, `UPDATE email_tracking SET provider_id = ? WHERE id = ? AND provider_id = ''`, pid, id)
	}
	if s, ok := m.summary(ctx, p, rec.Project, id); ok {
		_, h := m.state()
		h.publish(rec.Project, s)
	}
	return time.Time{}, nil
}

// dropSuppressed takes recipients suppressed since a queued message was
// accepted off it. When none are left the message is done, as suppressed,
// and dropSuppressed returns nil.
func (m *Module) dropSuppressed(ctx context.Context, p *platform.Platform, rec *record) (*record, error) {
	db := p.DB.SQL()
	sup, err := suppressed(ctx, db, rec.Project, rec.Rcpt)
	if err != nil || len(sup) == 0 {
		return rec, err
	}
	var keep []string
	for _, r := range rec.Rcpt {
		if sup[normAddr(r)] {
			rec.Suppressed = append(rec.Suppressed, r)
		} else {
			keep = append(keep, r)
		}
	}
	rec.Rcpt = keep
	done := len(keep) == 0
	q := `UPDATE email_messages SET rcpt = ?, suppressed = ? WHERE id = ? AND status = ?`
	args := []any{jsonList(keep), jsonList(rec.Suppressed), rec.ID, StatusQueued}
	if done {
		q = `UPDATE email_messages SET rcpt = ?, suppressed = ?, delivery = ?, status = ?, reason = ?, next_at = '' WHERE id = ? AND status = ?`
		args = []any{jsonList(keep), jsonList(rec.Suppressed), DeliverySuppressed, StatusSuppressed,
			"every recipient was put on the suppression list before it could be sent; nothing was sent", rec.ID, StatusQueued}
	}
	if _, err := db.ExecContext(ctx, q, args...); err != nil {
		return nil, err
	}
	if !done {
		return rec, nil
	}
	_ = os.Remove(rawPath(p.DataRoot, rec.Project, rec.ID))
	if s, ok := m.summary(ctx, p, rec.Project, rec.ID); ok {
		_, h := m.state()
		h.publish(rec.Project, s)
	}
	return nil, nil
}

func (m *Module) summary(ctx context.Context, p *platform.Platform, project, id string) (Summary, bool) {
	r, err := getRecord(ctx, p.DB.SQL(), project, id)
	if err != nil {
		return Summary{}, false
	}
	return r.Summary, true
}

// testRelay sends one test message through the configured relay now.
func testRelay(ctx context.Context, p *platform.Platform, to, from string) (*sendResult, error) {
	r, err := getRelay(ctx, p)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("no SMTP relay is configured")
	}
	pw, err := relayPassword(ctx, p)
	if err != nil {
		return nil, err
	}
	if from == "" {
		from = defaultBoxFrom(p)
	}
	relay := r.Host
	if pr := PresetByID(r.provider()); pr != nil && pr.ID != ProviderOther {
		relay = pr.Name
	}
	now := time.Now()
	e, err := templates.RelayTest(templates.RelayTestData{Brand: templates.Brand(p.Domain), Host: templates.Host(p.PublicURL, "dashboard."+p.Domain),
		MarkURL: templates.MarkURL(p.PublicURL), Relay: relay, From: from, When: templates.When(now)})
	if err != nil {
		return nil, err
	}
	raw, envFrom, rcpt, err := compose(Message{To: []string{to}, Subject: e.Subject, Text: e.Text, HTML: e.HTML, Headers: boxHeaders(r.provider())},
		from, ids.New("msg"), p.Domain, now)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return deliver(ctx, r, pw, p.Domain, envFrom, rcpt, raw)
}
