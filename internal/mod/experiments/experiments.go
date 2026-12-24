// Package experiments shows two or more versions of something side by side to
// see which does better. The app's code holds the versions and asks which one
// to show; the box shares visitors out, counts how many of each version's
// reached the goal, and gives a verdict once enough came. Then the winner stays
// in the code, the others are deleted, and what was learned is written down.
//
// Who gets what is worked out by the edge from the visitor itself
// (edge.ExperimentsHandler), so it needs no lookup and doesn't change while the
// database is down. The versions a visit got come with its page views
// (analytics); everything else is in the platform database.
package experiments

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
)

func init() { platform.Register(&Module{}) }

const (
	kvNS  = "experiments" // project -> []edge.Experiment: what the edge serves, readable while Postgres is down
	week  = 7 * 24 * time.Hour
	every = time.Hour

	signedUp = "outcome:signed_up"
	bought   = "outcome:bought"
)

// Version is one of the things tried.
type Version struct {
	Key  string `json:"key" doc:"What the app's code is told: a, b, c"`
	Name string `json:"name"`
	Look string `json:"look,omitempty" doc:"Opens the page with this version. Your own visits that way are not counted; ?tiffin-version=off ends it."`
	// While a round runs.
	Visitors int `json:"visitors" doc:"Visitors counted so far, or when the verdict was reached"`
	// With the verdict.
	Results []Result `json:"results,omitempty" doc:"With the verdict: how many reached the goal, the guard and each step"`
}

// Result is how far a version's visitors got.
type Result struct {
	Measure string   `json:"measure"`
	Kind    string   `json:"kind" enum:"goal,guard,step"`
	Reached int      `json:"reached"`
	Rate    float64  `json:"rate" doc:"Of the version's visitors, 0 to 1"`
	Change  *float64 `json:"change,omitempty" doc:"Against the first version: 0.2 is a fifth more"`
	Low     *float64 `json:"low,omitempty" doc:"The change is likely at least this"`
	High    *float64 `json:"high,omitempty" doc:"and at most this"`
}

// Estimate is what a round takes, from the last four weeks.
type Estimate struct {
	PerDay   float64 `json:"perDay" doc:"Visitors a day on the round's pages"`
	Rate     float64 `json:"rate" doc:"How many of them reach the goal today, 0 to 1"`
	Needed   int     `json:"needed" doc:"Visitors each version needs to find a change of the size asked for (lift)"`
	Weeks    int     `json:"weeks" doc:"How long that takes"`
	Possible bool    `json:"possible" doc:"It fits in 12 weeks; a round that doesn't can't be started"`
	Smallest float64 `json:"smallest,omitempty" doc:"The smallest change (lift) these pages can find within 12 weeks. 0: none"`
	Why      string  `json:"why" doc:"The same in a sentence"`
}

// Round is one try at an experiment's question.
type Round struct {
	Number    int        `json:"number"`
	State     string     `json:"state" enum:"draft,running,decided,closed" doc:"draft: everyone gets the first version. running: visitors are shared out. decided: everyone gets the winner while the code still has the others. closed: finished, with its lesson."`
	Change    string     `json:"change,omitempty" doc:"What is different this time, and why"`
	Versions  []*Version `json:"versions" doc:"The first is how the site was when it began"`
	Pages     []string   `json:"pages" doc:"Where it is seen; empty for every page"`
	Goal      string     `json:"goal"`
	Guard     string     `json:"guard,omitempty" doc:"What must not drop"`
	Steps     []string   `json:"steps"`
	Lift      float64    `json:"lift" doc:"The smallest change worth finding: 0.5 is half as many again"`
	CreatedAt time.Time  `json:"createdAt"`
	Estimate  *Estimate  `json:"estimate,omitempty" doc:"Drafts: what it takes now. Later: what was expected when it started."`
	Needed    int        `json:"needed,omitempty" doc:"Visitors each version needs"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndsAt    *time.Time `json:"endsAt,omitempty" doc:"The verdict comes by then, whatever came"`
	DecidedAt *time.Time `json:"decidedAt,omitempty"`
	CountedTo *time.Time `json:"countedTo,omitempty" doc:"The verdict counts visitors up to here: whole weeks, unless it ended early"`
	Verdict   string     `json:"verdict,omitempty" enum:"won,lost,none,broken,stopped" doc:"won: a new version did better. lost: the new ones did worse. none: no real difference. broken: the numbers can't be compared. stopped: ended by hand."`
	Winner    string     `json:"winner,omitempty" doc:"The version everyone gets since"`
	Why       string     `json:"why,omitempty" doc:"The verdict in numbers"`
	Lesson    string     `json:"lesson,omitempty"`
	ClosedAt  *time.Time `json:"closedAt,omitempty"`
	Reached   int        `json:"reached,omitempty" doc:"While it runs: visitors who reached the goal, all versions together. Which version leads is not told before the verdict, because early leads are mostly chance."`
	Mixed     int        `json:"mixed,omitempty" doc:"Visitors left out because they were given two versions: their address or cookie changed"`
	Releases  int        `json:"releases,omitempty" doc:"Releases that went live while it ran: other changes both versions had"`

	id               int64
	seed             string
	baseRate, perDay float64
	tally            [][]Count
}

// measures are what is counted: the goal, the guard ("" for none), the steps.
func (r *Round) measures() []string { return append([]string{r.Goal, r.Guard}, r.Steps...) }

// Experiment is a question about a site and every try at it.
type Experiment struct {
	Project   string    `json:"project"`
	Key       string    `json:"key" doc:"What the app's code calls it"`
	Question  string    `json:"question"`
	CreatedAt time.Time `json:"createdAt"`
	Rounds    []*Round  `json:"rounds" doc:"Latest first"`
	Next      string    `json:"next" doc:"What to do now"`
	Retry     string    `json:"retry,omitempty" doc:"Why an old answer may be worth asking for again"`
	id        int64
}

// Module implements experiments.
type Module struct {
	p     *platform.Platform
	store *store
	sites *edgelog.Sites
	now   func() time.Time
	mu    sync.Mutex // one change of what the edge serves at a time
}

func (*Module) Name() string { return "experiments" }
func (*Module) Order() int   { return 37 } // after analytics

func (m *Module) setup(p *platform.Platform, st *store) {
	m.p, m.store, m.now = p, st, time.Now
	m.sites = &edgelog.Sites{DB: p.DB, Domain: p.AppsDomain()}
}

// Start tells the edge what to serve and keeps an eye on what runs.
func (m *Module) Start(ctx context.Context, p *platform.Platform) error {
	m.setup(p, &store{platdb.Of()})
	edge.SetExperimentsSource(m.hosts)
	go m.upkeep(ctx)
	return nil
}

// ProjectDeleted forgets what the edge served; the rest goes with the project (platdb).
func (m *Module) ProjectDeleted(ctx context.Context, p *platform.Platform, project string) error {
	return p.DB.KVDelete(ctx, kvNS, project)
}

// hosts is what the edge asks for: every app host's experiments.
func (m *Module) hosts() map[string][]edge.Experiment {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	all, err := m.p.DB.KVList(ctx, kvNS)
	if err != nil {
		return nil
	}
	m.sites.Invalidate()
	out := map[string][]edge.Experiment{}
	for project, b := range all {
		var e []edge.Experiment
		if json.Unmarshal(b, &e) != nil {
			continue
		}
		for _, h := range m.sites.Hosts(ctx, project, "") {
			out[strings.ToLower(h)] = e
		}
	}
	return out
}

// sync writes down what the database says should be served, and tells the edge
// when that changed.
func (m *Module) sync(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	want, err := m.store.open(ctx)
	if err != nil {
		return err
	}
	have, err := m.p.DB.KVList(ctx, kvNS)
	if err != nil {
		return err
	}
	changed := false
	for project, e := range want {
		var was []edge.Experiment
		if b, ok := have[project]; ok && json.Unmarshal(b, &was) == nil && reflect.DeepEqual(was, e) {
			continue
		}
		b, err := json.Marshal(e)
		if err == nil {
			err = m.p.DB.KVPut(ctx, kvNS, project, b)
		}
		if err != nil {
			return err
		}
		changed = true
	}
	for project := range have {
		if want[project] == nil {
			if err := m.p.DB.KVDelete(ctx, kvNS, project); err != nil {
				return err
			}
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return m.p.RefreshRoutes(ctx)
}

func (m *Module) upkeep(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-m.store.db.Ready():
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := m.look(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, platform.ErrDatabaseStarting) {
			m.p.Log.Error("experiments", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// look decides every round that is due.
func (m *Module) look(ctx context.Context) error {
	all, err := m.store.open(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for project, open := range all {
		for _, o := range open {
			if o.Everyone != "" {
				continue
			}
			es, err := m.store.list(ctx, project, o.Key)
			if err == nil && len(es) == 1 {
				err = m.due(ctx, project, es[0].Rounds[0])
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, m.sync(ctx))...)
}

// due decides a running round when its time has come: at the end of a whole
// week, so that every weekday counts the same, once each version has the
// visitors it needs or the round has run its course. Before that only a version
// that does harm ends it.
func (m *Module) due(ctx context.Context, project string, r *Round) error {
	if r.State != "running" {
		return nil
	}
	now := m.now()
	if weeks := now.Sub(*r.StartedAt) / week; weeks >= 1 {
		to := r.StartedAt.Add(weeks * week)
		tally, _, err := m.store.count(ctx, project, r, *r.StartedAt, to)
		if err != nil {
			return err
		}
		enough := true
		for _, c := range column(tally, 0) {
			enough = enough && c.Visitors >= r.Needed
		}
		if enough || !to.Before(*r.EndsAt) {
			o := judge(r, tally)
			if !enough && o.verdict == "none" {
				o.why += " Fewer visitors came than it needed, so a smaller difference may have been missed."
			}
			_, err = m.store.decide(ctx, project, r, now, to, o, tally)
			return err
		}
	}
	tally, _, err := m.store.count(ctx, project, r, *r.StartedAt, now)
	if err != nil {
		return err
	}
	if o, bad := alarm(r, tally); bad {
		_, err = m.store.decide(ctx, project, r, now, now, o, tally)
	}
	return err
}

// estimate is what a round would take, from the last four weeks.
func (m *Module) estimate(ctx context.Context, project string, r *Round) (Estimate, error) {
	now := m.now()
	from := now.Add(-4 * week)
	first, err := m.store.since(ctx, project)
	if err != nil {
		return Estimate{}, err
	}
	if first == nil {
		return Estimate{Why: "No visits have been counted yet."}, nil
	}
	if first.After(from) {
		from = *first
	}
	tally, _, err := m.store.count(ctx, project, &Round{Pages: r.Pages, Goal: r.Goal, Steps: []string{}}, from, now)
	if err != nil {
		return Estimate{}, err
	}
	return plan(tally[0][0], math.Max(1, now.Sub(from).Hours()/24), r.Lift, len(r.Versions)), nil
}

func plan(c Count, days, lift float64, versions int) Estimate {
	e := Estimate{PerDay: math.Round(10*float64(c.Visitors)/days) / 10, Rate: c.rate()}
	most := e.PerDay * maxWeeks * 7 / float64(versions)
	switch {
	case c.Visitors == 0:
		e.Why = "Nobody has seen these pages in the last four weeks."
		return e
	case c.Reached == 0:
		e.Why = "None of the " + plural(c.Visitors, "visitor") + " of the last four weeks reached the goal, so there is nothing to compare with yet. Choose something more of them do."
		return e
	}
	e.Needed = needed(e.Rate, lift, versions-1)
	e.Smallest = smallest(e.Rate, most, versions-1)
	if e.Needed == 0 {
		e.Why = "The goal is reached too often already for a change that big. Look for a smaller one."
		return e
	}
	e.Weeks = int(math.Ceil(float64(e.Needed) * float64(versions) / e.PerDay / 7))
	e.Possible = e.Weeks <= maxWeeks
	now := percent(e.Rate) + " of about " + plural(int(math.Round(e.PerDay)), "visitor") + " a day reach the goal today. "
	switch {
	case e.Possible:
		e.Why = now + "Finding a change of " + signed(lift) + " takes about " + plural(e.Weeks, "week") + "."
	case e.Smallest > 0:
		e.Why = now + "Finding a change of " + signed(lift) + " would take " + plural(e.Weeks, "week") + "; in 12 weeks these pages can only show one of " + signed(e.Smallest) + " or more. Try something bolder, or choose a goal that more visitors reach."
	default:
		e.Why = now + "That is too few to compare anything within 12 weeks. Choose a goal that more visitors reach, or more pages."
	}
	return e
}
