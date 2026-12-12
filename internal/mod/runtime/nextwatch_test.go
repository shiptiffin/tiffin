package runtime

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
)

func TestInVulnerableRange(t *testing.T) {
	for _, c := range []struct {
		v, rng string
		want   bool
	}{
		{"16.3.1", ">= 16.0.0, < 16.4.1", true},
		{"16.0.0", ">= 16.0.0, < 16.4.1", true},
		{"16.4.1", ">= 16.0.0, < 16.4.1", false},
		{"15.9.0", ">= 16.0.0, < 16.4.1", false},
		{"16.4.1-canary.3", "< 16.4.1", true}, // a prerelease sorts before its release
		{"16.4.1-canary.3", ">= 16.4.1", false},
		{"16.5.0-canary.46", ">= 16.0.0, < 16.4.1", false},
		{"13.5.1", "<= 13.5.1", true},
		{"13.5.2", "<= 13.5.1", false},
		{"14.1.0", "= 14.1.0", true},
		{"14.1.1", "= 14.1.0", false},
		{"14.1.0", "14.1.0", true},
		{"15.0.0", "> 14.0.0", true},
		{"16.3.1", "nonsense", false},
		{"16.3.1", "", false},
	} {
		if got := inVulnerableRange(semver.MustParse(c.v), c.rng); got != c.want {
			t.Errorf("%s in %q = %v", c.v, c.rng, got)
		}
	}
}

func TestMatchAdvisories(t *testing.T) {
	advs := []nextAdvisory{
		{ID: "GHSA-b", Range: ">= 16.0.0, < 16.4.1", Patched: "16.4.1"},
		{ID: "GHSA-b", Range: ">= 15.0.0, < 15.5.9", Patched: "15.5.9"}, // one advisory, several ranges
		{ID: "GHSA-a", Range: ">= 16.0.0, < 16.3.5", Patched: "16.3.5"},
		{ID: "GHSA-c", Range: "< 14.0.0", Patched: "14.0.0"},
	}
	ids, fixed := matchAdvisories(advs, semver.MustParse("16.3.1"))
	if strings.Join(ids, ",") != "GHSA-a,GHSA-b" || fixed != "16.4.1" {
		t.Errorf("16.3.1: %v %q", ids, fixed)
	}
	ids, fixed = matchAdvisories(advs, semver.MustParse("15.1.0"))
	if strings.Join(ids, ",") != "GHSA-b" || fixed != "15.5.9" {
		t.Errorf("15.1.0: %v %q", ids, fixed)
	}
	if ids, _ := matchAdvisories(advs, semver.MustParse("16.5.0")); len(ids) != 0 {
		t.Errorf("16.5.0: %v", ids)
	}
}

// fakeNet serves npm's latest and two pages of advisories.
type fakeNet struct {
	npm, gh         *httptest.Server
	npmHits, ghHits atomic.Int32
	down            atomic.Bool
}

func newFakeNet(t *testing.T, latest string) *fakeNet {
	f := &fakeNet{}
	f.npm = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.npmHits.Add(1)
		if f.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `{"version":%q}`, latest)
	}))
	f.gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.ghHits.Add(1)
		if f.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("User-Agent") == "" || strings.Contains(r.Header.Get("User-Agent"), "@") {
			t.Errorf("User-Agent %q", r.Header.Get("User-Agent"))
		}
		if r.URL.Query().Get("page") == "2" {
			fmt.Fprint(w, `[{"ghsa_id":"GHSA-old","vulnerabilities":[{"package":{"name":"next"},"vulnerable_version_range":"< 15.5.9","first_patched_version":"15.5.9"}]},
				{"ghsa_id":"GHSA-other","vulnerabilities":[{"package":{"name":"not-next"},"vulnerable_version_range":"< 99.0.0","first_patched_version":null}]}]`)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s/advisories?page=2>; rel="next"`, f.gh.URL))
		fmt.Fprint(w, `[{"ghsa_id":"GHSA-new","vulnerabilities":[{"package":{"name":"next"},"vulnerable_version_range":">= 16.0.0, < 16.4.1","first_patched_version":"16.4.1"}]},
			{"ghsa_id":"GHSA-gone","withdrawn_at":"2026-01-01T00:00:00Z","vulnerabilities":[{"package":{"name":"next"},"vulnerable_version_range":"< 99.0.0","first_patched_version":null}]}]`)
	}))
	t.Cleanup(func() { f.npm.Close(); f.gh.Close() })
	return f
}

func (f *fakeNet) watch(now *time.Time) *nextWatch {
	return &nextWatch{NPM: f.npm.URL, GitHub: f.gh.URL + "/advisories", Now: func() time.Time { return *now }}
}

func TestNextWatchFetchAndCache(t *testing.T) {
	f := newFakeNet(t, "16.5.0")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	w := f.watch(&now)
	d := w.get(t.Context())
	if d == nil || d.Latest != "16.5.0" || !d.HaveAdv {
		t.Fatalf("%+v", d)
	}
	// Pagination followed; withdrawn and other packages dropped.
	if len(d.Advisories) != 2 || d.Advisories[0].ID != "GHSA-new" || d.Advisories[1].ID != "GHSA-old" {
		t.Errorf("advisories %+v", d.Advisories)
	}
	if f.ghHits.Load() != 2 || f.npmHits.Load() != 1 {
		t.Errorf("hits gh=%d npm=%d", f.ghHits.Load(), f.npmHits.Load())
	}
	// Within the TTL: cached.
	now = now.Add(11 * time.Hour)
	w.get(t.Context())
	if f.ghHits.Load() != 2 || f.npmHits.Load() != 1 {
		t.Errorf("refetched inside the TTL: gh=%d npm=%d", f.ghHits.Load(), f.npmHits.Load())
	}
	// Past it: the stale data comes back at once and a refresh follows.
	now = now.Add(2 * time.Hour)
	f.down.Store(true)
	if d := w.get(t.Context()); d == nil || d.Latest != "16.5.0" {
		t.Fatalf("stale %+v", d)
	}
	w.wg.Wait()
	// The refresh failed: the old data stays, and no retry for a while.
	if d := w.get(t.Context()); d == nil || d.Latest != "16.5.0" || !d.HaveAdv {
		t.Fatalf("after failed refresh %+v", d)
	}
	hits := f.npmHits.Load()
	w.get(t.Context())
	w.wg.Wait()
	if f.npmHits.Load() != hits {
		t.Error("retried inside the retry delay")
	}
	now = now.Add(20 * time.Minute)
	f.down.Store(false)
	w.get(t.Context())
	w.wg.Wait()
	if d := w.get(t.Context()); d == nil || !d.At.Equal(now) {
		t.Errorf("not refreshed: %+v", d)
	}
}

func TestNextWatchUnreachable(t *testing.T) {
	f := newFakeNet(t, "16.5.0")
	f.down.Store(true)
	now := time.Now()
	w := f.watch(&now)
	if d := w.get(t.Context()); d != nil {
		t.Fatalf("%+v", d)
	}
	// GitHub alone failing keeps npm's answer and no advisory list.
	f2 := newFakeNet(t, "16.5.0")
	w2 := f2.watch(&now)
	w2.GitHub = "http://127.0.0.1:1"
	if d := w2.get(t.Context()); d == nil || d.Latest != "16.5.0" || d.HaveAdv {
		t.Fatalf("%+v", d)
	}
}

func testTable(t *testing.T) nextSecurityTable {
	tab, err := loadNextSecurity([]byte(`{"asOf":"2026-11-09","url":"https://nextjs.org/blog/x","lines":[
		{"major":16,"patched":"16.4.5"},{"major":15,"patched":"15.5.29","securityUntil":"2027-01-31"}],
		"proxyFraming":{"advisory":"GHSA-x","fixed":[{"major":16,"version":"16.4.5"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	return tab
}

func TestNextCheck(t *testing.T) {
	tab := testTable(t)
	now := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	data := &nextData{Latest: "16.5.0", HaveAdv: true, Advisories: []nextAdvisory{
		{ID: "GHSA-new", Range: ">= 16.0.0, < 16.4.1", Patched: "16.4.1"}}}

	if c := nextCheck(nil, data, tab, nil, now); c != nil {
		t.Errorf("no apps: %+v", c)
	}
	// An advisory fails the check and names id and fix.
	c := nextCheck([]nextApp{{"crisphours/web", "16.3.1"}, {"b/web", "16.4.6"}, {"c/web", "16.5.0"}}, data, tab, nil, now)
	if c.OK || !strings.Contains(c.Detail, "crisphours/web on Next.js 16.3.1: GHSA-new (fixed in 16.4.1)") ||
		!strings.Contains(c.Detail, "1 app behind Next.js 16.5.0: b/web 16.4.6") {
		t.Errorf("%+v", c)
	}
	// Behind but safe: ok, and says so. An older major names its major.
	c = nextCheck([]nextApp{{"a/web", "16.4.5"}, {"b/web", "16.4.6"}, {"z/web", "15.5.30"}, {"y/web", "16.5.1-canary.2"}}, data, tab, nil, now)
	if !c.OK || c.Detail != "3 apps behind Next.js 16.5.0: a/web 16.4.5, b/web 16.4.6, z/web 15.5.30 (Next.js 15)" {
		t.Errorf("%+v", c)
	}
	// All current.
	c = nextCheck([]nextApp{{"a/web", "16.5.0"}}, data, tab, nil, now)
	if !c.OK || strings.Contains(c.Detail, "behind") {
		t.Errorf("%+v", c)
	}
	// No GitHub data: the embedded table decides; no npm data: nothing is "behind".
	c = nextCheck([]nextApp{{"a/web", "16.4.4"}, {"b/web", "16.4.5"}}, nil, tab, nil, now)
	if c.OK || !strings.Contains(c.Detail, "a/web on Next.js 16.4.4") || strings.Contains(c.Detail, "b/web") || strings.Contains(c.Detail, "behind") {
		t.Errorf("%+v", c)
	}
	// Several advisories: three ids and a count.
	many := &nextData{HaveAdv: true}
	for i := 0; i < 5; i++ {
		many.Advisories = append(many.Advisories, nextAdvisory{ID: fmt.Sprintf("GHSA-%d", i), Range: "< 17.0.0", Patched: "16.9.0"})
	}
	c = nextCheck([]nextApp{{"a/web", "16.1.0"}}, many, tab, nil, now)
	if !strings.Contains(c.Detail, "GHSA-0, GHSA-1, GHSA-2 and 2 more (fixed in 16.9.0)") {
		t.Errorf("%+v", c)
	}
}

// The status check reads each live deploy's recorded next version.
func TestNextWatchStatusCheck(t *testing.T) {
	h := newHarness(t)
	if c := h.check("nextjs"); c != nil {
		t.Fatalf("no Next.js app, yet a check: %+v", c)
	}
	d := h.deploy("api", "", map[string]string{"index.ts": "v1"})
	d.NextVersion = "16.3.1"
	if err := h.r.st.putDeploy(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	f := newFakeNet(t, "16.5.0")
	now := time.Now()
	h.r.nextw = *f.watch(&now)
	c := h.check("nextjs")
	if c == nil || c.OK || !strings.Contains(c.Detail, "shop/api on Next.js 16.3.1: GHSA-new (fixed in 16.4.1)") {
		t.Fatalf("%+v", c)
	}
	// GitHub down on a fresh box: the embedded table answers.
	h.r.nextw = nextWatch{NPM: f.npm.URL, GitHub: "http://127.0.0.1:1/advisories"}
	if c := h.check("nextjs"); c == nil || c.OK || !strings.Contains(c.Detail, "shop/api on Next.js 16.3.1") {
		t.Fatalf("fallback: %+v", c)
	}
}
