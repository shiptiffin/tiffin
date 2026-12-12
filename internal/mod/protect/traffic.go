package protect

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Traffic is a bounded sample of completed requests, including bots. Status
// codes can also come from an app. Never return addresses, paths or headers.
type Traffic struct {
	Host       string `json:"host"`
	Family     string `json:"family"`
	Purpose    string `json:"purpose"`
	DurationMS int64  `json:"durationMs" doc:"Cumulative request time in milliseconds, including time spent sending responses."`
	CacheHits  int    `json:"cacheHits" doc:"Explicit hits from X-Cache or X-Nextjs-Cache response headers. Zero when not reported."`
	Requests   int    `json:"requests"`
	Bytes      int64  `json:"bytes"`
	Forbidden  int    `json:"forbidden"`
	Limited    int    `json:"limited"`
}

// Use a fixed list so an arbitrary path, tenant ID, or query never
// appears as a dimension or grows the number of groups.
func routeFamily(uri string) string {
	path, _, _ := strings.Cut(uri, "?")
	switch path {
	case "/robots.txt", "/sitemap.xml", "/llms.txt", "/llms-full.txt":
		return "Discovery"
	case "/":
		return "Home"
	}
	prefix, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch prefix {
	case "docs", "guides":
		return "Docs"
	case "api":
		return "API"
	case "_next", "assets", "static":
		return "Assets"
	}
	return "Other"
}

func reportedHit(line []byte) bool {
	var record struct {
		Headers struct {
			Cache []string `json:"X-Cache"`
			Next  []string `json:"X-Nextjs-Cache"`
		} `json:"resp_headers"`
	}
	if json.Unmarshal(line, &record) != nil {
		return false
	}
	for _, group := range [][]string{record.Headers.Cache, record.Headers.Next} {
		for _, value := range group {
			if strings.EqualFold(value, "hit") {
				return true
			}
		}
	}
	return false
}

func trafficSample(file string, routes []edge.Route, now time.Time) ([]Traffic, error) {
	rows := []Traffic{}
	f, err := os.Open(file)
	if os.IsNotExist(err) {
		return rows, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const budget = 512 << 10
	start := max(st.Size()-budget, 0)
	reader := bufio.NewReaderSize(io.NewSectionReader(f, start, budget), 64<<10)
	known := map[string]bool{}
	for _, r := range routes {
		if r.Project != "" {
			known[r.Host] = true
		}
	}
	classify := func(_, _ string) string { return "unclassified" }
	for _, m := range platform.Modules() {
		if search, ok := m.(interface{ CrawlerPurpose(string, string) string }); ok {
			classify = search.CrawlerPurpose
			break
		}
	}
	counts := map[[3]string]Traffic{}
	skip := start != 0
	for {
		line, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			skip = true
			continue
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if skip {
			skip = false
			continue
		}
		e, ok := edgelog.Parse(line)
		if !ok || !known[e.Host] || now.Sub(e.Time) > 15*time.Minute || e.Time.After(now) {
			continue
		}
		key := [3]string{e.Host, routeFamily(e.URI), classify(e.Header("User-Agent"), e.ClientIP)}
		row := counts[key]
		row.Host, row.Family, row.Purpose = key[0], key[1], key[2]
		row.DurationMS += int64(max(0, e.Duration)*1000 + 0.5)
		if reportedHit(line) {
			row.CacheHits++
		}
		row.Requests++
		row.Bytes += max(0, e.Size)
		if e.Status == 403 {
			row.Forbidden++
		}
		if e.Status == 429 {
			row.Limited++
		}
		counts[key] = row
	}
	for _, row := range counts {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Bytes != rows[j].Bytes {
			return rows[i].Bytes > rows[j].Bytes
		}
		if rows[i].Host != rows[j].Host {
			return rows[i].Host < rows[j].Host
		}
		if rows[i].Family != rows[j].Family {
			return rows[i].Family < rows[j].Family
		}
		return rows[i].Purpose < rows[j].Purpose
	})
	return rows[:min(len(rows), 10)], nil
}
