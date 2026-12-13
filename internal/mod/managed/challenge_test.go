package managed

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libdns/libdns"

	"github.com/shiptiffin/tiffin/internal/platform"
)

const answer = "LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0"

// The record certmagic hands a provider for *.shop.shiptiffin.app: the name
// relative to the zone it found.
func challengeRecord(v string) []libdns.Record {
	return []libdns.Record{libdns.TXT{Name: "_acme-challenge.shop", Text: v, TTL: time.Minute}}
}

type call struct{ Auth, BoxID, Op, Value string }

// controlPlane answers /api/box/acme with states in turn (the last one repeats).
func controlPlane(t *testing.T, status int, states ...string) (*httptest.Server, func() []call) {
	t.Helper()
	var mu sync.Mutex
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != challengePath || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var b map[string]string
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		calls = append(calls, call{r.Header.Get("Authorization"), b["boxID"], b["op"], b["value"]})
		n := len(calls)
		mu.Unlock()
		if status != http.StatusOK {
			http.Error(w, "the subscription is not active", status)
			return
		}
		st := states[min(n, len(states))-1]
		if b["op"] == "remove" {
			st = "removed"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"state": st, "error": map[string]string{"failed": "the box was set up again since"}[st]})
	}))
	t.Cleanup(srv.Close)
	return srv, func() []call {
		mu.Lock()
		defer mu.Unlock()
		return append([]call(nil), calls...)
	}
}

func testChallenge(t *testing.T, url string) *challengeDNS {
	t.Helper()
	d, err := newChallengeDNS(testConfig(t, url))
	if err != nil {
		t.Fatal(err)
	}
	d.wait, d.every = 2*time.Second, time.Millisecond
	return d
}

func TestChallengeWaitsUntilPublished(t *testing.T) {
	srv, calls := controlPlane(t, http.StatusOK, "pending", "pending", "live")
	d := testChallenge(t, srv.URL)
	if _, err := d.AppendRecords(context.Background(), "shiptiffin.app.", challengeRecord(answer)); err != nil {
		t.Fatal(err)
	}
	if len(calls()) != 3 {
		t.Fatalf("calls: %+v", calls())
	}
	for _, c := range calls() {
		if c.Auth != "Bearer "+d.licence || c.BoxID != "box_1" || c.Op != "set" || c.Value != answer {
			t.Fatalf("call: %+v", c)
		}
	}
	if _, err := d.DeleteRecords(context.Background(), "shiptiffin.app.", challengeRecord(answer)); err != nil {
		t.Fatal(err)
	}
	all := calls()
	if last := all[len(all)-1]; last.Op != "remove" || last.Value != answer {
		t.Fatalf("remove: %+v", last)
	}
}

func TestChallengeFailures(t *testing.T) {
	ctx := context.Background()
	srv, _ := controlPlane(t, http.StatusOK, "pending", "failed")
	if _, err := testChallenge(t, srv.URL).AppendRecords(ctx, "shiptiffin.app.", challengeRecord(answer)); err == nil || !strings.Contains(err.Error(), "set up again") {
		t.Fatalf("a failed answer: %v", err)
	}
	srv, _ = controlPlane(t, http.StatusPaymentRequired)
	if _, err := testChallenge(t, srv.URL).AppendRecords(ctx, "shiptiffin.app.", challengeRecord(answer)); err == nil || !strings.Contains(err.Error(), "subscription is not active") {
		t.Fatalf("a refusal: %v", err)
	}
	srv, calls := controlPlane(t, http.StatusOK, "pending")
	d := testChallenge(t, srv.URL)
	d.wait = 150 * time.Millisecond
	if _, err := d.AppendRecords(ctx, "shiptiffin.app.", challengeRecord(answer)); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("never published: %v", err)
	}
	if len(calls()) < 2 {
		t.Fatal("it did not ask again while waiting")
	}
}

// The provider publishes one thing: the certificate answer of the box's own name.
func TestChallengeServesOnlyItsOwnName(t *testing.T) {
	srv, calls := controlPlane(t, http.StatusOK, "live")
	d := testChallenge(t, srv.URL)
	ctx := context.Background()
	for name, recs := range map[string][]libdns.Record{
		"another box":      {libdns.TXT{Name: "_acme-challenge.cafe", Text: answer}},
		"the box's name":   {libdns.TXT{Name: "shop", Text: answer}},
		"a deeper name":    {libdns.TXT{Name: "_acme-challenge.x.shop", Text: answer}},
		"the zone itself":  {libdns.TXT{Name: "_acme-challenge", Text: answer}},
		"an address":       {libdns.RR{Name: "_acme-challenge.shop", Type: "A", Data: "203.0.113.5"}},
		"not an answer":    {libdns.TXT{Name: "_acme-challenge.shop", Text: "v=spf1 -all"}},
		"one bad of a set": {libdns.TXT{Name: "_acme-challenge.shop", Text: answer}, libdns.TXT{Name: "_acme-challenge.cafe", Text: answer}},
	} {
		if _, err := d.AppendRecords(ctx, "shiptiffin.app.", recs); err == nil {
			t.Errorf("%s: published", name)
		}
		if _, err := d.DeleteRecords(ctx, "shiptiffin.app.", recs); err == nil {
			t.Errorf("%s: removed", name)
		}
	}
	if _, err := d.AppendRecords(ctx, "example.com.", challengeRecord(answer)); err == nil {
		t.Error("published in another zone")
	}
	if len(calls()) != 0 {
		t.Fatalf("the control plane was asked: %+v", calls())
	}
}

func TestChallengeOnlyWhileTheSubscriptionIsOn(t *testing.T) {
	d := testChallenge(t, "https://shiptiffin.com")
	now := time.Now()
	for _, tc := range []struct {
		name   string
		domain string
		st     platform.ManagedState
		want   bool
	}{
		{"a new box, before its first check-in", "shop.shiptiffin.app", platform.ManagedState{}, true},
		{"active", "Shop.ShipTiffin.app.", platform.ManagedState{LastAnswerAt: now, Active: true}, true},
		{"the control plane is unreachable, last answer active", "shop.shiptiffin.app", platform.ManagedState{LastAnswerAt: now, Active: true, Error: "timeout"}, true},
		{"not active", "shop.shiptiffin.app", platform.ManagedState{LastAnswerAt: now}, false},
		{"its own domain", "shop.example.com", platform.ManagedState{LastAnswerAt: now, Active: true}, false},
		{"another box's name", "cafe.shiptiffin.app", platform.ManagedState{}, false},
		{"a name above it", "shiptiffin.app", platform.ManagedState{}, false},
	} {
		if got := d.serving(tc.domain, tc.st) != nil; got != tc.want {
			t.Errorf("%s: serving = %v, want %v", tc.name, got, tc.want)
		}
	}
	var none *challengeDNS
	if none.serving("shop.shiptiffin.app", platform.ManagedState{}) != nil {
		t.Error("a box that is not managed has no provider")
	}
}

// The edge names a provider by its settings: they must be stable and must
// not carry the licence.
func TestChallengeIdentity(t *testing.T) {
	d := testChallenge(t, "https://shiptiffin.com/")
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"controlPlane":"https://shiptiffin.com","boxID":"box_1","domain":"shop.shiptiffin.app"}` {
		t.Fatalf("identity: %s", raw)
	}
}

// The control plane knows a box by its IPv4 address: the box never asks over IPv6.
func TestControlClientUsesIPv4(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback here")
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})}}
	srv.Start()
	defer srv.Close()
	if res, err := controlClient().Get(srv.URL); err == nil {
		res.Body.Close()
		t.Fatal("reached an IPv6-only server")
	}
	v4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer v4.Close()
	res, err := controlClient().Get(v4.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
}
