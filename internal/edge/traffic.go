package edge

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func init() { caddy.RegisterModule(TrafficScope{}) }

// TrafficScope computes a bounded, stable rate-limit key. Only known routes
// contribute keys, so aliases share a project budget and arbitrary Host
// values cannot create a new bucket. The rate limiter only masks bare IPs,
// so mask IPv6 here before combining it with a project.
type TrafficScope struct {
	Hosts map[string][]scopeRoute `json:"hosts"`
}
type scopeRoute struct {
	Prefix  string `json:"prefix,omitempty"`
	Project string `json:"project"`
}

func (TrafficScope) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "http.handlers.tiffin_scope", New: func() caddy.Module { return new(TrafficScope) }}
}

func scopeHosts(c Config) map[string][]scopeRoute {
	hosts := make(map[string][]scopeRoute)
	// Normalized routes are ordered by longest prefix first.
	for _, r := range c.Routes {
		if r.Project == "" {
			continue
		}
		for _, h := range c.hostsFor(r.Host) {
			hosts[h] = append(hosts[h], scopeRoute{Prefix: r.PathPrefix, Project: r.Project})
		}
	}
	return hosts
}

func (s *TrafficScope) key(host, path, ip string) string {
	if a, err := netip.ParseAddr(ip); err == nil {
		a = a.Unmap()
		if a.Is6() {
			ip = netip.PrefixFrom(a, 64).Masked().String()
		} else {
			ip = a.String()
		}
	}
	for _, entry := range s.Hosts[host] {
		if entry.Prefix == "" || path == entry.Prefix || strings.HasPrefix(path, entry.Prefix+"/") {
			return entry.Project + "|" + ip
		}
	}
	return "|" + ip
}

func (s *TrafficScope) ServeHTTP(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	ip, _ := caddyhttp.GetVar(r.Context(), caddyhttp.ClientIPVarKey).(string)
	caddyhttp.SetVar(r.Context(), "tiffin_budget", s.key(strings.TrimSuffix(requestHost(r), "."), r.URL.Path, ip))
	return next.ServeHTTP(w, r)
}

// EndpointBudget is an additional per-address limit on one host + path.
type EndpointBudget struct {
	Host, Path string
	Limit      Limit
	ExemptPost bool
}

// ShipTiffin's signed server-to-server endpoints share a host with the
// marketing pages. Match only these POSTs on the first-party website, never
// a customer project using the same paths. Each handler checks its own
// signature, enrolment code or unsubscribe token.
func postExceptions(c Config, budgets []EndpointBudget) map[string][]string {
	out := map[string][]string{}
	for _, r := range c.Routes {
		if r.Host == "shiptiffin.com" && r.Project == "website" && r.PathPrefix == "" {
			out[r.Host] = []string{
				"/api/stripe/webhook", "/api/box/heartbeat", "/api/box/enroll", "/api/box/acme",
				"/api/box/google/start", "/api/box/google/token", "/api/cron/monitor", "/api/cron/outbox", "/api/early-access/remove",
			}
		}
	}
	for _, b := range budgets {
		if b.ExemptPost {
			out[b.Host] = append(out[b.Host], b.Path)
		}
	}
	return out
}
