// Package desk is the front desk: a support assistant for a project's site.
// A small chat button on its pages answers visitors' questions from what the
// site itself says and from notes the owner adds, using the model chosen for it, and
// passes on what it can't answer. Every conversation is kept, so the owner
// sees what people ask for in their own words.
//
// The edge adds the button to the pages (edge.SetPageScriptsSource), so
// turning it on is a setting, not a change to the app. Limits per visitor,
// per project and a daily spending cap for the whole box keep a runaway
// visitor or bot from costing anything that matters.
package desk

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/llm"
	"github.com/shiptiffin/tiffin/internal/mod/backup"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
)

func init() {
	platform.Register(&Module{})
	backup.Include("desk", "/var/lib/tiffin/desk")
}

const (
	port = "7093"
	addr = "127.0.0.1:" + port

	// Paths on every app host.
	scriptPath = "/_tiffin/desk.js"
	basePath   = "/_tiffin/desk"

	secretsProject = "_desk"
	kvNS           = "desk"

	defaultDailyDollars = 2.0
	learnEvery          = 3 * 24 * time.Hour
	keepChats           = 365 * 24 * time.Hour
)

// Settings are a project's front desk.
type Settings struct {
	Enabled bool   `json:"enabled" doc:"The chat button is on the project's pages"`
	Model   string `json:"model,omitempty" doc:"The model that answers (desk models lists them). Default: claude-haiku-5-5."`
	Name    string `json:"name,omitempty" doc:"What the assistant calls itself, e.g. \"Crisp Hours help\". Default: the site's name and \"help\"."`
	// Site is how the business is called.
	Site        string   `json:"site,omitempty" doc:"The product's name. Default: the title of its home page."`
	Tagline     string   `json:"tagline,omitempty" doc:"The line under its name. Default: \"Your AI assistant\"."`
	Greeting    string   `json:"greeting,omitempty" doc:"First message a visitor sees"`
	Avatar      string   `json:"avatar,omitempty" enum:"man,woman,own,none" doc:"The face at the top of the chat and beside its messages: a drawn man (default) or woman, your own picture, or none"`
	Picture     string   `json:"picture,omitempty" doc:"Fingerprint of your own picture, when there is one"`
	Suggestions []string `json:"suggestions,omitempty" doc:"Up to 4 questions to offer as buttons"`
	Bubble      string   `json:"bubble,omitempty" doc:"A question shown once to each visitor in a small bubble by the button, so they learn the chat is there. Empty: no bubble."`
	BubbleTest  bool     `json:"bubbleTest,omitempty" doc:"Only half the visitors get the bubble, to see whether it helps"`
	Notes       string   `json:"notes,omitempty" doc:"What the assistant should know beyond the site's own pages: answers to common questions, policies, how to do things in the product. Never put anything here that visitors must not read."`
	Color       string   `json:"color,omitempty" doc:"Button color, #rrggbb. Default: the page's theme-color."`
	Side        string   `json:"side,omitempty" enum:"right,left" doc:"Bottom corner the button sits in (default right)"`
	Hide        []string `json:"hide,omitempty" doc:"Paths without the button; /app/* covers everything below /app"`
	ReplyTo     string   `json:"replyTo,omitempty" doc:"Where visitors' answers to your emails arrive. Default: the address the project's email comes from, when that is on its own domain."`
	Only        []string `json:"only,omitempty" doc:"Show the button on these paths and nowhere else (hide still counts). For sites where some pages belong to your customers and their guests."`
}

// Limits hold for the whole box. One project gets at most a share of them
// (share), so a flood at one site leaves the others their front desk.
type Limits struct {
	DailyDollars float64 `json:"dailyDollars" doc:"The most the front desks may spend on answers in a day (UTC). One project gets at most a quarter of it, or an even share when there are fewer than four. Reached, visitors can still leave a message."`
}

// Module implements the front desk.
type Module struct {
	p      *platform.Platform
	store  *store
	sites  *edgelog.Sites
	limit  limiter
	proofs proofs
	ask    func(ctx context.Context, key string, q question) (answer, error) // the model; a stub in tests
	fetch  func(ctx context.Context, host, path string) (*http.Response, error)

	learning sync.Map // project -> struct{}: being read now
	listErr  error
}

func (*Module) Name() string { return "desk" }
func (*Module) Order() int   { return 36 }

func (m *Module) setup(p *platform.Platform, st *store) {
	m.p, m.store = p, st
	m.sites = &edgelog.Sites{DB: p.DB, Domain: p.AppsDomain()}
	m.ask = askModel
	m.fetch = m.fetchLocal
	m.limit.reset()
	m.proofs.reset()
}

// Start opens the store, serves the visitors' side and keeps what the
// assistants know up to date.
func (m *Module) Start(ctx context.Context, p *platform.Platform) error {
	m.setup(p, &store{platdb.Of()})
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		m.listErr = err
		p.Log.Error("front desk listen", "addr", addr, "err", err)
		return nil
	}
	srv := &http.Server{Handler: m.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() { _ = srv.Serve(ln) }()
	go func() { <-ctx.Done(); _ = srv.Close() }()
	edge.SetPageScriptsSource("desk", m.scriptHosts)
	go m.upkeep(ctx)
	return nil
}

// Routes puts the visitors' side on every app host.
func (m *Module) Routes(context.Context, *platform.Platform) ([]edge.Route, error) {
	return []edge.Route{{PathPrefix: scriptPath, Upstream: addr}, {PathPrefix: basePath, Upstream: addr}}, nil
}

// Checks reports whether visitors can reach the front desk.
func (m *Module) Checks(context.Context, *platform.Platform) []platform.Check {
	c := platform.Check{Name: "front desk", OK: m.listErr == nil, Detail: "listening on " + addr}
	if m.listErr != nil {
		c.Detail = m.listErr.Error()
	}
	return []platform.Check{c}
}

// ProjectDeleted forgets a destroyed project's settings and conversations.
func (m *Module) ProjectDeleted(ctx context.Context, p *platform.Platform, project string) error {
	if m.store == nil {
		return nil
	}
	if err := p.DB.KVDelete(ctx, kvNS, "site/"+project); err != nil {
		return err
	}
	return p.DB.KVDelete(ctx, kvNS, pictureKey(project)) // the conversations go with the project (platdb)
}

func (m *Module) settings(ctx context.Context, project string) (Settings, error) {
	var s Settings
	b, ok, err := m.p.DB.KVGet(ctx, kvNS, "site/"+project)
	if err != nil || !ok {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// share is what one of n front desks may spend of the day's money: all of it
// when it is the only one, never less than a quarter.
func share(daily float64, n int) float64 { return daily / float64(min(max(n, 1), 4)) }

// desks counts the projects whose front desk is on.
func (m *Module) desks(ctx context.Context) (n int) {
	projects, _ := m.p.DB.ListProjects(ctx)
	for _, pr := range projects {
		if s, err := m.settings(ctx, pr); err == nil && s.Enabled {
			n++
		}
	}
	return n
}

func (m *Module) limits(ctx context.Context) Limits {
	l := Limits{DailyDollars: defaultDailyDollars}
	if b, ok, err := m.p.DB.KVGet(ctx, kvNS, "limits"); err == nil && ok {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

// keys are the box's API keys for the front desks, by provider.
func (m *Module) keys(ctx context.Context) (map[string]string, error) {
	if m.p.Secrets == nil {
		return nil, errors.New("no secret store")
	}
	all, err := m.p.Secrets.All(ctx, secretsProject)
	out := map[string]string{}
	for _, p := range llm.Providers {
		if k := all[p.KeyName]; k != "" {
			out[p.ID] = k
		}
	}
	return out, err
}

// model is the one that answers for a project. A model that is no longer
// offered gives way to the default one.
func (s Settings) model() llm.Model {
	if md, ok := llm.Find(s.Model); ok {
		return md
	}
	md, _ := llm.Find("")
	return md
}

// scriptHosts is what the edge asks for: the hosts of the projects whose
// front desk is on. Without a key for its model there is nobody at the desk,
// so no button.
func (m *Module) scriptHosts() map[string][]string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	keys, err := m.keys(ctx)
	if err != nil || len(keys) == 0 {
		return nil
	}
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return nil
	}
	m.sites.Invalidate()
	out := map[string][]string{}
	for _, pr := range projects {
		if s, err := m.settings(ctx, pr); err != nil || !s.Enabled || keys[s.model().Provider] == "" {
			continue
		}
		for _, h := range m.sites.Hosts(ctx, pr, "") {
			out[h] = []string{scriptPath}
		}
	}
	return out
}

// mainHost is the address people know a project by: its own domain before
// a name under the box's, the shortest first.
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

// upkeep reads the sites again every few days and drops old conversations.
func (m *Module) upkeep(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Minute):
		}
		if err := m.store.purge(ctx, time.Now().Add(-keepChats)); err != nil {
			m.p.Log.Error("front desk: dropping old conversations", "err", err)
		}
		projects, err := m.p.DB.ListProjects(ctx)
		if err != nil {
			continue
		}
		for _, pr := range projects {
			s, err := m.settings(ctx, pr)
			if err != nil || !s.Enabled {
				continue
			}
			if k, err := m.store.knowledge(ctx, pr); err != nil || time.Since(k.At) < learnEvery {
				continue
			}
			if _, err := m.learn(ctx, pr); err != nil {
				m.p.Log.Warn("front desk: reading a site", "project", pr, "err", err)
				_ = m.store.touchKnowledge(ctx, pr) // once more in a few days, not in 20 minutes
			}
		}
	}
}

func problem(project string, group, title, detail string) platform.Problem {
	return platform.Problem{Project: project, Source: "assistant", Group: group, Title: title, Where: "front desk", Detail: detail}
}

func publicPort(p *platform.Platform) string {
	if u, err := url.Parse(p.PublicURL); err == nil && u.Port() != "" {
		return u.Port()
	}
	return "443"
}
