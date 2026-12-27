package search

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

// The history of before v0.43, from search/search.db. It was kept by
// address; which project an address is, the module's records say.
func init() {
	platdb.RegisterMove(platdb.Move{Name: "search", File: "search/search.db", Copy: moveIn,
		Tables: []string{"search.sites", "search.days", "search.queries", "search.pages", "search.crawls"}})
}

type movedSite struct {
	project string
	id      int64
}

func moveIn(ctx context.Context, m *platdb.Mover) error {
	all, err := m.State.KVList(ctx, kvNS)
	if err != nil {
		return err
	}
	sites := map[string]movedSite{}
	for k, raw := range all {
		host, ok := strings.CutPrefix(k, "host/")
		if !ok {
			continue
		}
		var r hostRecord
		if err := json.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		uid, ok := m.ID(r.Project)
		if !ok {
			continue
		}
		s := movedSite{project: uid}
		if err := m.QueryRow(ctx, `INSERT INTO search.sites (project_id, host) VALUES ($1, $2) RETURNING id`, uid, host).Scan(&s.id); err != nil {
			return err
		}
		sites[host] = s
		m.Rows["search.sites"]++
	}
	for _, t := range []struct{ from, to, col string }{{"gsc_day", "days", ""}, {"gsc_query", "queries", "query"}, {"gsc_page", "pages", "page"}} {
		cols, key := []string{"project_id", "site_id", "day", "clicks", "impressions", "position_sum"}, "''"
		if t.col != "" {
			cols, key = append(cols, t.col), t.col
		}
		if err := m.Copy(ctx, "search."+t.to, cols, `SELECT host, day, clicks, impressions, pos, `+key+` FROM `+t.from, func(scan func(...any) error) ([]any, error) {
			var host, day, key string
			var clicks, impressions int
			var pos float64
			err := scan(&host, &day, &clicks, &impressions, &pos, &key)
			s, ok := sites[host]
			if err != nil || !ok {
				m.Rows["no project: "+host]++
				return nil, err
			}
			d, err := time.Parse(time.DateOnly, day)
			row := []any{s.project, s.id, d, clicks, impressions, pos}
			if t.col != "" {
				row = append(row, platdb.Text(key))
			}
			return row, err
		}); err != nil {
			return err
		}
	}
	return m.Copy(ctx, "search.crawls", []string{"project_id", "site_id", "day", "bot", "hits", "errors"},
		`SELECT host, day, bot, hits, errors FROM crawl_day`, func(scan func(...any) error) ([]any, error) {
			var host, day, bot string
			var hits, errs int
			err := scan(&host, &day, &bot, &hits, &errs)
			s, ok := sites[host]
			if err != nil || !ok {
				m.Rows["no project: "+host]++
				return nil, err
			}
			d, err := time.Parse(time.DateOnly, day)
			return []any{s.project, s.id, d, bot, hits, errs}, err
		})
}
