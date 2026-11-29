package hooks

// The Stripe reconciler. Stripe retries a webhook for days, but an event
// can still be missed (the box was down past the retries, the endpoint was
// disabled). Every 15 minutes, for each Stripe source with an API key, it
// lists the account's events since its cursor and takes the ones the inbox
// does not have, as if they had been sent. A key without the Events read
// permission makes it unavailable for that source (said once, in status
// and the log), never an error loop.

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"time"

	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// reconcileEvery is how often each Stripe source is reconciled.
const reconcileEvery = 15 * time.Minute

// reconOverlap is how far back past the last run each run looks again.
const reconOverlap = time.Hour

// Reconciler states.
const (
	ReconOK          = "ok"
	ReconUnavailable = "unavailable" // the key may not list events
	ReconError       = "error"       // the last run failed; the next one tries again
)

type reconState struct {
	State    string     `json:"state,omitempty"`
	Message  string     `json:"message,omitempty"`
	Cursor   int64      `json:"cursor,omitempty"` // unix seconds: list events created since
	LastRun  *time.Time `json:"lastRun,omitempty"`
	Inserted int        `json:"inserted,omitempty"` // events the last run took
}

// reconcileAll runs every Stripe source whose turn has come.
func (m *Module) reconcileAll(ctx context.Context) {
	srcs, err := m.sources(ctx)
	if err != nil {
		return
	}
	for _, s := range srcs {
		if s.Verify != manifest.VerifyStripe || len(s.st.Key) == 0 {
			continue
		}
		if r := s.st.Recon.LastRun; r != nil && m.now().Sub(*r) < reconcileEvery {
			continue
		}
		m.reconcile(ctx, s)
	}
}

// reconcile lists one source's events since its cursor and takes the
// missing ones.
func (m *Module) reconcile(ctx context.Context, s *source) reconState {
	start := m.now()
	key, ok := m.apiKey(s.st)
	if !ok {
		return s.st.Recon
	}
	cursor := s.st.Recon.Cursor
	if cursor == 0 {
		cursor = start.Add(-reconOverlap).Unix()
		if s.st.KeyAt != nil {
			cursor = s.st.KeyAt.Add(-reconOverlap).Unix()
		}
	}
	inserted := 0
	err := stripeapi.New(key).List(ctx, "/v1/events", url.Values{"created[gte]": {strconv.FormatInt(cursor, 10)}}, func(raw json.RawMessage) error {
		var ev struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.ID == "" {
			return nil
		}
		rec := &record{Source: s.Name, EventID: ev.ID, Provider: manifest.VerifyStripe, Type: ev.Type, ReceivedAt: m.now().UTC(),
			Origin: "reconcile", Headers: map[string]string{}, Body: raw}
		_, fresh, err := m.take(ctx, rec)
		if fresh {
			inserted++
		}
		return err
	})
	next := s.st.Recon
	now := m.now()
	next.LastRun = &now
	switch {
	case err == nil:
		next.State, next.Message, next.Cursor, next.Inserted = ReconOK, "", start.Add(-reconOverlap).Unix(), inserted
	case stripeapi.Denied(err):
		next.State, next.Message = ReconUnavailable, "the key may not list events (give it Events: Read): "+err.Error()
	default:
		next.State, next.Message = ReconError, err.Error()
	}
	if next.State != s.st.Recon.State {
		if next.State == ReconOK {
			m.p.Log.Info("hooks: Stripe reconciler", "source", s.Name, "state", next.State)
		} else {
			m.p.Log.Warn("hooks: Stripe reconciler", "source", s.Name, "state", next.State, "err", next.Message)
		}
	}
	_ = m.update(ctx, s.Name, func(st *sourceState) error {
		st.Recon = next
		return nil
	})
	return next
}
