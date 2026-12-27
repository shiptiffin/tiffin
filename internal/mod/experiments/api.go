package experiments

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func plural(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// Draft is a new round.
type Draft struct {
	Key      string   `json:"key" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"What the app's code calls the experiment, such as pricing-headline. A key used before gets a new round; earlier ones stay as they are."`
	Question string   `json:"question" minLength:"5" maxLength:"200" doc:"What you want to know, in one sentence"`
	Change   string   `json:"change,omitempty" maxLength:"1000" doc:"What the new versions do differently and why it could help; for a new round, what is different from last time"`
	Versions []string `json:"versions" minItems:"2" maxItems:"5" doc:"What each version is, in a few words. The first is how the site is today. The code gets them as a, b, c."`
	Pages    []string `json:"pages,omitempty" maxItems:"20" doc:"Where it is seen: /pricing, or /guides/* for everything below. Only visitors who saw one of these count. Default: every page."`
	Goal     string   `json:"goal" maxLength:"120" doc:"What should happen more: page:/path, an event's name, outcome:signed_up or outcome:bought. The nearer it is to the change, the sooner there is an answer."`
	Guard    string   `json:"guard,omitempty" maxLength:"120" doc:"What must not drop, written like goal. A version that wins the goal and loses this is not a winner."`
	Steps    []string `json:"steps,omitempty" maxItems:"8" doc:"What lies between, written like goal, to see where the versions differ"`
	Lift     float64  `json:"lift,omitempty" minimum:"0.05" maximum:"10" default:"0.5" doc:"The smallest change worth finding: 0.5 is half as many again. Smaller ones need far more visitors."`
}

func invalid(format string, a ...any) error {
	return api.NewProblem(422, "validation", fmt.Sprintf(format, a...))
}

func measure(name, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == signedUp || v == bought {
		return v, nil
	}
	if strings.HasPrefix(v, "outcome:") {
		return "", invalid("%s: outcome is signed_up or bought", name)
	}
	if err := manifest.ValidateFunnelStep(v); err != nil {
		return "", invalid("%s: %s", name, err)
	}
	return v, nil
}

func (d *Draft) round() (r *Round, err error) {
	r = &Round{Change: strings.TrimSpace(d.Change), Pages: []string{}, Steps: []string{}, Lift: d.Lift}
	if r.Lift == 0 {
		r.Lift = 0.5
	}
	for i, n := range d.Versions {
		if n = strings.TrimSpace(n); n == "" || len(n) > 120 {
			return nil, invalid("versions: say what each one is in 1 to 120 characters")
		}
		r.Versions = append(r.Versions, &Version{Key: string(rune('a' + i)), Name: n})
	}
	for _, p := range d.Pages {
		if err := manifest.ValidateFunnelStep("page:" + p); err != nil || strings.Contains(strings.TrimSuffix(p, "/*"), "*") {
			return nil, invalid("pages: %s must be a path such as /pricing or /guides/*", p)
		}
		if p != "/*" {
			r.Pages = append(r.Pages, p)
		} else {
			r.Pages = []string{}
			break
		}
	}
	if r.Goal, err = measure("goal", d.Goal); err != nil {
		return nil, err
	}
	if d.Guard != "" {
		if r.Guard, err = measure("guard", d.Guard); err != nil {
			return nil, err
		}
		if r.Guard == r.Goal {
			return nil, invalid("guard: that is the goal; name something else that must not drop, or leave it out")
		}
	}
	for _, s := range d.Steps {
		if s, err = measure("steps", s); err != nil {
			return nil, err
		}
		r.Steps = append(r.Steps, s)
	}
	return r, nil
}

// mainHost is the address people know a project by: its own domain first.
func (m *Module) mainHost(ctx context.Context, project string) string {
	hosts := m.sites.Hosts(ctx, project, "")
	own := func(h string) bool { return !strings.HasSuffix(h, "."+m.p.AppsDomain()) && !strings.HasPrefix(h, "*") }
	sort.Slice(hosts, func(i, j int) bool {
		if a, b := own(hosts[i]), own(hosts[j]); a != b {
			return a
		}
		if len(hosts[i]) != len(hosts[j]) {
			return len(hosts[i]) < len(hosts[j])
		}
		return hosts[i] < hosts[j]
	})
	if len(hosts) == 0 {
		return ""
	}
	return hosts[0]
}

// dress adds what is worked out: links, numbers, what to do next.
func (m *Module) dress(ctx context.Context, e *Experiment) error {
	now := m.now()
	host := m.mainHost(ctx, e.Project)
	for i, r := range e.Rounds {
		tally := r.tally
		switch r.State {
		case "draft":
			est, err := m.estimate(ctx, e.Project, r)
			if err != nil {
				return err
			}
			r.Estimate = &est
		case "running":
			var err error
			if tally, r.Mixed, err = m.store.count(ctx, e.Project, r, *r.StartedAt, now); err != nil {
				return err
			}
			for _, c := range column(tally, 0) {
				r.Reached += c.Reached
			}
		}
		if r.StartedAt != nil {
			to := now
			if r.CountedTo != nil {
				to = *r.CountedTo
			}
			var err error
			if r.Releases, err = m.store.releases(ctx, e.Project, *r.StartedAt, to); err != nil {
				return err
			}
			est := Estimate{PerDay: r.perDay, Rate: r.baseRate, Needed: r.Needed, Possible: true}
			if r.perDay > 0 {
				est.Weeks = int(float64(r.Needed*len(r.Versions))/r.perDay/7) + 1
				est.Why = percent(r.baseRate) + " of about " + plural(int(r.perDay+.5), "visitor") + " a day reached the goal before it started."
			}
			r.Estimate = &est
		}
		for j, v := range r.Versions {
			if i == 0 && r.State != "closed" && host != "" {
				page := "/"
				if len(r.Pages) > 0 {
					page = strings.TrimSuffix(r.Pages[0], "/*")
				}
				v.Look = m.p.URL(host) + page + "?" + edge.VersionParam + "=" + url.QueryEscape(e.Key+":"+v.Key)
			}
			if tally == nil {
				continue
			}
			v.Visitors = tally[j][0].Visitors
			if r.Verdict == "" {
				continue
			}
			for k, name := range r.measures() {
				if name == "" {
					continue
				}
				kind := "step"
				if k < 2 {
					kind = []string{"goal", "guard"}[k]
				}
				res := Result{Measure: name, Kind: kind, Reached: tally[j][k].Reached, Rate: tally[j][k].rate()}
				if d := compare(tally[0][k], tally[j][k], len(r.Versions)-1); j > 0 && d.known {
					res.Change, res.Low, res.High = &d.change, &d.low, &d.high
				}
				v.Results = append(v.Results, res)
			}
		}
	}
	e.Next = next(e)
	var err error
	e.Retry, err = m.retry(ctx, e)
	return err
}

func next(e *Experiment) string {
	if len(e.Rounds) == 0 {
		return "Draft a round."
	}
	switch r := e.Rounds[0]; r.State {
	case "draft":
		if !r.Estimate.Possible {
			return "It can't start yet: " + r.Estimate.Why
		}
		return "Put the versions in the code, deploy, open each one with its look address, then start it."
	case "running":
		return "Leave it alone. The verdict comes by " + r.EndsAt.Format("2 January") + "."
	case "decided":
		return fmt.Sprintf("Everyone gets version %s now. Keep it in the code, delete the others, deploy, then finish the experiment with what you learned.", r.Winner)
	}
	return "Finished."
}

// retry says why the last answer may no longer hold, or could be sharper now.
func (m *Module) retry(ctx context.Context, e *Experiment) (string, error) {
	if len(e.Rounds) == 0 || e.Rounds[0].State != "closed" {
		return "", nil
	}
	r := e.Rounds[0]
	if r.Verdict != "won" && r.perDay > 0 {
		est, err := m.estimate(ctx, e.Project, r)
		if err != nil {
			return "", err
		}
		if est.PerDay >= 2*r.perDay && est.Possible {
			return fmt.Sprintf("These pages get %.0f times the visitors they had then, so a smaller difference would show.", est.PerDay/r.perDay), nil
		}
	}
	if m.now().Sub(*r.DecidedAt) > 182*24*time.Hour {
		return "The answer is over six months old; the site and its visitors have changed since.", nil
	}
	return "", nil
}

func (m *Module) one(ctx context.Context, project, key string) (*Experiment, error) {
	es, err := m.store.list(ctx, project, key)
	if err != nil {
		return nil, err
	}
	if len(es) == 0 || key == "" {
		return nil, api.NewProblem(404, "not_found", "no experiment "+key+" in "+project)
	}
	return es[0], nil
}

func (m *Module) shown(ctx context.Context, project, key string) (*struct{ Body *Experiment }, error) {
	e, err := m.one(ctx, project, key)
	if err == nil {
		err = m.dress(ctx, e)
	}
	return &struct{ Body *Experiment }{e}, err
}

// KeyPath names one experiment.
type KeyPath struct {
	Project string `path:"project" doc:"Project"`
	Key     string `path:"key" doc:"The experiment's key"`
}

// RegisterAPI adds the operations.
func (m *Module) RegisterAPI(a huma.API, p *platform.Platform) {
	const tag = "experiments"
	allow := func(ctx context.Context, scope tokens.Scope, project string) error {
		if m.store == nil {
			pb := api.NewProblem(409, "precondition", "experiments run on a Tiffin box; this server was started without --box")
			pb.Hint = "use a box: tiffin up"
			return pb
		}
		if err := api.PrincipalFrom(ctx).Require(scope, project); err != nil {
			return err
		}
		if _, res, err := p.DB.Load(ctx, project); err != nil || len(res) == 0 {
			return api.NewProblem(404, "not_found", "no project "+project)
		}
		return nil
	}
	audit := func(ctx context.Context, action, project, key string) {
		pr := api.PrincipalFrom(ctx)
		_ = p.DB.Audit(ctx, pr.TokenID, action, project, map[string]any{"session": pr.Session, "experiment": key})
	}
	not := func(state, hint string) error {
		pb := api.NewProblem(409, "precondition", "the latest round is "+state)
		pb.Hint = hint
		return pb
	}

	huma.Register(a, api.Op("experiments-list", http.MethodGet, "/v1/projects/{project}/experiments", "experiments list", api.RiskRead, "Show a project's experiments",
		"Every question asked of the site's visitors, the latest first, with each round's versions, dates, verdict and lesson. Read it before trying something: it may have been tried. "+
			"next says what an experiment waits for, retry why an old answer may be worth asking for again.", tag),
		api.Wrap(func(ctx context.Context, in *struct {
			Project string `path:"project" doc:"Project"`
		}) (*struct {
			Body struct {
				Experiments []*Experiment `json:"experiments"`
			}
		}, error) {
			if err := allow(ctx, tokens.ScopeRead, in.Project); err != nil {
				return nil, err
			}
			out := &struct {
				Body struct {
					Experiments []*Experiment `json:"experiments"`
				}
			}{}
			var err error
			if out.Body.Experiments, err = m.store.list(ctx, in.Project, ""); err != nil {
				return nil, err
			}
			for _, e := range out.Body.Experiments {
				if err := m.dress(ctx, e); err != nil {
					return nil, err
				}
			}
			return out, nil
		}))

	huma.Register(a, api.Op("experiments-show", http.MethodGet, "/v1/projects/{project}/experiments/{key}", "experiments show", api.RiskRead, "Show one experiment",
		"Its rounds, the latest first. A draft shows how long it would take; a running round how many visitors came, but not who leads: early leads are mostly chance. With the verdict come the numbers of every version. "+
			"To see single visits of a version: analytics journeys --version KEY:b.", tag),
		api.Wrap(func(ctx context.Context, in *KeyPath) (*struct{ Body *Experiment }, error) {
			if err := allow(ctx, tokens.ScopeRead, in.Project); err != nil {
				return nil, err
			}
			return m.shown(ctx, in.Project, in.Key)
		}))

	huma.Register(a, api.Op("experiments-draft", http.MethodPost, "/v1/projects/{project}/experiments", "experiments draft", api.RiskWrite, "Plan a round of an experiment",
		"Writes down the question, the versions and the goal, and says how long an answer takes with the visitors the pages have. Visitors see no change: everyone gets the first version until experiments start. "+
			"Drafting again replaces the draft. The app's code holds the versions and asks which to show: version(request, \"key\") from @shiptiffin/sdk/experiments on the server, "+
			"or in CSS the attribute data-experiment-KEY=\"b\" the box puts on the <html> tag, which also works on finished (static) pages.", tag),
		api.Wrap(func(ctx context.Context, in *struct {
			Project string `path:"project" doc:"Project"`
			Body    Draft
		}) (*struct{ Body *Experiment }, error) {
			if err := allow(ctx, tokens.ScopeApplyReversible, in.Project); err != nil {
				return nil, err
			}
			r, err := in.Body.round()
			if err != nil {
				return nil, err
			}
			seed := make([]byte, 16)
			_, _ = rand.Read(seed)
			if err := m.store.draft(ctx, in.Project, in.Body.Key, strings.TrimSpace(in.Body.Question), r, seed); errors.Is(err, errOpen) {
				return nil, not("not finished", "a new round starts once the one before is finished: tiffin experiments show "+in.Project+" "+in.Body.Key)
			} else if err != nil {
				return nil, err
			}
			audit(ctx, "experiments.draft", in.Project, in.Body.Key)
			if err := m.sync(ctx); err != nil {
				return nil, err
			}
			return m.shown(ctx, in.Project, in.Body.Key)
		}))

	huma.Register(a, api.Op("experiments-start", http.MethodPost, "/v1/projects/{project}/experiments/{key}/start", "experiments start", api.RiskWrite, "Start sharing visitors out",
		"From now on visitors get one of the versions, the same one each time. Deploy the versions and look at each first. It refuses when an answer would take more than 12 weeks. "+
			"The verdict comes by itself; a version that does far worse ends it early.", tag),
		api.Wrap(func(ctx context.Context, in *KeyPath) (*struct{ Body *Experiment }, error) {
			if err := allow(ctx, tokens.ScopeApplyReversible, in.Project); err != nil {
				return nil, err
			}
			e, err := m.one(ctx, in.Project, in.Key)
			if err != nil {
				return nil, err
			}
			if len(e.Rounds) == 0 || e.Rounds[0].State != "draft" {
				return nil, not("not a draft", "plan a new round first: tiffin experiments draft")
			}
			est, err := m.estimate(ctx, in.Project, e.Rounds[0])
			if err != nil {
				return nil, err
			}
			if !est.Possible {
				pb := api.NewProblem(409, "precondition", est.Why)
				if est.Smallest > 0 {
					pb.Hint = fmt.Sprintf("draft it again with --lift %.2f if the change is bold enough for that", est.Smallest)
				}
				return nil, pb
			}
			if _, err := m.store.start(ctx, in.Project, e.Rounds[0], m.now(), est); err != nil {
				return nil, err
			}
			audit(ctx, "experiments.start", in.Project, in.Key)
			if err := m.sync(ctx); err != nil {
				return nil, err
			}
			return m.shown(ctx, in.Project, in.Key)
		}))

	huma.Register(a, api.Op("experiments-stop", http.MethodPost, "/v1/projects/{project}/experiments/{key}/stop", "experiments stop", api.RiskWrite, "End a running round by hand",
		"Everyone gets the first version again and the round ends without an answer. For when something is wrong with it, not for when it looks decided: that is what the verdict is for.", tag),
		api.Wrap(func(ctx context.Context, in *struct {
			KeyPath
			Body struct {
				Why string `json:"why" minLength:"5" maxLength:"500" doc:"What was wrong"`
			}
		}) (*struct{ Body *Experiment }, error) {
			if err := allow(ctx, tokens.ScopeApplyReversible, in.Project); err != nil {
				return nil, err
			}
			e, err := m.one(ctx, in.Project, in.Key)
			if err != nil {
				return nil, err
			}
			if len(e.Rounds) == 0 || e.Rounds[0].State != "running" {
				return nil, not("not running", "")
			}
			r, now := e.Rounds[0], m.now()
			tally, _, err := m.store.count(ctx, in.Project, r, *r.StartedAt, now)
			if err != nil {
				return nil, err
			}
			if _, err := m.store.decide(ctx, in.Project, r, now, now, outcome{"stopped", r.Versions[0].Key, strings.TrimSpace(in.Body.Why)}, tally); err != nil {
				return nil, err
			}
			audit(ctx, "experiments.stop", in.Project, in.Key)
			if err := m.sync(ctx); err != nil {
				return nil, err
			}
			return m.shown(ctx, in.Project, in.Key)
		}))

	huma.Register(a, api.Op("experiments-finish", http.MethodPost, "/v1/projects/{project}/experiments/{key}/finish", "experiments finish", api.RiskWrite, "Close a decided round with its lesson",
		"After the verdict: keep the winning version in the code, delete the others and the question which one to show, deploy, then write down in one sentence what was learned. "+
			"The box then stops handing out the version. The round and its verdict stay as they are.", tag),
		api.Wrap(func(ctx context.Context, in *struct {
			KeyPath
			Body struct {
				Lesson string `json:"lesson" minLength:"10" maxLength:"300" doc:"What this says about the site's visitors, for whoever plans the next one"`
			}
		}) (*struct{ Body *Experiment }, error) {
			if err := allow(ctx, tokens.ScopeApplyReversible, in.Project); err != nil {
				return nil, err
			}
			e, err := m.one(ctx, in.Project, in.Key)
			if err != nil {
				return nil, err
			}
			if len(e.Rounds) == 0 || e.Rounds[0].State != "decided" {
				return nil, not("not decided", "wait for the verdict, or end it: tiffin experiments stop")
			}
			if _, err := m.store.finish(ctx, in.Project, e.Rounds[0], strings.TrimSpace(in.Body.Lesson)); err != nil {
				return nil, err
			}
			audit(ctx, "experiments.finish", in.Project, in.Key)
			if err := m.sync(ctx); err != nil {
				return nil, err
			}
			return m.shown(ctx, in.Project, in.Key)
		}))

	del := api.Op("experiments-delete", http.MethodDelete, "/v1/projects/{project}/experiments/{key}", "experiments delete", api.RiskDestructive, "Delete an experiment and its verdicts",
		"For one drafted by mistake. What was learned goes with it.", tag)
	del.DefaultStatus = 204
	huma.Register(a, del, api.Wrap(func(ctx context.Context, in *KeyPath) (*struct{}, error) {
		if err := allow(ctx, tokens.ScopeApplyIrreversible, in.Project); err != nil {
			return nil, err
		}
		e, err := m.one(ctx, in.Project, in.Key)
		if err != nil {
			return nil, err
		}
		if len(e.Rounds) > 0 && e.Rounds[0].State == "running" {
			return nil, not("running", "end it first: tiffin experiments stop "+in.Project+" "+in.Key)
		}
		if _, err := m.store.delete(ctx, in.Project, in.Key); err != nil {
			return nil, err
		}
		audit(ctx, "experiments.delete", in.Project, in.Key)
		return nil, m.sync(ctx)
	}))
}
