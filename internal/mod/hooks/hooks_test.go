package hooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/queue"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// ---- signers ----

func signStripe(body []byte, secret string, at time.Time) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.%s", at.Unix(), body)
	return fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(mac.Sum(nil)))
}

func signStandard(body []byte, id, secret string, at time.Time) http.Header {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "%s.%d.%s", id, at.Unix(), body)
	h := http.Header{}
	h.Set("webhook-id", id)
	h.Set("webhook-timestamp", fmt.Sprint(at.Unix()))
	h.Set("webhook-signature", "v1,bm90IGl0 v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return h
}

func signGitHub(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

const standardSecret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"

func TestVerifiers(t *testing.T) {
	now := time.Now()
	body := []byte(`{"id":"evt_1","type":"charge.succeeded"}`)
	tampered := []byte(`{"id":"evt_1","type":"charge.refunded"}`)
	hdr := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			h.Set(kv[i], kv[i+1])
		}
		return h
	}
	gh := hdr("X-Hub-Signature-256", signGitHub(body, "s3cret"), "X-GitHub-Delivery", "d-1")
	mac := hmac.New(sha256.New, []byte("k"))
	mac.Write(body)
	hmacHex, hmacB64 := hex.EncodeToString(mac.Sum(nil)), base64.StdEncoding.EncodeToString(mac.Sum(nil))
	stripe := verifier{Verify: manifest.VerifyStripe}
	standard := verifier{Verify: manifest.VerifyStandard}
	github := verifier{Verify: manifest.VerifyGitHub}
	hmacHexV := verifier{Verify: manifest.VerifyHMAC, Header: "X-Sig", Encoding: "hex", IDHeader: "X-Id"}
	hmacB64V := verifier{Verify: manifest.VerifyHMAC, Header: "X-Sig", Encoding: "base64"}
	for _, tc := range []struct {
		name   string
		v      verifier
		body   []byte
		h      http.Header
		secret string
		id     string
		err    error
	}{
		{"stripe", stripe, body, hdr("Stripe-Signature", signStripe(body, "whsec_a", now)), "whsec_a", "evt_1", nil},
		{"stripe rolled secret", stripe, body, hdr("Stripe-Signature", signStripe(body, "whsec_a", now)+",v1=00ff"), "whsec_a", "evt_1", nil},
		{"stripe tampered", stripe, tampered, hdr("Stripe-Signature", signStripe(body, "whsec_a", now)), "whsec_a", "", errBadSignature},
		{"stripe wrong secret", stripe, body, hdr("Stripe-Signature", signStripe(body, "whsec_b", now)), "whsec_a", "", errBadSignature},
		{"stripe stale", stripe, body, hdr("Stripe-Signature", signStripe(body, "whsec_a", now.Add(-6*time.Minute))), "whsec_a", "", errStale},
		{"stripe no header", stripe, body, hdr(), "whsec_a", "", errNoStripeSignature},
		{"standard", standard, body, signStandard(body, "msg_1", standardSecret, now), standardSecret, "msg_1", nil},
		{"standard tampered", standard, tampered, signStandard(body, "msg_1", standardSecret, now), standardSecret, "", errBadSignature},
		{"standard other id", standard, body, func() http.Header {
			h := signStandard(body, "msg_1", standardSecret, now)
			h.Set("webhook-id", "msg_2")
			return h
		}(), standardSecret, "", errBadSignature},
		{"standard stale", standard, body, signStandard(body, "msg_1", standardSecret, now.Add(10*time.Minute)), standardSecret, "", errStale},
		{"standard bad secret", standard, body, signStandard(body, "msg_1", standardSecret, now), "whsec_!!", "", errBadSecret},
		{"standard no headers", standard, body, hdr(), standardSecret, "", errNoStandardHeaders},
		{"github", github, body, gh, "s3cret", "d-1", nil},
		{"github tampered", github, tampered, gh, "s3cret", "", errBadSignature},
		{"github no signature", github, body, hdr("X-GitHub-Delivery", "d-1"), "s3cret", "", errNoGitHubSignature},
		{"hmac hex", hmacHexV, body, hdr("X-Sig", "sha256="+hmacHex, "X-Id", "e-9"), "k", "e-9", nil},
		{"hmac hex tampered", hmacHexV, tampered, hdr("X-Sig", hmacHex, "X-Id", "e-9"), "k", "", errBadSignature},
		{"hmac base64 hashes the body", hmacB64V, body, hdr("X-Sig", hmacB64), "k", "sha256:" + func() string { s := sha256.Sum256(body); return hex.EncodeToString(s[:16]) }(), nil},
		{"hmac base64 wrong key", hmacB64V, body, hdr("X-Sig", hmacB64), "other", "", errBadSignature},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := tc.v.check(tc.body, tc.h, tc.secret, now)
			if err != tc.err || id != tc.id {
				t.Fatalf("got %q %v, want %q %v", id, err, tc.id, tc.err)
			}
		})
	}
}

// ---- harness ----

type delivery struct {
	project, app, path string
	payload            Payload
}

// fakeQueue stands in for the queue module.
type fakeQueue struct {
	mu    sync.Mutex
	sent  []delivery
	state map[string]string
	fail  error
}

func (q *fakeQueue) DeliverHook(_ context.Context, _ *platform.Platform, project, app, path string, payload json.RawMessage) (string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.fail != nil {
		return "", q.fail
	}
	var p Payload
	if err := json.Unmarshal(payload, &p); err != nil {
		return "", err
	}
	q.sent = append(q.sent, delivery{project, app, path, p})
	id := fmt.Sprintf("job_%d", len(q.sent))
	q.state[id] = "available"
	return id, nil
}

func (q *fakeQueue) HookJob(_ context.Context, _ *platform.Platform, project, job string) (string, int, string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	st, ok := q.state[job]
	if !ok {
		return "gone", 0, "", nil
	}
	if st == "dead" {
		return st, 20, "the app answered 500", nil
	}
	return st, 1, "", nil
}

func (q *fakeQueue) deliveries() []delivery {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]delivery(nil), q.sent...)
}

// notices records what the module alerts the owner about.
type notices struct {
	mu   sync.Mutex
	list []string
}

func (n *notices) Name() string { return "hooks-test-notices" }
func (n *notices) Notify(_ context.Context, subject, _ string) {
	n.mu.Lock()
	n.list = append(n.list, subject)
	n.mu.Unlock()
}
func (n *notices) count() int { n.mu.Lock(); defer n.mu.Unlock(); return len(n.list) }

var alerts = &notices{}

func init() { platform.Register(alerts) }

type harness struct {
	t     *testing.T
	m     *Module
	p     *platform.Platform
	db    *state.DB
	q     *fakeQueue
	owner string
	api   *httptest.Server
	in    *httptest.Server
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	root := t.TempDir()
	db, err := state.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tm := tokens.NewManager(db)
	owner, _, _ := tm.Bootstrap(context.Background())
	sec, err := platform.OpenSecrets(db, root)
	if err != nil {
		t.Fatal(err)
	}
	p := &platform.Platform{DB: db, Tokens: tm, Engine: change.NewEngine(db), Secrets: sec, Home: root, DataRoot: root, Domain: "box.test",
		PublicURL: "https://dashboard.box.test", Log: slog.New(slog.DiscardHandler)}
	st, err := openStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	q := &fakeQueue{state: map[string]string{}}
	*mod = Module{inline: true, deliver: q}
	mod.setup(p, st)
	t.Cleanup(func() { st.close(); *mod = Module{} })
	h := &harness{t: t, m: mod, p: p, db: db, q: q, owner: owner}
	h.in = httptest.NewServer(Handler())
	t.Cleanup(h.in.Close)
	h.api = httptest.NewServer(api.New(api.Deps{DB: db, Engine: p.Engine, Tokens: tm, Platform: p}).Handler())
	t.Cleanup(h.api.Close)
	return h
}

func (h *harness) apply(raw string) {
	h.t.Helper()
	ctx := context.Background()
	m, err := manifest.Parse([]byte(raw))
	if err != nil {
		h.t.Fatal(err)
	}
	res, err := change.Resources(m)
	if err != nil {
		h.t.Fatal(err)
	}
	plan, err := h.p.Engine.Plan(ctx, m.Project, res)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.p.Engine.Apply(ctx, change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "test"},
		Authorize: func(*change.Plan) error { return nil }}); err != nil {
		h.t.Fatal(err)
	}
	h.m.forgetClaims()
}

func (h *harness) call(method, path string, body any, into any) int {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.api.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+h.owner)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if into != nil && json.Unmarshal(b, into) != nil {
		h.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
	}
	return res.StatusCode
}

func (h *harness) ok(method, path string, body any, into any) {
	h.t.Helper()
	var raw json.RawMessage
	if code := h.call(method, path, body, &raw); code/100 != 2 {
		h.t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	if into != nil {
		_ = json.Unmarshal(raw, into)
	}
}

func (h *harness) post(source string, body []byte, hdr http.Header) (int, map[string]any) {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.in.URL+IngressPath+source, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (h *harness) events(source, status string) []EventInfo {
	h.t.Helper()
	var out []EventInfo
	h.ok(http.MethodGet, "/v1/hooks/sources/"+source+"/events?status="+status, nil, &out)
	return out
}

func (h *harness) event(id string) EventDetail {
	h.t.Helper()
	var out EventDetail
	h.ok(http.MethodGet, "/v1/hooks/events/"+id, nil, &out)
	return out
}

// ---- project sources ----

func TestProjectSource(t *testing.T) {
	h := newHarness(t)
	h.apply(`{"project":"shop","apps":{"web":{}},"hooks":{"github":{"verify":"github","path":"/api/github/"}}}`)
	body := []byte(`{"action":"opened","issue":{"number":7}}`)
	hdr := http.Header{}
	hdr.Set("X-GitHub-Event", "issues")
	hdr.Set("X-GitHub-Delivery", "d-1")
	hdr.Set("X-Hub-Signature-256", signGitHub(body, "gh-secret"))

	// No secret yet: 503, so GitHub retries once it is set.
	if code, _ := h.post("shop.github", body, hdr); code != http.StatusServiceUnavailable {
		t.Fatalf("no secret: %d", code)
	}
	var si SourceInfo
	h.ok(http.MethodPut, "/v1/hooks/sources/shop.github/secret", map[string]string{"value": "gh-secret"}, &si)
	if !si.SecretSet || si.URL != "https://dashboard.box.test/_tiffin/hooks/shop.github" || si.Kind != "project" {
		t.Fatalf("source %+v", si)
	}
	raw, _ := json.Marshal(si)
	if bytes.Contains(raw, []byte("gh-secret")) {
		t.Fatal("the secret was echoed")
	}

	code, out := h.post("shop.github", body, hdr)
	if code != 200 || out["received"] != true {
		t.Fatalf("post: %d %v", code, out)
	}
	// GitHub retries the same delivery: stored and delivered once.
	if code, out := h.post("shop.github", body, hdr); code != 200 || out["duplicate"] != true {
		t.Fatalf("retry: %d %v", code, out)
	}
	ds := h.q.deliveries()
	if len(ds) != 1 {
		t.Fatalf("deliveries %+v", ds)
	}
	d := ds[0]
	if d.project != "shop" || d.app != "web" || d.path != "/api/github/" || d.payload.Source != "shop.github" || d.payload.Provider != "github" ||
		d.payload.EventID != "d-1" || d.payload.Type != "issues.opened" || d.payload.Routing.Via != "source" || d.payload.ID != out["id"] ||
		!bytes.Equal(d.payload.Event, body) || d.payload.ReceivedAt.IsZero() {
		t.Fatalf("delivery %+v", d)
	}
	ev := h.event(d.payload.ID)
	if ev.Status != StatusQueued || ev.Job != "job_1" || ev.Headers["X-Github-Event"] != "issues" || ev.Headers["X-Hub-Signature-256"] != "" {
		t.Fatalf("event %+v", ev)
	}
	// A dead-lettered delivery shows as failed; replay delivers it anew,
	// and reads catch up with the queue.
	h.q.state["job_1"] = "dead"
	if ev := h.event(d.payload.ID); ev.Status != StatusFailed || ev.Error == "" || ev.Attempts != 20 {
		t.Fatalf("dead %+v", ev)
	}
	var re EventInfo
	h.ok(http.MethodPost, "/v1/hooks/events/"+d.payload.ID+"/replay", nil, &re)
	if re.Status != StatusQueued || re.Job != "job_2" || len(h.q.deliveries()) != 2 || h.q.deliveries()[1].payload.ID != d.payload.ID {
		t.Fatalf("replay %+v", re)
	}
	h.q.state["job_2"] = "completed"
	if ev := h.event(d.payload.ID); ev.Status != StatusDelivered || ev.Attempts != 1 || ev.Error != "" {
		t.Fatalf("after delivery %+v", ev)
	}

	// Refusals.
	bad := hdr.Clone()
	bad.Set("X-GitHub-Delivery", "d-2")
	if code, _ := h.post("shop.github", []byte(`{"action":"closed"}`), bad); code != http.StatusBadRequest {
		t.Fatalf("tampered: %d", code)
	}
	if code, _ := h.post("shop.nope", body, hdr); code != http.StatusNotFound {
		t.Fatalf("unknown source: %d", code)
	}
	if res, _ := http.Get(h.in.URL + IngressPath + "shop.github"); res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", res.StatusCode)
	}
	big := bytes.Repeat([]byte("a"), maxBody+1)
	if code, _ := h.post("shop.github", big, hdr); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("big: %d", code)
	}
	notJSON := []byte("payload=%7B%7D")
	nj := hdr.Clone()
	nj.Set("X-GitHub-Delivery", "d-3")
	nj.Set("X-Hub-Signature-256", signGitHub(notJSON, "gh-secret"))
	if code, _ := h.post("shop.github", notJSON, nj); code != http.StatusBadRequest {
		t.Fatalf("form body: %d", code)
	}

	// A hook without a path is routed for the box alone.
	h.apply(`{"project":"shop","apps":{"web":{}},"hooks":{"github":{"verify":"github"}}}`)
	hdr.Set("X-GitHub-Delivery", "d-4")
	if code, out := h.post("shop.github", body, hdr); code != 200 || h.event(out["id"].(string)).Status != StatusRouted || len(h.q.deliveries()) != 2 {
		t.Fatalf("no path: %d %v", code, out)
	}
}

// ---- shared sources ----

func TestSharedSourceRouting(t *testing.T) {
	h := newHarness(t)
	var si SourceInfo
	h.ok(http.MethodPost, "/v1/hooks/sources", map[string]string{"name": "mail", "verify": "standard", "routeBy": "data.tags.app"}, &si)
	if si.Kind != "shared" || si.SecretSet || len(si.Hints) == 0 {
		t.Fatalf("created %+v", si)
	}
	if code := h.call(http.MethodPost, "/v1/hooks/sources", map[string]string{"name": "mail", "verify": "standard"}, nil); code != http.StatusConflict {
		t.Fatalf("twice: %d", code)
	}
	if code := h.call(http.MethodPost, "/v1/hooks/sources", map[string]string{"name": "x", "verify": "stripe", "routeBy": "a.b"}, nil); code != 422 {
		t.Fatalf("stripe with routeBy: %d", code)
	}
	if code := h.call(http.MethodPut, "/v1/hooks/sources/mail/secret", map[string]string{"value": "not-whsec"}, nil); code != 422 {
		t.Fatalf("bad standard secret: %d", code)
	}
	h.ok(http.MethodPut, "/v1/hooks/sources/mail/secret", map[string]string{"value": standardSecret}, nil)
	h.apply(`{"project":"alpha","apps":{"web":{}},"hooks":{"mail":{"source":"mail","path":"/api/mail/"}}}`)
	h.apply(`{"project":"beta","apps":{"api":{}},"hooks":{"mail":{"source":"mail","match":"bee","path":"/hooks/mail/"}}}`)

	send := func(id, app string) (int, map[string]any) {
		body := []byte(fmt.Sprintf(`{"type":"email.delivered","data":{"tags":{"app":%q}}}`, app))
		return h.post("mail", body, signStandard(body, id, standardSecret, time.Now()))
	}
	if code, out := send("msg_1", "alpha"); code != 200 || out["received"] != true {
		t.Fatalf("alpha: %d %v", code, out)
	}
	send("msg_2", "bee")
	if code, out := send("msg_2", "bee"); code != 200 || out["duplicate"] != true {
		t.Fatalf("dedupe: %d %v", code, out)
	}
	_, out := send("msg_3", "zed")
	unrouted := out["id"].(string)
	ds := h.q.deliveries()
	if len(ds) != 2 || ds[0].project != "alpha" || ds[0].path != "/api/mail/" || ds[0].payload.Routing.Key != "alpha" || ds[0].payload.Routing.Via != "data.tags.app" ||
		ds[0].payload.Type != "email.delivered" || ds[1].project != "beta" || ds[1].app != "api" || ds[1].payload.Routing.Key != "bee" {
		t.Fatalf("deliveries %+v", ds)
	}
	// The unrouted one is kept, listed and alerted on (once a day).
	before := alerts.count()
	list := h.events("mail", StatusUnrouted)
	if len(list) != 1 || list[0].ID != unrouted || list[0].RouteKey != "zed" || !strings.Contains(list[0].Error, "zed") {
		t.Fatalf("unrouted %+v", list)
	}
	if before == 0 {
		t.Fatal("no alert for an unrouted event")
	}
	send("msg_4", "zed")
	if alerts.count() != before {
		t.Fatal("a second alert within a day")
	}
	// A project takes the key; replay routes it.
	h.apply(`{"project":"gamma","apps":{"web":{}},"hooks":{"mail":{"source":"mail","match":"zed","path":"/m/"}}}`)
	var re EventInfo
	h.ok(http.MethodPost, "/v1/hooks/events/"+unrouted+"/replay", nil, &re)
	if re.Status != StatusQueued || re.Project != "gamma" || h.q.deliveries()[2].project != "gamma" {
		t.Fatalf("replay %+v", re)
	}
	// Status counts; the source cannot be deleted while projects take it.
	var st Status
	h.ok(http.MethodGet, "/v1/hooks/status", nil, &st)
	if st.Ingress != "https://dashboard.box.test/_tiffin/hooks/<source>" || len(st.Sources) != 1 || st.Totals[StatusQueued] != 3 || st.Totals[StatusUnrouted] != 1 ||
		len(st.Sources[0].Takers) != 3 || st.Sources[0].LastEventAt == nil {
		t.Fatalf("status %+v", st)
	}
	if code := h.call(http.MethodDelete, "/v1/hooks/sources/mail", nil, nil); code != http.StatusConflict {
		t.Fatalf("delete in use: %d", code)
	}

	// A project's key reads its own share of the shared source, and nothing else.
	ctx := context.Background()
	owner, err := h.p.Tokens.Authenticate(ctx, h.owner)
	if err != nil {
		t.Fatal(err)
	}
	alphaKey, _, err := h.p.Tokens.Create(ctx, owner, tokens.CreateRequest{Name: "alpha-agent", Scopes: []tokens.Scope{tokens.ScopeRead}, Projects: []string{"alpha"}})
	if err != nil {
		t.Fatal(err)
	}
	as := func(path string) (int, []EventInfo) {
		req, _ := http.NewRequest(http.MethodGet, h.api.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+alphaKey)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out []EventInfo
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	if code, list := as("/v1/hooks/sources/mail/events?project=alpha"); code != 200 || len(list) != 1 || list[0].Project != "alpha" {
		t.Fatalf("alpha's share: %d %+v", code, list)
	}
	if code, _ := as("/v1/hooks/sources/mail/events"); code != http.StatusForbidden {
		t.Fatalf("whole shared source with a project key: %d", code)
	}
	if code, _ := as("/v1/hooks/sources/mail/events?project=beta"); code != http.StatusForbidden {
		t.Fatalf("another project's share: %d", code)
	}
	var beta []EventInfo
	h.ok(http.MethodGet, "/v1/hooks/sources/mail/events?project=beta", nil, &beta)
	if len(beta) != 1 || beta[0].Project != "beta" {
		t.Fatalf("owner, beta's share: %+v", beta)
	}
}

func TestCheckPlan(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.apply(`{"project":"alpha","apps":{"web":{}},"hooks":{"pay":{"source":"pay","products":["prod_a"]}}}`)
	desired := func(raw string) map[string]change.Resource {
		m, err := manifest.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		res, _ := change.Resources(m)
		out := map[string]change.Resource{}
		for _, r := range res {
			out[r.Address] = r
		}
		return out
	}
	for raw, want := range map[string]string{
		`{"project":"beta","apps":{"web":{}},"hooks":{"pay":{"source":"pay","match":"alpha"}}}`:                 `already takes`,
		`{"project":"beta","apps":{"web":{}},"hooks":{"pay":{"source":"pay","products":["prod_a"]}}}`:           `product "prod_a"`,
		`{"project":"beta","apps":{"web":{}},"hooks":{"a":{"source":"pay"},"b":{"source":"pay"}}}`:              `both take`,
		`{"project":"beta","apps":{"web":{}},"hooks":{"pay":{"source":"pay"},"own":{"verify":"github"}}}`:       ``,
		`{"project":"alpha","apps":{"web":{}},"hooks":{"pay":{"source":"pay","products":["prod_a","prod_b"]}}}`: ``,
	} {
		err := h.m.CheckPlan(ctx, h.p, strings.Split(raw, `"`)[3], desired(raw))
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v (want %q)", raw, err, want)
		}
	}
	warn := h.m.PlanWarnings(ctx, h.p, "beta", nil, desired(`{"project":"beta","apps":{"web":{}},"hooks":{"pay":{"source":"pay"},"own":{"verify":"github"}}}`))
	if len(warn) != 2 || !strings.Contains(warn[0], "set-secret beta.own") || !strings.Contains(warn[1], "sources create pay") {
		t.Fatalf("warnings %q", warn)
	}
}

// The queue module is what delivers in production.
var _ hookDeliverer = (*queue.Module)(nil)
