package experiments

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

// store keeps experiments in the platform database, schema experiments
// (internal/mod/platdb/sql/008_experiments.sql).
type store struct{ db *platdb.DB }

const roundColumns = `r.id, r.number, r.state, r.change, r.pages, r.goal, r.guard, r.steps, r.lift, r.created_at, coalesce(r.base_rate, 0), coalesce(r.per_day, 0), coalesce(r.needed, 0),
	r.started_at, r.ends_at, r.decided_at, r.counted_to, coalesce(r.verdict, ''), r.winner, r.why, r.lesson, r.closed_at, encode(r.seed, 'hex')`

func scanRound(row pgx.CollectableRow, more ...any) (*Round, error) {
	r := &Round{}
	err := row.Scan(append(more, &r.id, &r.Number, &r.State, &r.Change, &r.Pages, &r.Goal, &r.Guard, &r.Steps, &r.Lift, &r.CreatedAt, &r.baseRate, &r.perDay, &r.Needed,
		&r.StartedAt, &r.EndsAt, &r.DecidedAt, &r.CountedTo, &r.Verdict, &r.Winner, &r.Why, &r.Lesson, &r.ClosedAt, &r.seed)...)
	r.CreatedAt = r.CreatedAt.UTC()
	for _, t := range []**time.Time{&r.StartedAt, &r.EndsAt, &r.DecidedAt, &r.CountedTo, &r.ClosedAt} {
		if *t != nil {
			u := (*t).UTC()
			*t = &u
		}
	}
	return r, err
}

// list is a project's experiments, the latest first, each with its rounds, the
// latest first. key "" is all of them.
func (s *store) list(ctx context.Context, project, key string) ([]*Experiment, error) {
	out := []*Experiment{}
	err := s.db.In(ctx, project, func(tx platdb.Tx) error {
		out = out[:0]
		rows, err := tx.Query(ctx, `SELECT id, key, question, created_at FROM experiments.experiments WHERE project_id = $1 AND ($2 = '' OR key = $2) ORDER BY id DESC`, tx.Project, key)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*Experiment, error) {
			e := &Experiment{Project: project, Rounds: []*Round{}}
			err := row.Scan(&e.id, &e.Key, &e.Question, &e.CreatedAt)
			e.CreatedAt = e.CreatedAt.UTC()
			return e, err
		}); err != nil {
			return err
		}
		by := map[int64]*Experiment{}
		for _, e := range out {
			by[e.id] = e
		}
		rows, err = tx.Query(ctx, `SELECT r.experiment_id, `+roundColumns+` FROM experiments.rounds r JOIN experiments.experiments e ON e.project_id = r.project_id AND e.id = r.experiment_id
			WHERE r.project_id = $1 AND ($2 = '' OR e.key = $2) ORDER BY r.number DESC`, tx.Project, key)
		if err != nil {
			return err
		}
		rounds := map[int64]*Round{}
		if _, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (int, error) {
			var of int64
			r, err := scanRound(row, &of)
			if err == nil {
				by[of].Rounds, rounds[r.id] = append(by[of].Rounds, r), r
			}
			return 0, err
		}); err != nil {
			return err
		}
		return fill(ctx, tx, rounds)
	})
	return out, err
}

// fill adds the versions of rounds, and what the verdicts rest on.
func fill(ctx context.Context, tx platdb.Tx, rounds map[int64]*Round) error {
	rows, err := tx.Query(ctx, `SELECT round_id, key, name FROM experiments.versions WHERE project_id = $1 ORDER BY round_id, place`, tx.Project)
	if err != nil {
		return err
	}
	var id int64
	var v Version
	if _, err = pgx.ForEachRow(rows, []any{&id, &v.Key, &v.Name}, func() error {
		if r := rounds[id]; r != nil {
			r.Versions = append(r.Versions, &Version{Key: v.Key, Name: v.Name})
		}
		return nil
	}); err != nil {
		return err
	}
	rows, err = tx.Query(ctx, `SELECT x.round_id, v.place, x.place, x.visitors, x.reached FROM experiments.results x
		JOIN experiments.versions v ON v.project_id = x.project_id AND v.round_id = x.round_id AND v.key = x.version WHERE x.project_id = $1 ORDER BY 1, 2, 3`, tx.Project)
	if err != nil {
		return err
	}
	var version, measure int
	var c Count
	_, err = pgx.ForEachRow(rows, []any{&id, &version, &measure, &c.Visitors, &c.Reached}, func() error {
		r := rounds[id]
		if r == nil {
			return nil
		}
		if r.tally == nil {
			r.tally = blank(r)
		}
		if version < len(r.tally) && measure < len(r.tally[version]) {
			r.tally[version][measure] = c
		}
		return nil
	})
	return err
}

func blank(r *Round) [][]Count {
	out := make([][]Count, len(r.Versions))
	for i := range out {
		out[i] = make([]Count, 2+len(r.Steps))
	}
	return out
}

var errOpen = errors.New("the experiment has a round that is not finished")

// draft writes a new round, or the draft there is over again.
func (s *store) draft(ctx context.Context, project, key, question string, r *Round, seed []byte) error {
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO experiments.experiments (project_id, key, question) VALUES ($1, $2, $3)
			ON CONFLICT (project_id, key) DO UPDATE SET question = excluded.question RETURNING id`, tx.Project, key, platdb.Text(question)).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM experiments.rounds WHERE project_id = $1 AND experiment_id = $2 AND state = 'draft'`, tx.Project, id); err != nil {
			return err
		}
		var open bool
		var number int
		if err := tx.QueryRow(ctx, `SELECT coalesce(bool_or(state <> 'closed'), false), coalesce(max(number), 0) FROM experiments.rounds WHERE project_id = $1 AND experiment_id = $2`,
			tx.Project, id).Scan(&open, &number); err != nil {
			return err
		}
		if open {
			return errOpen
		}
		if err := tx.QueryRow(ctx, `INSERT INTO experiments.rounds (project_id, experiment_id, number, change, pages, goal, guard, steps, lift, seed)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`, tx.Project, id, number+1, platdb.Text(r.Change), r.Pages, r.Goal, r.Guard, r.Steps, r.Lift, seed).Scan(&r.id); err != nil {
			return err
		}
		for i, v := range r.Versions {
			if _, err := tx.Exec(ctx, `INSERT INTO experiments.versions (project_id, round_id, key, place, name) VALUES ($1, $2, $3, $4, $5)`, tx.Project, r.id, v.Key, i, platdb.Text(v.Name)); err != nil {
				return err
			}
		}
		return nil
	})
}

// start shares visitors out from now on.
func (s *store) start(ctx context.Context, project string, r *Round, at time.Time, e Estimate) (bool, error) {
	weeks := min(max(e.Weeks+1, (3*e.Weeks+1)/2), maxWeeks)
	return s.move(ctx, project, `UPDATE experiments.rounds SET state = 'running', started_at = $3, ends_at = $4, base_rate = $5, per_day = $6, needed = $7
		WHERE project_id = $1 AND id = $2 AND state = 'draft'`, r.id, platdb.MS(at), platdb.MS(at.Add(time.Duration(weeks)*week)), e.Rate, e.PerDay, e.Needed)
}

// decide writes a round's verdict, once.
func (s *store) decide(ctx context.Context, project string, r *Round, at, to time.Time, o outcome, tally [][]Count) (done bool, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE experiments.rounds SET state = 'decided', decided_at = $3, counted_to = $4, verdict = $5, winner = $6, why = $7
			WHERE project_id = $1 AND id = $2 AND state = 'running'`, tx.Project, r.id, platdb.MS(at), platdb.MS(to), o.verdict, o.winner, platdb.Text(o.why))
		if done = err == nil && tag.RowsAffected() == 1; !done {
			return err
		}
		for i, v := range r.Versions {
			for m, name := range r.measures() {
				if name == "" {
					continue
				}
				if _, err := tx.Exec(ctx, `INSERT INTO experiments.results (project_id, round_id, version, place, measure, visitors, reached) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
					tx.Project, r.id, v.Key, m, name, tally[i][m].Visitors, tally[i][m].Reached); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return done, err
}

func (s *store) finish(ctx context.Context, project string, r *Round, lesson string) (bool, error) {
	return s.move(ctx, project, `UPDATE experiments.rounds SET state = 'closed', closed_at = now(), lesson = $3 WHERE project_id = $1 AND id = $2 AND state = 'decided'`, r.id, platdb.Text(lesson))
}

func (s *store) move(ctx context.Context, project, q string, args ...any) (done bool, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, q, append([]any{tx.Project}, args...)...)
		done = err == nil && tag.RowsAffected() == 1
		return err
	})
	return done, err
}

func (s *store) delete(ctx context.Context, project, key string) (bool, error) {
	return s.move(ctx, project, `DELETE FROM experiments.experiments WHERE project_id = $1 AND key = $2`, key)
}

// open is what the edge has to know: every project's rounds that still have
// code in the app.
func (s *store) open(ctx context.Context) (map[string][]edge.Experiment, error) {
	out := map[string][]edge.Experiment{}
	err := s.db.Every(ctx, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.name, e.key, r.id, encode(r.seed, 'hex'), r.state, r.winner,
			(SELECT array_agg(v.key ORDER BY v.place) FROM experiments.versions v WHERE v.project_id = r.project_id AND v.round_id = r.id)
			FROM experiments.rounds r JOIN experiments.experiments e ON e.project_id = r.project_id AND e.id = r.experiment_id JOIN core.projects p ON p.id = r.project_id
			WHERE r.state <> 'closed' ORDER BY p.name, e.id`)
		if err != nil {
			return err
		}
		var project, state, winner string
		var e edge.Experiment
		_, err = pgx.ForEachRow(rows, []any{&project, &e.Key, &e.Round, &e.Seed, &state, &winner, &e.Versions}, func() error {
			x := e
			x.Versions = append([]string(nil), e.Versions...)
			switch state {
			case "draft":
				x.Everyone = x.Versions[0]
			case "decided":
				x.Everyone = winner
			}
			out[project] = append(out[project], x)
			return nil
		})
		return err
	})
	return out, err
}

// ---- counting ----

type args []any

func (a *args) add(v any) string { *a = append(*a, v); return fmt.Sprintf("$%d", len(*a)) }

// onPages matches the page views of a round's pages.
func onPages(a *args, pages []string) string {
	if len(pages) == 0 {
		return "true"
	}
	var out []string
	for _, p := range pages {
		if dir, ok := strings.CutSuffix(p, "/*"); ok {
			out = append(out, "e.path = "+a.add(dir)+" OR starts_with(e.path, "+a.add(dir+"/")+")")
		} else {
			out = append(out, "e.path = "+a.add(p))
		}
	}
	return "(" + strings.Join(out, " OR ") + ")"
}

// count tallies the visitors who saw a round's pages from..to, by version, and
// how many reached each measure afterwards. A visitor is a remembered person
// with all their visits, or else one visit. With r.id 0 it counts everybody,
// as one version: how things are before the round. both is how many were given
// two versions and are left out: people whose address or cookie changed.
func (s *store) count(ctx context.Context, project string, r *Round, from, to time.Time) (tally [][]Count, both int, err error) {
	tally = blank(r)
	place := map[string]int{}
	for i, v := range r.Versions {
		place[v.Key] = i
	}
	if r.id == 0 {
		tally, place = blank(&Round{Versions: make([]*Version, 1), Steps: r.Steps}), map[string]int{"": 0}
	}
	// Every step looks visits up by their id, one at a time: the planner can't
	// guess how many a step leaves, and a join it takes for a tiny one takes
	// minutes on a busy site.
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		var talks bool // the project's pages have the script, so whoever says nothing is a scraper
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM analytics.events WHERE project_id = $1 AND kind = 'auto' AND at >= $2 AND at < $3)`, tx.Project, from, to).Scan(&talks); err != nil {
			return err
		}
		a := args{tx.Project, from, to}
		given := `SELECT v.id AS visit_id, '' AS version, 1 AS n FROM analytics.visits v WHERE v.project_id = $1 AND v.started_at >= $2::timestamptz - interval '1 day' AND v.started_at < $3`
		if r.id != 0 {
			given = `SELECT visit_id, min(version) AS version, count(*) AS n FROM experiments.assignments WHERE project_id = $1 AND round_id = ` + a.add(r.id) + ` GROUP BY visit_id`
		}
		q := `WITH given AS (` + given + `),
			shown AS (SELECT g.visit_id, g.version, g.n, f.at,
				(SELECT min(p.person_id) FROM analytics.visit_people p WHERE p.project_id = $1 AND p.visit_id = g.visit_id) AS person
				FROM given g CROSS JOIN LATERAL (SELECT min(e.at) AS at FROM (SELECT e.at FROM analytics.events e WHERE e.project_id = $1 AND e.visit_id = g.visit_id
					AND e.kind = 'pageview' AND e.at >= $2 AND e.at < $3 AND ` + onPages(&a, r.Pages) + ` OFFSET 0) e) f WHERE f.at IS NOT NULL),
			real AS (SELECT * FROM shown s`
		if talks {
			q += ` WHERE (SELECT true FROM analytics.visits v JOIN analytics.events e ON e.project_id = $1 AND e.visit_id = v.id
				WHERE v.project_id = $1 AND v.id = s.visit_id AND (e.kind = 'auto' OR e.kind = 'event' AND e.at >= v.started_at + interval '3 seconds') LIMIT 1)`
		}
		q += `),
			who AS (SELECT row_number() OVER () AS who, person, CASE WHEN person IS NULL THEN visit_id END AS visit, min(version) AS version,
				max(n) > 1 OR min(version) <> max(version) AS mixed, min(at) AS at FROM real GROUP BY person, CASE WHEN person IS NULL THEN visit_id END),
			sat AS (SELECT w.who, w.version, w.mixed, w.at, w.visit FROM who w WHERE w.visit IS NOT NULL
				UNION ALL SELECT w.who, w.version, w.mixed, w.at, p.visit_id FROM who w JOIN analytics.visit_people p ON p.project_id = $1 AND p.person_id = w.person)`
		var hits, reached []string
		measures := r.measures()
		for i, m := range measures {
			from := ""
			switch {
			case m == "":
				reached = append(reached, "0")
				continue
			case m == signedUp:
				from = `people.touches t JOIN people.signups x ON x.project_id = $1 AND x.touch_id = t.id WHERE t.project_id = $1 AND t.visit_id = sat.visit`
			case m == bought:
				from = `people.touches t JOIN LATERAL (
					SELECT p.at FROM sales.payments p WHERE p.project_id = $1 AND p.last_touch_id = t.id AND p.kind = 'payment'
					UNION ALL SELECT p.at FROM sales.checkouts c JOIN sales.payments p ON p.project_id = $1 AND p.checkout = c.external_id AND p.kind = 'payment'
						WHERE c.project_id = $1 AND c.touch_id = t.id) x ON true WHERE t.project_id = $1 AND t.visit_id = sat.visit`
			case strings.HasPrefix(m, "page:"):
				from = `analytics.events x WHERE x.project_id = $1 AND x.visit_id = sat.visit AND x.kind = 'pageview' AND x.path = ` + a.add(strings.TrimPrefix(m, "page:"))
			default:
				from = `analytics.events x WHERE x.project_id = $1 AND x.visit_id = sat.visit AND x.kind = 'event' AND x.name = ` + a.add(m)
			}
			hits = append(hits, fmt.Sprintf(`, bool_or((SELECT true FROM %s AND x.at >= sat.at AND x.at < $3 LIMIT 1)) AS h%d`, from, i))
			reached = append(reached, fmt.Sprintf(`count(*) FILTER (WHERE NOT g.mixed AND g.h%d)`, i))
		}
		q += `
			SELECT g.version, count(*) FILTER (WHERE NOT g.mixed), count(*) FILTER (WHERE g.mixed), ` + strings.Join(reached, `, `) + `
			FROM (SELECT who, version, mixed` + strings.Join(hits, ``) + ` FROM sat GROUP BY who, version, mixed) g GROUP BY g.version`
		rows, err := tx.Query(ctx, q, a...)
		if err != nil {
			return err
		}
		both = 0
		var version string
		var visitors, mixed int
		got := make([]int, len(measures))
		into := []any{&version, &visitors, &mixed}
		for i := range got {
			into = append(into, &got[i])
		}
		_, err = pgx.ForEachRow(rows, into, func() error {
			both += mixed
			if i, ok := place[version]; ok {
				for m := range got {
					tally[i][m] = Count{visitors, got[m]}
				}
			}
			return nil
		})
		return err
	})
	return tally, both, err
}

// since is when a project's visits begin.
func (s *store) since(ctx context.Context, project string) (at *time.Time, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT min(started_at) FROM analytics.visits WHERE project_id = $1`, tx.Project).Scan(&at)
	})
	return at, err
}

// releases counts what else went live during a round.
func (s *store) releases(ctx context.Context, project string, from, to time.Time) (n int, err error) {
	err = s.db.In(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.releases WHERE project_id = $1 AND live_at > $2 AND live_at < $3`, tx.Project, from, to).Scan(&n)
	})
	return n, err
}
