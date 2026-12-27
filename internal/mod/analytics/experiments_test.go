package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

// The versions the edge gave a visit are kept with it, once, and journeys can
// be narrowed to one of them.
func TestExperimentVersions(t *testing.T) {
	m, p, owner, _ := filterFixture(t)
	pg, ok := m.store.(*pgStore)
	if !ok {
		t.Skip("experiments need the platform database")
	}
	ctx := context.Background()
	var round int64
	if err := pg.db.In(ctx, "shop", func(tx platdb.Tx) error {
		var exp int64
		if err := tx.QueryRow(ctx, `INSERT INTO experiments.experiments (project_id, key, question) VALUES ($1, 'price', 'Does it help?') RETURNING id`, tx.Project).Scan(&exp); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO experiments.rounds (project_id, experiment_id, number, state, goal, seed, started_at, ends_at, lift, pages, steps)
			VALUES ($1, $2, 1, 'running', 'page:/start', '\x00', now() - interval '1 day', now() + interval '20 days', 0.5, '{}', '{}') RETURNING id`, tx.Project, exp).Scan(&round); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO experiments.versions (project_id, round_id, key, place, name) VALUES ($1, $2, 'a', 0, 'Today'), ($1, $2, 'b', 1, 'Price')`, tx.Project, round)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if g := given("12:b,x:a,13:,14:c"); len(g) != 2 || g[0] != (Given{12, "b"}) || g[1] != (Given{14, "c"}) {
		t.Fatalf("read from the log: %+v", g)
	}
	now := time.Now().UTC().Add(-time.Hour)
	ev := func(visit int64, after time.Duration, kind, name string, g ...Given) Event {
		return Event{TS: now.Add(after), Project: "shop", App: "web", Kind: kind, Name: name, Path: "/", Session: visit, Visitor: visit, Given: g}
	}
	if err := m.store.Insert(ctx, []Event{
		ev(801, 0, "pageview", "pageview", Given{round, "b"}),
		ev(801, time.Minute, "pageview", "pageview", Given{round, "b"}),
		ev(801, 2*time.Minute, kindAuto, "$leave"),
		ev(802, 0, "pageview", "pageview", Given{round, "a"}, Given{round + 99, "a"}), // a round deleted since
		ev(802, time.Minute, kindAuto, "$leave"),
		ev(803, 0, "pageview", "pageview"),
		ev(803, time.Minute, kindAuto, "$leave"),
	}); err != nil {
		t.Fatal(err)
	}
	for version, want := range map[string]int64{"": 3, "&version=price:a": 1, "&version=price:b": 1, "&version=price:c": 0, "&version=other:a": 0} {
		var o struct {
			Totals struct {
				Sessions int64 `json:"sessions"`
			} `json:"totals"`
		}
		getJSON(t, p, owner, "/v1/analytics/overview?project=shop&period=24h"+version, &o)
		if o.Totals.Sessions != want {
			t.Errorf("%q: %d visits, want %d", version, o.Totals.Sessions, want)
		}
	}
}
