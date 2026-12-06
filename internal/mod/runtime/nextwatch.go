package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"

	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/starters"
	"github.com/shiptiffin/tiffin/internal/version"
)

// The box's Next.js check: every app's live deploy that recorded its next
// version (Deploy.NextVersion) is matched against the GitHub Advisory
// Database for npm next (a match fails the check) and npm's latest next (an
// app behind it is only said so). The data is fetched at most every
// nextWatchTTL and kept in memory; a status call never waits for the network
// after the first one, which waits nextWatchFirst at most. With no
// advisory data the embedded table (nextsecurity.json) stands in.

const (
	nextWatchTTL   = 12 * time.Hour
	nextWatchRetry = 15 * time.Minute // after a failed fetch, before the next try
	nextWatchFirst = 3 * time.Second  // what the first status call waits
	nextWatchBG    = 20 * time.Second // a background refresh's whole budget
	advisoryPages  = 5
	advisoriesURL  = "https://api.github.com/advisories?ecosystem=npm&affects=next&per_page=100"
)

// nextAdvisory is one vulnerable range of one advisory for next.
type nextAdvisory struct {
	ID      string `json:"id"`
	Range   string `json:"range"`
	Patched string `json:"patched,omitempty"`
}

// nextData is what the check knows: npm's latest next and the advisories.
type nextData struct {
	Latest     string // "" when npm could not be read
	Advisories []nextAdvisory
	HaveAdv    bool // the advisory list was read (an empty one is a list)
	At         time.Time
}

// nextWatch fetches and caches nextData. The zero value fetches from the
// real npm and GitHub.
type nextWatch struct {
	Client      *http.Client
	NPM, GitHub string // base URLs; "" = the real ones
	Now         func() time.Time

	mu         sync.Mutex
	data       *nextData
	lastTry    time.Time
	refreshing bool
	wg         sync.WaitGroup
}

func (w *nextWatch) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *nextWatch) client() *http.Client {
	if w.Client != nil {
		return w.Client
	}
	return &http.Client{}
}

// get returns the cached data, fetching when there is none (waiting up to
// nextWatchFirst) and refreshing in the background when it is older than the
// TTL. nil: nothing could be fetched yet.
func (w *nextWatch) get(ctx context.Context) *nextData {
	w.mu.Lock()
	d, now := w.data, w.now()
	fresh := d != nil && now.Sub(d.At) < nextWatchTTL
	retry := !w.lastTry.IsZero() && now.Sub(w.lastTry) < nextWatchRetry
	if fresh || retry || w.refreshing {
		w.mu.Unlock()
		return d
	}
	w.refreshing, w.lastTry = true, now
	w.mu.Unlock()

	if d != nil { // stale: answer now, refresh behind it
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			bg, cancel := context.WithTimeout(context.Background(), nextWatchBG)
			defer cancel()
			w.refresh(bg)
		}()
		return d
	}
	fctx, cancel := context.WithTimeout(ctx, nextWatchFirst)
	defer cancel()
	return w.refresh(fctx)
}

// refresh fetches both sources and stores what it got; a source that fails
// keeps the previous value.
func (w *nextWatch) refresh(ctx context.Context) *nextData {
	var latest string
	var adv []nextAdvisory
	var latestErr, advErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		base := w.NPM
		if base == "" {
			base = starters.Registry
		}
		latest, latestErr = starters.NPMLatest(ctx, w.client(), base, "next")
	}()
	go func() {
		defer wg.Done()
		adv, advErr = w.fetchAdvisories(ctx)
	}()
	wg.Wait()

	w.mu.Lock()
	defer w.mu.Unlock()
	w.refreshing = false
	n := nextData{At: w.now()}
	if w.data != nil {
		n = *w.data
	}
	if latestErr == nil {
		n.Latest = latest
	}
	if advErr == nil {
		n.Advisories, n.HaveAdv = adv, true
	}
	if latestErr != nil && advErr != nil {
		return w.data // nothing new; the retry delay applies
	}
	n.At = w.now()
	w.data = &n
	return w.data
}

var nextLinkRe = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// fetchAdvisories reads the GitHub Advisory Database for npm next, following
// pagination (at most advisoryPages pages).
func (w *nextWatch) fetchAdvisories(ctx context.Context) ([]nextAdvisory, error) {
	url := w.GitHub
	if url == "" {
		url = advisoriesURL
	}
	var out []nextAdvisory
	for page := 0; url != "" && page < advisoryPages; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "tiffin/"+version.Version)
		req.Header.Set("Accept", "application/vnd.github+json")
		res, err := w.client().Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GitHub answered %s", res.Status)
		}
		var list []struct {
			ID              string  `json:"ghsa_id"`
			WithdrawnAt     *string `json:"withdrawn_at"`
			Vulnerabilities []struct {
				Package struct {
					Name string `json:"name"`
				} `json:"package"`
				Range   string  `json:"vulnerable_version_range"`
				Patched *string `json:"first_patched_version"`
			} `json:"vulnerabilities"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, err
		}
		for _, a := range list {
			if a.WithdrawnAt != nil {
				continue
			}
			for _, v := range a.Vulnerabilities {
				if v.Package.Name != "next" || v.Range == "" {
					continue
				}
				na := nextAdvisory{ID: a.ID, Range: v.Range}
				if v.Patched != nil {
					na.Patched = *v.Patched
				}
				out = append(out, na)
			}
		}
		url = ""
		if m := nextLinkRe.FindStringSubmatch(res.Header.Get("Link")); m != nil {
			url = m[1]
		}
	}
	return out, nil
}

// inVulnerableRange reports whether version v is in a GitHub range such as
// ">= 16.0.0, < 16.4.1" (comma-separated comparators, all of which hold; a
// bare version means equal). A prerelease sorts before its release, so
// 16.4.1-canary.3 is inside "< 16.4.1" and outside ">= 16.4.1". A range it
// cannot read matches nothing.
func inVulnerableRange(v *semver.Version, rng string) bool {
	parts := strings.Split(rng, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		op := ""
		for _, o := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(p, o) {
				op, p = o, strings.TrimSpace(p[len(o):])
				break
			}
		}
		c, err := semver.NewVersion(p)
		if err != nil {
			return false
		}
		cmp := v.Compare(c)
		ok := false
		switch op {
		case ">=":
			ok = cmp >= 0
		case "<=":
			ok = cmp <= 0
		case ">":
			ok = cmp > 0
		case "<":
			ok = cmp < 0
		default:
			ok = cmp == 0
		}
		if !ok {
			return false
		}
	}
	return len(parts) > 0
}

// matchAdvisories lists the advisories version v is vulnerable to, as
// "GHSA-x" ids in order, and the version that fixes all of them on v's
// major ("" when none does).
func matchAdvisories(advs []nextAdvisory, v *semver.Version) (ids []string, fixed string) {
	seen := map[string]bool{}
	var best *semver.Version
	for _, a := range advs {
		if !inVulnerableRange(v, a.Range) {
			continue
		}
		if !seen[a.ID] {
			seen[a.ID] = true
			ids = append(ids, a.ID)
		}
		if p, err := semver.NewVersion(a.Patched); err == nil {
			if p.Major() == v.Major() && (best == nil || p.GreaterThan(best)) {
				best = p
			}
		}
	}
	sort.Strings(ids)
	if best != nil {
		fixed = best.Original()
	}
	return ids, fixed
}

// nextApp is one live app's Next.js version.
type nextApp struct{ Name, Version string }

// nextCheck is the box check for apps: nil when none runs Next.js.
// d may be nil (nothing fetched yet): the embedded table stands in.
func nextCheck(apps []nextApp, d *nextData, t nextSecurityTable, tableErr error, now time.Time) *platform.Check {
	if len(apps) == 0 {
		return nil
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	var vuln, behind []string
	var latest *semver.Version
	if d != nil && d.Latest != "" {
		latest, _ = semver.NewVersion(d.Latest)
	}
	for _, a := range apps {
		v, err := semver.NewVersion(a.Version)
		if err != nil {
			continue
		}
		hit := false
		switch {
		case d != nil && d.HaveAdv:
			if ids, fixed := matchAdvisories(d.Advisories, v); len(ids) > 0 {
				hit = true
				shown := strings.Join(ids, ", ")
				if len(ids) > 3 {
					shown = strings.Join(ids[:3], ", ") + fmt.Sprintf(" and %d more", len(ids)-3)
				}
				fix := ""
				if fixed != "" {
					fix = " (fixed in " + fixed + ")"
				}
				vuln = append(vuln, fmt.Sprintf("%s on Next.js %s: %s%s", a.Name, a.Version, shown, fix))
			}
		case tableErr == nil:
			if warn, _ := nextSecurityCheck(t, a.Version, now); warn != "" {
				hit = true
				vuln = append(vuln, fmt.Sprintf("%s on Next.js %s: older than the latest security release of its line (the box's own list, as of %s; GitHub advisories not read)", a.Name, a.Version, t.AsOf))
			}
		}
		if hit || latest == nil || !v.LessThan(latest) {
			continue
		}
		if v.Major() < latest.Major() {
			behind = append(behind, fmt.Sprintf("%s %s (Next.js %d)", a.Name, a.Version, v.Major()))
		} else {
			behind = append(behind, fmt.Sprintf("%s %s", a.Name, a.Version))
		}
	}
	c := platform.Check{Name: "nextjs", OK: len(vuln) == 0}
	var parts []string
	if len(vuln) > 0 {
		parts = append(parts, "known security advisory: "+strings.Join(vuln, "; ")+". Upgrade next and deploy again")
	}
	if len(behind) > 0 {
		n := "1 app"
		if len(behind) > 1 {
			n = fmt.Sprintf("%d apps", len(behind))
		}
		parts = append(parts, fmt.Sprintf("%s behind Next.js %s: %s", n, d.Latest, strings.Join(behind, ", ")))
	}
	if len(parts) == 0 {
		c.Detail = fmt.Sprintf("%d app(s) on Next.js, none with a known advisory", len(apps))
		if latest != nil {
			c.Detail += ", all on the latest"
		}
	} else {
		c.Detail = strings.Join(parts, "; ")
	}
	return &c
}

// nextChecks gathers the live apps' Next.js versions and runs nextCheck.
func (r *rt) nextChecks(ctx context.Context) []platform.Check {
	states, err := r.st.allStates(ctx)
	if err != nil {
		return nil
	}
	var apps []nextApp
	for _, s := range states {
		if s.Live == "" || s.Stopped || s.Preview != "" {
			continue
		}
		d, err := r.st.getDeploy(ctx, s.Project, s.App, s.Live)
		if err != nil || d.NextVersion == "" {
			continue
		}
		apps = append(apps, nextApp{Name: s.Project + "/" + s.App, Version: d.NextVersion})
	}
	if len(apps) == 0 {
		return nil
	}
	t, terr := loadNextSecurity(nextSecurityJSON)
	c := nextCheck(apps, r.nextw.get(ctx), t, terr, r.nextw.now())
	if c == nil {
		return nil
	}
	return []platform.Check{*c}
}
