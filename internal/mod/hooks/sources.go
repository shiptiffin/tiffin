package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/manifest"
)

// Sources. A project source is a hook with verify in a project's config:
// it is named <project>.<hook> and always routes to its project. A shared
// source belongs to the box (created with the API): projects take a share
// of its events with a hook naming it as source. What the box keeps for a
// source (its sealed secret and Stripe key, a shared source's settings,
// the reconciler's state) is in KV, namespace nsSources, by source name.

const nsSources = "hooks-sources"

// routeByPath is a dotted JSON path: data.object.metadata.app.
var routeByPath = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){0,9}$`)

// sourceState is what the box keeps for a source.
type sourceState struct {
	Name   string `json:"name"`
	Shared bool   `json:"shared,omitempty"`
	// A shared source's settings (a project source's are in its config).
	Verify    string    `json:"verify,omitempty"`
	RouteBy   string    `json:"routeBy,omitempty"`
	Header    string    `json:"header,omitempty"`
	Encoding  string    `json:"encoding,omitempty"`
	IDHeader  string    `json:"idHeader,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy,omitempty"`

	Secret   []byte     `json:"secret,omitempty"` // sealed with the box's key
	SecretAt *time.Time `json:"secretAt,omitempty"`
	SecretBy string     `json:"secretBy,omitempty"`
	Key      []byte     `json:"key,omitempty"` // a Stripe API key, sealed
	KeyHint  string     `json:"keyHint,omitempty"`
	KeyLive  bool       `json:"keyLive,omitempty"`
	KeyAt    *time.Time `json:"keyAt,omitempty"`
	KeyBy    string     `json:"keyBy,omitempty"`

	// Account is the Stripe account the key belongs to (acct_...), and
	// Endpoint the webhook endpoint the box made there itself.
	Account  string `json:"account,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`

	// Elsewhere lists routing keys and Stripe product or price ids that are
	// handled outside this box (another box, another endpoint): their events
	// stay unrouted without an alert.
	Elsewhere []string `json:"elsewhere,omitempty"`

	Recon reconState `json:"recon"`
	// AlertedAt is when unrouted events last raised an alert.
	AlertedAt *time.Time `json:"alertedAt,omitempty"`
}

// source is a source as ingress and routing see it.
type source struct {
	Name    string
	Shared  bool
	Project string // a project source's project
	Hook    string // ... and hook
	App     string // ... and where it delivers
	Path    string
	RouteBy string
	verifier
	st sourceState
}

// claim is one project's share of a shared source.
type claim struct {
	Project  string
	Hook     string
	Match    string
	Products []string
	App      string
	Path     string
}

// projectHooks are a project's hooks from its desired state.
func (m *Module) projectHooks(ctx context.Context, project string) (map[string]manifest.Hook, error) {
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return nil, err
	}
	out := map[string]manifest.Hook{}
	for addr, r := range res {
		name, ok := strings.CutPrefix(addr, change.KindHook+"/")
		if !ok {
			continue
		}
		var h manifest.Hook
		if json.Unmarshal(r.Spec, &h) == nil {
			out[name] = h
		}
	}
	if h, ok := m.paymentsHook(ctx, project, res); ok {
		out[paymentsHook] = h
	}
	return out, nil
}

func (m *Module) state(ctx context.Context, name string) (sourceState, bool) {
	b, ok, err := m.p.DB.KVGet(ctx, nsSources, name)
	var st sourceState
	if err != nil || !ok || json.Unmarshal(b, &st) != nil {
		return sourceState{Name: name}, false
	}
	return st, true
}

// update changes a source's state under the module's lock.
func (m *Module) update(ctx context.Context, name string, change func(*sourceState) error) error {
	m.stMu.Lock()
	defer m.stMu.Unlock()
	st, _ := m.state(ctx, name)
	st.Name = name
	if err := change(&st); err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return m.p.DB.KVPut(ctx, nsSources, name, b)
}

var errNoSource = errors.New("no such source")

// lookup finds a source by name: <project>.<hook> for a project source.
func (m *Module) lookup(ctx context.Context, name string) (*source, error) {
	if project, hook, ok := strings.Cut(name, "."); ok {
		hs, err := m.projectHooks(ctx, project)
		if err != nil {
			return nil, err
		}
		h, ok := hs[hook]
		if !ok || h.Verify == "" {
			return nil, errNoSource
		}
		st, _ := m.state(ctx, name)
		return &source{Name: name, Project: project, Hook: hook, App: h.App, Path: h.Path, st: st,
			verifier: verifier{Verify: h.Verify, Header: h.Header, Encoding: h.Encoding, IDHeader: h.IDHeader}}, nil
	}
	st, ok := m.state(ctx, name)
	if !ok || !st.Shared {
		return nil, errNoSource
	}
	return &source{Name: name, Shared: true, RouteBy: st.RouteBy, st: st,
		verifier: verifier{Verify: st.Verify, Header: st.Header, Encoding: st.Encoding, IDHeader: st.IDHeader}}, nil
}

// sources lists every source: the shared ones and each project's own.
func (m *Module) sources(ctx context.Context) ([]*source, error) {
	all, err := m.p.DB.KVList(ctx, nsSources)
	if err != nil {
		return nil, err
	}
	var out []*source
	for name := range all {
		if !strings.Contains(name, ".") {
			if s, err := m.lookup(ctx, name); err == nil {
				out = append(out, s)
			}
		}
	}
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		hs, err := m.projectHooks(ctx, project)
		if err != nil {
			return nil, err
		}
		for hook, h := range hs {
			if h.Verify != "" {
				if s, err := m.lookup(ctx, project+"."+hook); err == nil {
					out = append(out, s)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// claimsTTL bounds how long the claims cache is trusted; applying a
// project's hooks clears it at once.
const claimsTTL = time.Minute

// claims are the shares projects take of a shared source.
func (m *Module) claims(ctx context.Context, src string) ([]claim, error) {
	m.clMu.Lock()
	defer m.clMu.Unlock()
	if m.claimsBy == nil || time.Since(m.claimsAt) > claimsTTL {
		by, err := m.loadClaims(ctx)
		if err != nil {
			return nil, err
		}
		m.claimsBy, m.claimsAt = by, time.Now()
	}
	return m.claimsBy[src], nil
}

func (m *Module) loadClaims(ctx context.Context) (map[string][]claim, error) {
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	by := map[string][]claim{}
	for _, project := range projects {
		hs, err := m.projectHooks(ctx, project)
		if err != nil {
			return nil, err
		}
		for hook, h := range hs {
			if h.Source == "" {
				continue
			}
			by[h.Source] = append(by[h.Source], claim{Project: project, Hook: hook, Match: matchOf(project, h),
				Products: h.Products, App: h.App, Path: h.Path})
		}
	}
	for _, cs := range by {
		sort.Slice(cs, func(i, j int) bool {
			if cs[i].Project != cs[j].Project {
				return cs[i].Project < cs[j].Project
			}
			return cs[i].Hook < cs[j].Hook
		})
	}
	return by, nil
}

func (m *Module) forgetClaims() {
	m.clMu.Lock()
	m.claimsBy = nil
	m.clMu.Unlock()
}

// matchOf is the routing key a hook takes: its match, else the project slug.
func matchOf(project string, h manifest.Hook) string {
	if h.Match != "" {
		return h.Match
	}
	return project
}

func (m *Module) secret(s *source) (string, bool) {
	if len(s.st.Secret) == 0 {
		return "", false
	}
	b, err := m.p.Secrets.Unseal(s.st.Secret)
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (m *Module) apiKey(st sourceState) (string, bool) {
	if len(st.Key) == 0 {
		return "", false
	}
	b, err := m.p.Secrets.Unseal(st.Key)
	if err != nil {
		return "", false
	}
	return string(b), true
}
