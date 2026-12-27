package analytics

import (
	"context"
	"slices"
	"sort"
	"time"
)

type observation struct{ kind, name string }

// Keep only the current session and a bounded aggregate, even if a public
// collector receives a different name for every hit.
type nextVisit struct {
	app     string
	session int64
	last    int64
	source  string
	reached bool
	outcome observation
	// Resolve ties over the complete timestamp bucket, including observations
	// written before the origin. Ignore additional copies of the origin.
	bucketAt int64
	origin   bool
	distinct observation
}

func (v *nextVisit) flush() {
	if v.outcome.kind != "" {
		return
	}
	if !v.reached && v.origin {
		v.reached = true
		if v.distinct.kind != "" {
			v.outcome = observation{kind: "ambiguous"}
		}
	} else if v.reached && v.distinct.kind != "" {
		v.outcome = v.distinct
	}
	v.origin = false
	v.distinct = observation{}
}

func (v *nextVisit) observe(at int64, hit observation, after string) {
	v.last = at // Include even unselected and excluded events for inactivity.
	if v.bucketAt != at {
		v.flush()
		v.bucketAt = at
	}
	if hit.kind == "" || v.outcome.kind != "" {
		return
	}
	if hit.name == after {
		v.origin = true
		return
	}
	if v.distinct.kind == "" || v.distinct == hit {
		v.distinct = hit
		return
	}
	v.distinct = observation{kind: "ambiguous"}
}

func (v *nextVisit) finish(view *NextView, counts map[observation]int64, end, now time.Time) {
	if v.session == 0 {
		return
	}
	if v.source == "" {
		view.WithoutPage++
		return
	}
	view.Eligible++
	v.flush()
	if !v.reached {
		return
	}
	view.Reached++
	switch v.source {
	case "tagged":
		view.Sources.Tagged++
	case "referred":
		view.Sources.Referred++
	default:
		view.Sources.Unknown++
	}
	out := v.outcome
	if out.kind == "" {
		closes := time.UnixMilli(v.last).Add(SessionIdle)
		switch {
		case !end.After(now) && !end.After(closes):
			out.kind = "truncated"
		case !now.After(closes):
			out.kind = "open"
		default:
			out.kind = "none"
		}
	}
	if _, known := counts[out]; !known && out.name != "" && len(counts) >= 4096 {
		out = observation{kind: "other"}
	}
	counts[out]++
}

// nextCounts adds up what visits did next, from their events in order.
type nextCounts struct {
	view     *NextView
	end, now time.Time
	counts   map[observation]int64
	excluded map[string]bool
}

func newNextCounts(view *NextView, end, now time.Time) *nextCounts {
	c := &nextCounts{view: view, end: end, now: now, counts: map[observation]int64{}, excluded: map[string]bool{}}
	for _, name := range view.ExcludedEvents {
		c.excluded[name] = true
	}
	return c
}

func (s *sqliteStore) Next(ctx context.Context, q Query, view *NextView, now time.Time) error {
	c := newNextCounts(view, q.To, now)
	apps := []string{q.App}
	// The existing filter selector works with session numbers. Scope each
	// selection to its own app, even when two apps have the same number.
	if q.App == "" && q.Filters.Any() {
		var err error
		apps, err = s.Apps(ctx, q.Project)
		if err != nil {
			return err
		}
	}
	for _, q.App = range apps {
		if err := s.scanNext(ctx, q, c); err != nil {
			return err
		}
	}
	c.done()
	return nil
}

// done writes the counts to the view: the 20 commonest by name, the rest as other.
func (c *nextCounts) done() {
	view := c.view
	named := []NextOutcome{}
	other := int64(0)
	for k, n := range c.counts {
		row := NextOutcome{Kind: k.kind, Name: k.name, Sessions: n}
		switch {
		case k.kind == "other":
			other += n
		case k.name != "":
			named = append(named, row)
		default:
			view.Outcomes = append(view.Outcomes, row)
		}
	}
	sort.Slice(named, func(i, j int) bool {
		if named[i].Sessions == named[j].Sessions {
			return named[i].Name < named[j].Name
		}
		return named[i].Sessions > named[j].Sessions
	})
	sort.Slice(view.Outcomes, func(i, j int) bool { return view.Outcomes[i].Kind < view.Outcomes[j].Kind })
	if len(named) > 20 {
		for _, row := range named[20:] {
			other += row.Sessions
		}
		named = named[:20]
	}
	if other > 0 {
		named = append(named, NextOutcome{Kind: "other", Sessions: other})
	}
	view.Outcomes = append(named, view.Outcomes...)
}

func (s *sqliteStore) scanNext(ctx context.Context, q Query, c *nextCounts) error {
	where, args, err := s.scope(ctx, q, true)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT app,session,ts,kind,
 CASE WHEN kind='pageview' THEN path ELSE name END,
 CASE WHEN utm_source!='' OR utm_medium!='' OR utm_campaign!='' THEN 'tagged'
      WHEN ref_host!='' OR ref_source!='' THEN 'referred' ELSE 'unknown' END
 FROM events WHERE `+where+` AND session!=0 AND kind!='auto' ORDER BY app,session,ts,id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	return c.scan(rows)
}

// scan reads app, visit, time, kind, name and source rows in visit order.
func (c *nextCounts) scan(rows resultRows) error {
	view := c.view
	var v nextVisit
	for rows.Next() {
		var app, kind, name, source string
		var session, at int64
		if err := rows.Scan(&app, &session, &at, &kind, &name, &source); err != nil {
			return err
		}
		if v.session != session || v.app != app {
			v.finish(view, c.counts, c.end, c.now)
			v = nextVisit{session: session, app: app}
		}
		var hit observation
		switch kind {
		case "pageview":
			if v.source == "" {
				v.source = source
			}
			if safePage(name) {
				hit = observation{"page", "page:" + name}
			} else {
				hit.kind = "unclassified"
			}
		case "event":
			if !c.excluded[name] && (len(view.Events) == 0 || name == view.After || slices.Contains(view.Events, name)) {
				if safeEvent(name) {
					hit = observation{"event", name}
				} else {
					hit.kind = "unclassified"
				}
			}
		}
		v.observe(at, hit, view.After)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	v.finish(view, c.counts, c.end, c.now)
	return nil
}
