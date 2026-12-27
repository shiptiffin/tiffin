package search

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
)

// The search history: Google's searches day by day (totals, queries and
// pages) and the crawler log's daily counts, kept for 16 months in the
// platform database, schema search (internal/mod/platdb/sql). The KV records
// hold the latest snapshot; the Search tab reads any range from here.

// histKeep is how far back Google's Search Console goes, and so the store.
const histKeep = 486 * 24 * time.Hour // 16 months

type histStore struct{ db *platdb.DB }

const fakeBot = "~fake"

// gscRow is one row of a day's searches: the day's totals (key ""), a
// query or a page (a full URL).
type gscRow struct {
	Day, Key           string
	Clicks, Impression int
	Pos                float64 // position × impressions
}

// site is the row of a project's address, made on first use. An address that
// was another project's comes over with its history.
func (s *histStore) site(ctx context.Context, project, host string) (id int64, err error) {
	find := func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT s.id FROM search.sites s JOIN core.projects p ON p.id = s.project_id WHERE s.host = $1 AND p.name = $2`, host, project).Scan(&id)
	}
	if err = s.db.In(ctx, project, find); !errors.Is(err, pgx.ErrNoRows) {
		return id, err
	}
	var uid string
	if err = s.db.In(ctx, project, func(tx platdb.Tx) error { uid = tx.Project; return nil }); err != nil {
		return 0, err
	}
	err = s.db.Every(ctx, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO search.sites (project_id, host) VALUES ($1, $2)
			ON CONFLICT (host) DO UPDATE SET project_id = excluded.project_id RETURNING id`, uid, host).Scan(&id)
	})
	return id, err
}

// putGSC replaces a host's searches from..to (inclusive) with rows: Google
// revises its last few days, and a query that drops out goes too.
func (s *histStore) putGSC(ctx context.Context, project, host, from, to string, days, queries, pages []gscRow) error {
	site, err := s.site(ctx, project, host)
	if err != nil {
		return err
	}
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		for _, t := range []struct {
			table, col string
			rows       []gscRow
		}{{"days", "", days}, {"queries", "query", queries}, {"pages", "page", pages}} {
			if _, err := tx.Exec(ctx, `DELETE FROM search.`+t.table+` WHERE project_id = $1 AND site_id = $2 AND day BETWEEN $3::text::date AND $4::text::date`, tx.Project, site, from, to); err != nil {
				return err
			}
			// The last of two rows with one key stands.
			type key struct{ day, key string }
			at := map[key]int{}
			var day, name []string
			var clicks, impressions []int
			var pos []float64
			for _, r := range t.rows {
				if r.Day < from || r.Day > to {
					continue
				}
				k := key{r.Day, platdb.Text(r.Key)}
				i, ok := at[k]
				if !ok {
					i, at[k] = len(day), len(day)
					day, name, clicks, impressions, pos = append(day, ""), append(name, ""), append(clicks, 0), append(impressions, 0), append(pos, 0)
				}
				day[i], name[i], clicks[i], impressions[i], pos[i] = k.day, k.key, r.Clicks, r.Impression, r.Pos
			}
			if len(day) == 0 {
				continue
			}
			col, sel := "", ""
			if t.col != "" {
				col, sel = t.col+", ", "k, "
			}
			if _, err := tx.Exec(ctx, `INSERT INTO search.`+t.table+` (project_id, site_id, day, `+col+`clicks, impressions, position_sum)
				SELECT $1, $2, d::date, `+sel+`c, i, p FROM unnest($3::text[], $4::text[], $5::int[], $6::int[], $7::float8[]) AS r(d, k, c, i, p)`,
				tx.Project, site, day, name, clicks, impressions, pos); err != nil {
				return err
			}
		}
		return nil
	})
}

// putCrawl replaces a host's crawler counts for the days given.
func (s *histStore) putCrawl(ctx context.Context, project, host string, rec *crawlRecord) error {
	var day, bot []string
	var hits, errs []int
	for name, b := range rec.Bots {
		for d, n := range b.Days {
			day, bot, hits, errs = append(day, d), append(bot, name), append(hits, n.Hits), append(errs, n.Errors)
		}
	}
	for d, n := range rec.Fakes {
		day, bot, hits, errs = append(day, d), append(bot, fakeBot), append(hits, n), append(errs, 0)
	}
	if len(day) == 0 {
		return nil
	}
	site, err := s.site(ctx, project, host)
	if err != nil {
		return err
	}
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO search.crawls (project_id, site_id, day, bot, hits, errors)
			SELECT $1, $2, d::date, b, h, e FROM unnest($3::text[], $4::text[], $5::int[], $6::int[]) AS r(d, b, h, e)
			ON CONFLICT (site_id, day, bot) DO UPDATE SET hits = excluded.hits, errors = excluded.errors`, tx.Project, site, day, bot, hits, errs)
		return err
	})
}

// forget deletes a host's history.
func (s *histStore) forget(ctx context.Context, host string) error {
	return s.db.Every(ctx, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM search.sites WHERE host = $1`, host)
		return err
	})
}

// forgetGoogle deletes every host's searches; the crawler counts stay.
func (s *histStore) forgetGoogle(ctx context.Context) error {
	return s.db.Every(ctx, func(tx platdb.Tx) error {
		for _, t := range []string{"days", "queries", "pages"} {
			if _, err := tx.Exec(ctx, `DELETE FROM search.`+t); err != nil {
				return err
			}
		}
		return nil
	})
}

// prune drops what is older than Google keeps.
func (s *histStore) prune(ctx context.Context, now time.Time) error {
	oldest := now.Add(-histKeep).UTC().Format(time.DateOnly)
	return s.db.Every(ctx, func(tx platdb.Tx) error {
		for _, t := range []string{"days", "queries", "pages", "crawls"} {
			if _, err := tx.Exec(ctx, `DELETE FROM search.`+t+` WHERE day < $1::text::date`, oldest); err != nil {
				return err
			}
		}
		return nil
	})
}

// each reads rows of a project's hosts: query has $1 the project's id, $2
// the hosts and then args.
func (s *histStore) each(ctx context.Context, project string, hosts []string, query string, args []any, into []any, row func()) error {
	if len(hosts) == 0 {
		return nil
	}
	return s.db.In(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, query, append([]any{tx.Project, hosts}, args...)...)
		if err != nil {
			return err
		}
		_, err = pgx.ForEachRow(rows, into, func() error { row(); return nil })
		return err
	})
}

// ofHosts limits a table t of the schema to a project's hosts.
const ofHosts = ` JOIN search.sites s ON s.project_id = t.project_id AND s.id = t.site_id WHERE t.project_id = $1 AND s.host = ANY ($2)`
const inDays = ` AND t.day BETWEEN $3::text::date AND $4::text::date`

// gscDays are the hosts' daily totals from..to, summed across hosts.
func (s *histStore) gscDays(ctx context.Context, project string, hosts []string, from, to string) (out []SearchDay, err error) {
	var d SearchDay
	var pos float64
	err = s.each(ctx, project, hosts, `SELECT t.day::text, sum(t.clicks), sum(t.impressions), sum(t.position_sum) FROM search.days t`+ofHosts+inDays+` GROUP BY t.day ORDER BY t.day`,
		[]any{from, to}, []any{&d.Date, &d.Clicks, &d.Impressions, &pos}, func() {
			if d.Position = 0; d.Impressions > 0 {
				d.Position = round1(pos / float64(d.Impressions))
			}
			out = append(out, d)
		})
	return out, err
}

// gscTop are the queries or pages (table and its column) with the most
// clicks (then impressions) from..to.
func (s *histStore) gscTop(ctx context.Context, project string, hosts []string, table, col, from, to string, limit int) (out []GTop, err error) {
	var t GTop
	var pos float64
	err = s.each(ctx, project, hosts, fmt.Sprintf(`SELECT t.%[2]s, sum(t.clicks) c, sum(t.impressions) i, sum(t.position_sum) FROM search.%[1]s t`+ofHosts+inDays+`
		GROUP BY t.%[2]s ORDER BY c DESC, i DESC, t.%[2]s COLLATE "C" LIMIT $5`, table, col),
		[]any{from, to, limit}, []any{&t.Key, &t.Clicks, &t.Impressions, &pos}, func() {
			if t.Position = 0; t.Impressions > 0 {
				t.Position = round1(pos / float64(t.Impressions))
			}
			out = append(out, t)
		})
	return out, err
}

// gscSpan is the first and last day the hosts have searches for.
func (s *histStore) gscSpan(ctx context.Context, project string, hosts []string) (first, last string, err error) {
	err = s.each(ctx, project, hosts, `SELECT coalesce(min(t.day)::text, ''), coalesce(max(t.day)::text, '') FROM search.days t`+ofHosts, nil, []any{&first, &last}, func() {})
	return
}

// crawlFirst is the first day the crawler log holds for the hosts.
func (s *histStore) crawlFirst(ctx context.Context, project string, hosts []string) (first string, err error) {
	err = s.each(ctx, project, hosts, `SELECT coalesce(min(t.day)::text, '') FROM search.crawls t`+ofHosts, nil, []any{&first}, func() {})
	return
}

// crawlTotals are each bot's hits and errors from..to across the hosts, and
// the fake claims.
func (s *histStore) crawlTotals(ctx context.Context, project string, hosts []string, from, to string) (map[string][2]int, int, error) {
	out, fakes := map[string][2]int{}, 0
	var bot string
	var h, e int
	err := s.each(ctx, project, hosts, `SELECT t.bot, sum(t.hits), sum(t.errors) FROM search.crawls t`+ofHosts+inDays+` GROUP BY t.bot`,
		[]any{from, to}, []any{&bot, &h, &e}, func() {
			if bot == fakeBot {
				fakes = h
			} else {
				out[bot] = [2]int{h, e}
			}
		})
	return out, fakes, err
}

// crawlDays are the hits per day (all bots but fakes) from..to: search
// engines and AI apart.
func (s *histStore) crawlDays(ctx context.Context, project string, hosts []string, from, to string) (out []CrawlDay, err error) {
	var day, bot string
	var h int
	err = s.each(ctx, project, hosts, `SELECT t.day::text, t.bot, sum(t.hits) FROM search.crawls t`+ofHosts+inDays+` AND t.bot <> $5 GROUP BY t.day, t.bot ORDER BY t.day`,
		[]any{from, to, fakeBot}, []any{&day, &bot, &h}, func() {
			if len(out) == 0 || out[len(out)-1].Date != day {
				out = append(out, CrawlDay{Date: day})
			}
			if d := &out[len(out)-1]; aiBot(bot) {
				d.AI += h
			} else {
				d.Search += h
			}
		})
	return out, err
}

// aiBot reports whether a crawler is an AI company's (not a search engine's).
func aiBot(name string) bool {
	for _, b := range bots {
		if b.Name == name {
			return b.Operator == "OpenAI" || b.Operator == "Anthropic" || b.Operator == "Perplexity"
		}
	}
	return false
}
