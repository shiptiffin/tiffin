package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
)

// busySite fills the SQLite files of root with a few months of two projects,
// and one that was deleted since.
func busySite(t *testing.T, h *revHarness, root string) {
	t.Helper()
	ctx := context.Background()
	st, err := OpenSQLite(filepath.Join(root, "analytics", "analytics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	at, err := openAttrStore(filepath.Join(root, "analytics", "attribution.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer at.close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	pick := func(l ...string) string { return l[r.IntN(len(l))] }
	now := time.Now().UTC().Truncate(time.Hour)
	for _, project := range []string{"shop", "blog", "gone"} {
		var evs []Event
		for i := range 1500 {
			begin := now.Add(-time.Duration(r.IntN(150*24*3600)) * time.Second)
			person := ""
			if i%5 == 0 {
				person = fmt.Sprintf("%s-p%d", project, r.IntN(90))
			}
			e := Event{Project: project, App: pick("web", "web", "docs"), Host: project + ".test", Visitor: int64(r.IntN(700)) - 350, Session: r.Int64(), Person: person,
				Country: pick("US", "DE", "", "PK"), Browser: pick("Chrome", "Mobile Safari", "Firefox"), OS: pick("Android", "iOS", "Mac OS X", ""), Device: pick("desktop", "mobile", "tablet"), Src: "edge"}
			src := [][5]string{{}, {"Google", "google.com"}, {"Reddit", "reddit.com"}, {"news", "", "news", "email", "launch"}, {"Zeitung ü", "zeitung.de"}}[r.IntN(5)]
			for n := range 1 + r.IntN(5) {
				if n == 2 && person != "" && i%10 == 0 { // a private window beside the usual one
					e.Person = fmt.Sprintf("%s-q%d", project, r.IntN(30))
				}
				e.TS = begin.Add(time.Duration(n*r.IntN(400)) * time.Second)
				e.Kind, e.Name, e.Props = "pageview", "pageview", ""
				e.Path = pick("/", "/pricing", "/a", "/B", "/é", "/docs/start")
				e.RefSource, e.RefHost, e.UTMSource, e.UTMMedium, e.UTMCamp = "", "", "", "", ""
				if n == 0 {
					e.RefSource, e.RefHost, e.UTMSource, e.UTMMedium, e.UTMCamp = src[0], src[1], src[2], src[3], src[4]
				}
				evs = append(evs, e)
				if r.IntN(3) == 0 {
					e.Kind, e.Name, e.Props, e.Src = "event", pick("trial_started", "Zoom", "checkout"), fmt.Sprintf(`{"plan":"%s","n":1.5,"seat":"s%d"}`, pick("a", "b"), r.IntN(60)), "script"
					e.TS = e.TS.Add(time.Second)
					evs = append(evs, e)
					e.Src = "edge"
				}
			}
		}
		must(st.Insert(ctx, evs))
		for i := range 155 {
			for _, app := range []string{"web", "docs"} {
				must(st.Rollup(ctx, project, app, dayOf(now.AddDate(0, 0, -i))))
			}
		}
		for i := range 60 {
			must(st.AddVitals(ctx, []VitalCount{{Project: project, App: "web", Day: dayOf(now.AddDate(0, 0, -i)), Path: pick("/", "/a"), Metric: pick("LCP", "CLS", "INP"), Bucket: r.IntN(30), N: int64(1 + r.IntN(9))}}))
		}
		_, err := st.Key(ctx, project, "web")
		must(err)

		touch := func() Touch {
			e := evs[r.IntN(len(evs))]
			return Touch{Session: e.Session, At: e.TS.Truncate(time.Millisecond), Source: e.RefSource, RefHost: e.RefHost, UTMSource: e.UTMSource, Landing: e.Path, Country: e.Country}
		}
		for i := range 80 {
			v := touch()
			v.Session = 0
			must(at.putFirstVisit(ctx, project, fmt.Sprintf("%s-p%d", project, i), v))
		}
		for i := range 40 {
			v, f := touch(), touch()
			f.Session = 0
			s := Signup{UserID: fmt.Sprintf("u_%d", i), At: v.At, App: "web", Matched: "visit", Visit: v}
			if i%3 == 0 {
				s.First = &f
			}
			if i%7 == 0 {
				s.Matched, s.Visit = "none", Touch{}
			}
			must(at.putSignup(ctx, project, s))
		}
		must(at.putCheckout(ctx, project, "cs_1", touch(), now))
		for i := range 120 {
			when := now.Add(-time.Duration(r.IntN(300*24)) * time.Hour)
			p := payment{ID: fmt.Sprintf("ch_%d", i), Provider: providerStripe, Kind: kindPayment, At: when, Amount: int64(500 + r.IntN(9000)), Currency: "usd", AccountCurrency: "usd",
				Status: "succeeded", Customer: fmt.Sprintf("cus_%d", i%50), Invoice: fmt.Sprintf("in_%d", i), RefUser: "u_1"}
			p.AccountAmount = p.Amount
			if i%4 == 0 {
				p.Kind, p.BillingReason, p.Subscription = kindRenewal, "subscription_cycle", fmt.Sprintf("sub_%d", i%20)
			}
			if i%9 == 0 {
				p.Currency, p.AccountAmount = "eur", p.Amount*11/10
			}
			saved, err := at.putPayment(ctx, project, p)
			must(err)
			switch i % 3 {
			case 0:
				saved.UserID, saved.MatchedBy, saved.FirstFrom, saved.First, saved.LastFrom, saved.Last = fmt.Sprintf("u_%d", i%40), "reference", "visit", touch(), "visit", touch()
				must(at.setMatch(ctx, project, saved))
			case 1:
				saved.Unmatched = "no account has this email"
				must(at.setMatch(ctx, project, saved))
			}
			must(at.putItems(ctx, project, itemInvoice, p.Invoice, []string{fmt.Sprintf("prod_%d", i%4)}))
			if i%10 == 0 {
				parent := saved.ID
				if i == 50 {
					parent = "ch_before_us"
				}
				re, err := at.putPayment(ctx, project, payment{ID: fmt.Sprintf("re_%d", i), Customer: p.Customer, Provider: providerStripe, Kind: kindRefund, At: when.Add(48 * time.Hour), Amount: -300, Currency: p.Currency,
					AccountAmount: -300, AccountCurrency: "usd", Status: "succeeded", Parent: parent})
				must(err)
				if parent == saved.ID { // a refund is credited as its payment
					re.UserID, re.MatchedBy, re.Unmatched, re.FirstFrom, re.First, re.LastFrom, re.Last = saved.UserID, saved.MatchedBy, saved.Unmatched, saved.FirstFrom, saved.First, saved.LastFrom, saved.Last
					must(at.setMatch(ctx, project, re))
				}
			}
		}
		for i := range 20 {
			s := subscription{ID: fmt.Sprintf("sub_%d", i), Customer: fmt.Sprintf("cus_%d", i), Status: pick("active", "active", "canceled", "past_due"), Currency: "usd", Monthly: int64(900 + i),
				Started: now.AddDate(0, -3, 0), Updated: now.Add(-time.Hour)}
			if s.Status == "canceled" {
				s.Ended = now.AddDate(0, 0, -9)
			}
			must(at.putSubscription(ctx, project, s))
			must(at.putItems(ctx, project, itemSub, s.ID, []string{"prod_1", "prod_2"}))
		}
		must(at.putProductName(ctx, project, "prod_1", "Pro plan", true, true))
	}
	for _, p := range []string{"shop", "blog"} {
		applyManifest(t, h.db, `{"project":"`+p+`","apps":{"web":{"routes":["`+p+`"]},"docs":{"routes":["docs-`+p+`"]}},"services":{"analytics":{"attribution":{},"funnel":{"name":"Trial","steps":["page:/","trial_started"]}}}}`)
		must(h.m.putStripeConn(ctx, &stripeConn{Project: p, AccountCurrency: "usd", Catalog: true, ConnectedAt: now}))
	}
}

func TestRehearsal(t *testing.T) {
	if !onPostgres {
		t.Skip("needs Postgres")
	}
	h := newRevHarness(t)
	root := t.TempDir()
	busySite(t, h, root)
	r := h.m.rehearsal(t.Context(), root, pgtest.DSN(t))
	if r.Error != "" || r.Different != 0 {
		t.Fatalf("%s\n%d of %d differ:\n%s", r.Error, r.Different, r.Questions, strings.Join(r.Differences, "\n"))
	}
	if r.Questions < 100 || r.Projects != 2 || r.Rows["analytics.events"] < 5000 || r.Rows["analytics.events, left behind"] == 0 {
		t.Fatalf("%+v", r)
	}
	t.Logf("%d questions in %d s, rows %v", r.Questions, r.Seconds, r.Rows)
	if _, err := os.Stat(filepath.Join(root, "analytics", "rehearsal")); !os.IsNotExist(err) {
		t.Fatal("the copy is still there")
	}
	if _, ok, _ := h.db.KVGet(t.Context(), "platdb", "moved/analytics"); ok {
		t.Fatal("the rehearsal wrote to the platform's state")
	}

	// It fails when the old data can't be moved whole.
	for _, broken := range []string{`UPDATE payments SET status = 'pending' WHERE id = 'ch_5'`} {
		db, err := sql.Open("sqlite3", "file:"+filepath.Join(root, "analytics", "attribution.db"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(broken); err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
	if r := h.m.rehearsal(t.Context(), root, pgtest.DSN(t)); !strings.Contains(r.Error, "ch_5") {
		t.Fatalf("%+v", r)
	}
}

// The comparison sees a single cent, a missing row and a changed name.
func TestDifference(t *testing.T) {
	h := newRevHarness(t)
	root := t.TempDir()
	busySite(t, h, root)
	ctx := t.Context()
	lite := func() (*Module, *sql.DB) {
		dir := t.TempDir()
		for _, f := range []string{"analytics.db", "attribution.db"} {
			b, err := os.ReadFile(filepath.Join(root, "analytics", f))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, f), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		st, err := OpenSQLite(filepath.Join(dir, "analytics.db"))
		if err != nil {
			t.Fatal(err)
		}
		at, err := openAttrStore(filepath.Join(dir, "attribution.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close(); at.close() })
		return h.m.shadow(st, at), at.db
	}
	a, _ := lite()
	for _, q := range []string{"", `UPDATE payments SET account_amount = account_amount + 1 WHERE project = 'shop' AND id = 'ch_7'`, `DELETE FROM payments WHERE project = 'shop' AND id = 'ch_7'`,
		`UPDATE signups SET source = 'X' WHERE project = 'shop'`} {
		b, db := lite()
		if q != "" {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		r := Rehearsal{}
		c := newComparison(a, b, &r)
		c.project(ctx, "shop")
		if (r.Different > 0) != (q != "") {
			t.Errorf("%q: %d differences %v", q, r.Different, r.Differences)
		}
	}
}

// Two apps under one visit number, from before v0.20, become two visits.
func TestMoveSplitsSharedVisits(t *testing.T) {
	if !onPostgres {
		t.Skip("needs Postgres")
	}
	h := newRevHarness(t)
	root := t.TempDir()
	st, err := OpenSQLite(filepath.Join(root, "analytics", "analytics.db"))
	if err != nil {
		t.Fatal(err)
	}
	at, err := openAttrStore(filepath.Join(root, "analytics", "attribution.db"))
	if err != nil {
		t.Fatal(err)
	}
	at.close()
	applyManifest(t, h.db, `{"project":"shop","apps":{"web":{"routes":["shop"]},"docs":{"routes":["docs"]}},"services":{"analytics":{}}}`)
	e := Event{Project: "shop", Kind: "pageview", Name: "pageview", Path: "/", Visitor: 9, Session: 77, Browser: "Chrome", TS: time.Now().Add(-time.Hour)}
	var evs []Event
	for _, app := range []string{"web", "docs"} {
		e.App = app
		evs = append(evs, e)
	}
	if err := st.Insert(t.Context(), evs); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if r := h.m.rehearsal(t.Context(), root, pgtest.DSN(t)); r.Error != "" || r.Rows["analytics.visits"] != 2 || r.Rows["visits given a number of their own"] != 1 {
		t.Fatalf("%+v", r)
	}
}
