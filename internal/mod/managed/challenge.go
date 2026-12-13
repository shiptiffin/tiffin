package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/libdns/libdns"

	"github.com/shiptiffin/tiffin/internal/licence"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// The wildcard certificate. A managed box on its shiptiffin.app name gets
// one certificate for *.<name>.shiptiffin.app instead of one per app, so
// every managed box together no longer shares Let's Encrypt's weekly limit
// per registered domain name by name.
//
// The CA wants proof in DNS (the DNS-01 challenge), and shiptiffin.app's DNS
// is ShipTiffin's. So the box asks the control plane to publish the answer:
// POST /api/box/acme with its licence, as a check-in. The control plane
// writes one TXT record at _acme-challenge.<name>.shiptiffin.app, a name it
// takes from the licence's box, never from the request. The box's private
// key never leaves the box, and the box never holds a DNS credential.
//
// When the subscription ends the control plane refuses, so the box stops
// asking (challengeFor returns nil once a check-in said "not active") and
// each name gets its own certificate again, as before.

func init() { platform.HandleManagedChallenge(challengeFor) }

var (
	challengeMu   sync.Mutex
	challengeProv *challengeDNS
	// challengeVersion is the box's Tiffin version, for the User-Agent (Start sets it).
	challengeVersion = "dev"
)

// challengeFor is platform.ManagedChallenge's source. It reads the managed
// config until there is one: a box can become managed while it runs.
func challengeFor(domain string) platform.ChallengeDNS {
	challengeMu.Lock()
	if challengeProv == nil {
		if cfg, err := platform.LoadManagedConfig(); err == nil && cfg != nil {
			challengeProv, _ = newChallengeDNS(cfg)
		}
	}
	d := challengeProv
	challengeMu.Unlock()
	return d.serving(domain, platform.LoadManagedState())
}

func setChallengeVersion(v string) {
	if v == "" {
		return
	}
	challengeMu.Lock()
	challengeVersion = v
	challengeMu.Unlock()
}

func userAgent() string {
	challengeMu.Lock()
	defer challengeMu.Unlock()
	return "tiffin/" + challengeVersion
}

// serving is the provider when it is the one for domain and the control
// plane has not said the subscription is off; nil otherwise. (An untyped
// nil, so callers can compare the interface with nil.)
func (d *challengeDNS) serving(domain string, st platform.ManagedState) platform.ChallengeDNS {
	if d == nil || !strings.EqualFold(strings.TrimSuffix(domain, "."), d.Domain) {
		return nil
	}
	if !wildcardOn(st) {
		return nil
	}
	return d
}

// wildcardOn: the box asks the control plane for its wildcard until a
// check-in says the subscription is not active. Before the first answer it
// asks: a new box wants its certificate minutes before it first checks in.
func wildcardOn(st platform.ManagedState) bool {
	return st.LastAnswerAt.IsZero() || st.Active
}

const (
	challengePath = "/api/box/acme"
	// challengeWait bounds the wait for the control plane to publish an
	// answer (its worker looks every two seconds).
	challengeWait  = 90 * time.Second
	challengeEvery = 2 * time.Second
)

// challengeDNS publishes DNS-01 answers through the control plane. Its
// exported fields are its identity in the edge's config (edge.DNSChallenge
// hashes them), so the same box keeps the same provider across restarts.
type challengeDNS struct {
	ControlPlane string `json:"controlPlane"`
	BoxID        string `json:"boxID"`
	// Domain is the box's shiptiffin.app name, from its licence.
	Domain string `json:"domain"`

	licence string
	client  *http.Client
	wait    time.Duration
	every   time.Duration
}

func newChallengeDNS(cfg *platform.ManagedConfig) (*challengeDNS, error) {
	pub, err := licence.ParsePublicKey(cfg.PublicKey)
	if err != nil {
		return nil, err
	}
	l, err := licence.Verify(pub, cfg.Licence)
	if err != nil {
		return nil, err
	}
	if l.BoxID != cfg.BoxID || l.Domain == "" {
		return nil, errors.New("managed: the licence names no domain for this box")
	}
	return &challengeDNS{
		ControlPlane: strings.TrimRight(cfg.ControlPlane, "/"), BoxID: cfg.BoxID, Domain: strings.ToLower(l.Domain),
		licence: cfg.Licence, client: controlClient(), wait: challengeWait, every: challengeEvery,
	}, nil
}

var errNotInTime = errors.New("managed: ShipTiffin did not publish the certificate answer in time")

var challengeValue = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// values are the answers in recs, which must all be TXT records at
// _acme-challenge.<the box's domain>: this provider serves nothing else.
func (d *challengeDNS) values(zone string, recs []libdns.Record) ([]string, error) {
	want := "_acme-challenge." + d.Domain + "."
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		rr := r.RR()
		name := strings.ToLower(libdns.AbsoluteName(rr.Name, strings.TrimSuffix(zone, ".")+"."))
		v := strings.Trim(rr.Data, `"`)
		if !strings.EqualFold(rr.Type, "TXT") || name != want || !challengeValue.MatchString(v) {
			return nil, fmt.Errorf("managed: ShipTiffin publishes only the certificate answer of %s, not %s %s", d.Domain, rr.Type, strings.TrimSuffix(name, "."))
		}
		out = append(out, v)
	}
	return out, nil
}

// AppendRecords asks the control plane to publish the answers and waits
// until it has.
func (d *challengeDNS) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	vals, err := d.values(zone, recs)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, d.wait)
	defer cancel()
	for _, v := range vals {
		if err := d.publish(ctx, v); err != nil {
			return nil, err
		}
	}
	return recs, nil
}

func (d *challengeDNS) publish(ctx context.Context, value string) error {
	for {
		a, err := d.send(ctx, "set", value)
		switch {
		case err != nil && ctx.Err() != nil:
			return errNotInTime
		case err != nil:
			return err
		case a.State == "live":
			return nil
		case a.State == "failed":
			return fmt.Errorf("managed: ShipTiffin did not publish the certificate answer: %s", a.Error)
		}
		if !sleep(ctx, d.every) {
			return errNotInTime
		}
	}
}

// DeleteRecords asks the control plane to remove the answers. An answer it
// cannot be told about is removed by the control plane within the hour.
func (d *challengeDNS) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	vals, err := d.values(zone, recs)
	if err != nil {
		return nil, err
	}
	for _, v := range vals {
		if _, err := d.send(ctx, "remove", v); err != nil {
			return nil, err
		}
	}
	return recs, nil
}

type challengeAnswer struct {
	// State: pending, live, failed or removed.
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

func (d *challengeDNS) send(ctx context.Context, op, value string) (*challengeAnswer, error) {
	body, _ := json.Marshal(map[string]string{"boxID": d.BoxID, "op": op, "value": value})
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.ControlPlane+challengePath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.licence)
	req.Header.Set("User-Agent", userAgent())
	res, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("managed: reach ShipTiffin for the certificate answer: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	if res.StatusCode/100 != 2 {
		why := strings.TrimSpace(string(raw))
		if len(why) > 200 {
			why = why[:200]
		}
		return nil, fmt.Errorf("managed: ShipTiffin refused the certificate answer (%s): %s", res.Status, why)
	}
	var a challengeAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("managed: ShipTiffin's answer: %w", err)
	}
	return &a, nil
}

var _ platform.ChallengeDNS = (*challengeDNS)(nil)
