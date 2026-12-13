package cloud

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/libdns/cloudflare"

	"github.com/shiptiffin/tiffin/internal/cloud/cftest"
)

const (
	answerA = "LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0"
	answerB = "9jg46WB3rR_AHD-EBXdN7cBkH1WOu0tA3M6fm21mqTI"
)

// txt is a TXT record as the Cloudflare double lists it (quoted, as the API stores it).
func txt(v string) string { return `TXT "` + v + `"` }

// shopBox adds a running, paid box named shop.
func (h *harness) shopBox(id string) {
	h.exec(`insert into cloud_boxes (id, user_id, email, name, status, plan_status, first_paid_at) values ($1, 'u1', 'sam@example.com', 'shop', 'active', 'active', now())`, id)
}

func (h *harness) ask(boxID, value string) int64 {
	h.t.Helper()
	var id int64
	if err := h.store.Pool.QueryRow(context.Background(), `insert into cloud_acme (box_id, generation, value)
		select id, generation, $2 from cloud_boxes where id = $1 returning id`, boxID, value).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func TestChallengePublishedAndRemoved(t *testing.T) {
	h := newHarness(t)
	h.shopBox("box_a")
	ctx := context.Background()
	name := "_acme-challenge.shop.shiptiffin.app"
	h.cf.Add("shiptiffin.app", "A", "shop.shiptiffin.app", "203.0.113.5")

	a, b := h.ask("box_a", answerA), h.ask("box_a", answerB)
	h.w.RunChallenges(ctx)
	if got := h.cf.Records(name); !slices.Equal(got, []string{txt(answerB), txt(answerA)}) && !slices.Equal(got, []string{txt(answerA), txt(answerB)}) {
		t.Fatalf("published: %v", got)
	}
	if st := h.str(`select state from cloud_acme where id = $1`, a); st != "live" {
		t.Fatalf("state %q, want live", st)
	}
	// Publishing again changes nothing: a live answer is not claimed.
	h.w.RunChallenges(ctx)
	if got := h.cf.Records(name); len(got) != 2 {
		t.Fatalf("published twice: %v", got)
	}

	// The box asks for one to go: only that value leaves, and its row with it.
	h.exec(`update cloud_acme set state = 'remove' where id = $1`, a)
	h.w.RunChallenges(ctx)
	if got := h.cf.Records(name); !slices.Equal(got, []string{txt(answerB)}) {
		t.Fatalf("after remove: %v", got)
	}
	if n := h.num(`select count(*) from cloud_acme where id = $1`, a); n != 0 {
		t.Fatal("the removed answer's row stays")
	}
	if got := h.cf.Records("shop.shiptiffin.app"); !slices.Equal(got, []string{"A 203.0.113.5"}) {
		t.Fatalf("the box's address changed: %v", got)
	}

	// An answer nobody removed goes after an hour.
	h.exec(`update cloud_acme set created_at = now() - interval '2 hours' where id = $1`, b)
	h.w.RunChallenges(ctx)
	if got := h.cf.Records(name); len(got) != 0 {
		t.Fatalf("a stale answer stays: %v", got)
	}
	if n := h.num(`select count(*) from cloud_acme`); n != 0 {
		t.Fatal("rows left")
	}
}

func TestChallengeRefused(t *testing.T) {
	for _, tc := range []struct{ name, change, why string }{
		{"killed", `update cloud_boxes set killed_at = now() where id = 'box_a'`, "abuse"},
		{"released", `update cloud_boxes set status = 'released' where id = 'box_a'`, "released"},
		{"unpaid", `update cloud_boxes set plan_status = 'canceled' where id = 'box_a'`, "subscription"},
		{"paused", `update cloud_boxes set extras_paused_at = now() where id = 'box_a'`, "subscription"},
		{"set up again", `update cloud_boxes set generation = generation + 1 where id = 'box_a'`, "set up again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.shopBox("box_a")
			id := h.ask("box_a", answerA)
			h.exec(tc.change)
			h.w.RunChallenges(context.Background())
			if got := h.cf.Records("_acme-challenge.shop.shiptiffin.app"); len(got) != 0 {
				t.Fatalf("published for a box that is %s: %v", tc.name, got)
			}
			if st := h.str(`select state from cloud_acme where id = $1`, id); st != "failed" {
				t.Fatalf("state %q, want failed", st)
			}
			if why := h.str(`select error from cloud_acme where id = $1`, id); !strings.Contains(why, tc.why) {
				t.Fatalf("error %q, want it to mention %q", why, tc.why)
			}
		})
	}
}

// A box asks for its certificate while its setup job still runs.
func TestChallengeDuringSetup(t *testing.T) {
	h := newHarness(t)
	h.shopBox("box_a")
	h.exec(`update cloud_boxes set status = 'provisioning' where id = 'box_a'`)
	h.enqueue("box_a", "dns_set", "", DNSArgs{Reason: "heartbeat"})
	if j, err := h.store.Claim(context.Background(), time.Minute); err != nil || j == nil {
		t.Fatalf("claim: %v %v", j, err)
	}
	h.ask("box_a", answerA)
	h.w.RunChallenges(context.Background())
	if got := h.cf.Records("_acme-challenge.shop.shiptiffin.app"); !slices.Equal(got, []string{txt(answerA)}) {
		t.Fatalf("not published while a job of the box runs: %v", got)
	}
}

// A removal that arrives while the answer is being published wins.
func TestChallengeRemoveBeatsPublish(t *testing.T) {
	h := newHarness(t)
	h.shopBox("box_a")
	ctx := context.Background()
	id := h.ask("box_a", answerA)
	cs, err := h.store.ClaimChallenges(ctx, ChallengeStale, 20)
	if err != nil || len(cs) != 1 || cs[0].State != "wanted" {
		t.Fatalf("claim: %v %v", cs, err)
	}
	if again, _ := h.store.ClaimChallenges(ctx, ChallengeStale, 20); len(again) != 0 {
		t.Fatalf("claimed twice: %v", again)
	}
	h.exec(`update cloud_acme set state = 'remove' where id = $1`, id)
	if err := h.store.ChallengeResult(ctx, id, "live", ""); err != nil {
		t.Fatal(err)
	}
	if st := h.str(`select state from cloud_acme where id = $1`, id); st != "remove" {
		t.Fatalf("state %q: the removal was lost", st)
	}
}

func TestChallengeNames(t *testing.T) {
	cf := cftest.New("shiptiffin.app")
	d := DNS{P: &cloudflare.Provider{APIToken: cftest.Token, HTTPClient: cf.Client()}, Zone: "shiptiffin.app"}
	ctx := context.Background()
	if got := d.ChallengeName("shop"); got != "_acme-challenge.shop.shiptiffin.app" {
		t.Fatal(got)
	}
	for _, bad := range []string{"", "short", answerA + "x", strings.Repeat("a", 42) + ".", `"` + answerA[1:], answerA[:42] + " "} {
		if err := d.SetChallenge(ctx, "shop", bad); err == nil {
			t.Fatalf("%q was published", bad)
		}
	}
	for _, name := range []string{"", "www", "a.b", "*", "shop.evil"} {
		if err := d.SetChallenge(ctx, name, answerA); err == nil {
			t.Fatalf("published for the name %q", name)
		}
	}
	if got := cf.Records("_acme-challenge.shop.shiptiffin.app"); len(got) != 0 {
		t.Fatalf("records: %v", got)
	}
	if err := d.SetChallenge(ctx, "shop", answerA); err != nil {
		t.Fatal(err)
	}
	if err := d.SetChallenge(ctx, "shop", answerA); err != nil {
		t.Fatal(err)
	}
	if got := cf.Records("_acme-challenge.shop.shiptiffin.app"); !slices.Equal(got, []string{txt(answerA)}) {
		t.Fatalf("records: %v", got)
	}
	if err := d.RemoveChallenge(ctx, "shop", answerB); err != nil {
		t.Fatal(err)
	}
	if got := cf.Records("_acme-challenge.shop.shiptiffin.app"); len(got) != 1 {
		t.Fatalf("another answer was removed: %v", got)
	}
}
