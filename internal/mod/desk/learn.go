package desk

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	maxPages     = 40
	maxPageText  = 6000
	maxKnowledge = 80_000 // characters: about 25,000 tokens
	maxPageBytes = 2 << 20
	maxOthers    = 6000 // characters of addresses it knows but didn't read
)

// fetchLocal gets a page of one of the box's own sites through its edge.
// It never leaves the box: whatever the host's DNS says, it asks the edge on
// this machine, so the certificate is not what tells it who answered.
func (m *Module) fetchLocal(ctx context.Context, host, path string) (*http.Response, error) {
	to := net.JoinHostPort("127.0.0.1", publicPort(m.p))
	c := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", to)
			},
			TLSClientConfig:   &tls.Config{ServerName: host, InsecureSkipVerify: true}, //nolint:gosec // the box's own edge on loopback
			DisableKeepAlives: true,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			// Only to the project's own site: a redirect elsewhere (www to the
			// bare domain is fine, both are asked here) ends the walk.
			if len(via) > 3 || strings.TrimPrefix(r.URL.Hostname(), "www.") != strings.TrimPrefix(host, "www.") {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "TiffinBot/1.0 (front desk)")
	req.Header.Set("Accept", "text/html,application/xml;q=0.9,*/*;q=0.5")
	return c.Do(req)
}

func (m *Module) get(ctx context.Context, host, path string) (body []byte, kind string, err error) {
	res, err := m.fetch(ctx, host, path)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s answered %d", path, res.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(res.Body, maxPageBytes))
	return body, res.Header.Get("Content-Type"), err
}

var errLearning = errors.New("the site is being read right now")

// learn reads a project's public pages into what its assistant knows.
func (m *Module) learn(ctx context.Context, project string) (Knowledge, error) {
	if _, busy := m.learning.LoadOrStore(project, struct{}{}); busy {
		return Knowledge{}, errLearning
	}
	defer m.learning.Delete(project)
	host := m.mainHost(ctx, project)
	if host == "" {
		return Knowledge{}, errors.New("the project has no address to read")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	home, _, err := m.get(ctx, host, "/")
	if err != nil {
		return Knowledge{}, fmt.Errorf("the home page can't be read: %w", err)
	}
	title, text, links := readPage(home)
	k := Knowledge{At: time.Now().UTC(), Title: cmp.Or(siteName(home), title), Pages: []string{"/"}}
	seen := map[string]bool{}
	var b strings.Builder
	add := func(path, title, text string) {
		text = dropSeen(text, seen)
		if len(text) > maxPageText {
			text = strings.ToValidUTF8(text[:maxPageText], "")
		}
		fmt.Fprintf(&b, "## %s: %s\n%s\n\n", path, title, text)
	}
	add("/", title, text)
	var others strings.Builder
	for _, path := range pickPages(host, append(m.sitemap(ctx, host), links...)) {
		if len(k.Pages) >= maxPages || b.Len() > maxKnowledge || ctx.Err() != nil {
			// Visitors ask from these too, and an answer can point to them.
			if others.Len()+len(path) < maxOthers {
				others.WriteString(path + "\n")
			}
			continue
		}
		body, kind, err := m.get(ctx, host, path)
		if err != nil || !strings.Contains(kind, "html") {
			continue
		}
		t, text, _ := readPage(body)
		if len(text) < 80 {
			continue
		}
		add(path, t, text)
		k.Pages = append(k.Pages, path)
	}
	k.body = b.String()
	if len(k.body) > maxKnowledge {
		k.body = strings.ToValidUTF8(k.body[:maxKnowledge], "")
	}
	if others.Len() > 0 {
		k.body += "\n\n## Our other pages, by address only\n" + others.String()
	}
	k.Chars = len(k.body)
	return k, m.store.putKnowledge(ctx, project, k)
}

// sitemap lists the addresses in /sitemap.xml, one level of index included.
func (m *Module) sitemap(ctx context.Context, host string) []string {
	type set struct {
		URLs []string `xml:"url>loc"`
		Maps []string `xml:"sitemap>loc"`
	}
	read := func(path string) (s set) {
		if body, _, err := m.get(ctx, host, path); err == nil {
			_ = xml.Unmarshal(body, &s)
		}
		return s
	}
	s := read("/sitemap.xml")
	for i, u := range s.Maps {
		if p, err := url.Parse(strings.TrimSpace(u)); err == nil && i < 4 {
			s.URLs = append(s.URLs, read(p.EscapedPath()).URLs...)
		}
	}
	return s.URLs
}

// telling pages answer most of what visitors ask.
var telling = regexp.MustCompile(`(?i)/(pricing|plans?|faqs?|help|support|about|how|features?|contact|refunds?|terms|privacy|shipping|docs?|guide)`)

var skipExt = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|svg|webp|ico|pdf|zip|mp4|mp3|xml|txt|json|js|css|webmanifest)$`)

// pickPages orders a site's addresses by how much they tell a visitor:
// pricing, help and the like first, then the shallowest.
func pickPages(host string, urls []string) []string {
	seen, out := map[string]bool{"/": true}, []string{}
	bare := strings.TrimPrefix(host, "www.")
	for _, raw := range urls {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Host != "" && strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") != bare) || (u.Scheme != "" && u.Scheme != "https" && u.Scheme != "http") {
			continue
		}
		p := u.EscapedPath()
		if !strings.HasPrefix(p, "/") || seen[p] || skipExt.MatchString(p) || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/_") {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	rank := func(p string) int {
		n := 10 * strings.Count(strings.TrimSuffix(p, "/"), "/")
		if telling.MatchString(p) {
			n -= 15
		}
		return n
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// readPage gives a page's title, its readable text line by line and the
// addresses it links to.
func readPage(body []byte) (title, text string, links []string) {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return "", "", nil
	}
	var b strings.Builder
	line := func() {
		if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") {
			b.WriteByte('\n')
		}
	}
	attr := func(n *html.Node, k string) string {
		for _, a := range n.Attr {
			if a.Key == k {
				return a.Val
			}
		}
		return ""
	}
	var walk func(n *html.Node, quiet bool)
	walk = func(n *html.Node, quiet bool) {
		switch n.Type {
		case html.TextNode:
			if !quiet {
				if s := strings.Join(strings.Fields(n.Data), " "); s != "" {
					if t := b.String(); t != "" && !strings.HasSuffix(t, "\n") {
						b.WriteByte(' ')
					}
					b.WriteString(s)
				}
			}
			return
		case html.ElementNode:
			switch n.DataAtom {
			case atom.Title:
				if title == "" && n.FirstChild != nil && n.Parent != nil && n.Parent.DataAtom == atom.Head {
					title = strings.TrimSpace(n.FirstChild.Data)
				}
				return
			case atom.Script, atom.Style, atom.Noscript, atom.Svg, atom.Template, atom.Iframe:
				return
			case atom.Meta:
				if attr(n, "name") == "description" {
					line()
					b.WriteString(strings.TrimSpace(attr(n, "content")))
					line()
				}
				return
			case atom.A:
				if h := attr(n, "href"); h != "" {
					links = append(links, h)
				}
			case atom.Nav, atom.Footer:
				quiet = true
			}
			for _, a := range n.Attr {
				if a.Key == "hidden" || (a.Key == "aria-hidden" && a.Val == "true") {
					quiet = true
				}
			}
		}
		block := n.Type == html.ElementNode && blocks[n.DataAtom]
		if block {
			line()
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, quiet)
		}
		if block {
			line()
		}
	}
	walk(doc, false)
	return title, strings.TrimSpace(b.String()), links
}

// siteName is what a page says its site is called (og:site_name).
func siteName(page []byte) string {
	z := html.NewTokenizer(bytes.NewReader(page))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if t.DataAtom == atom.Body {
				return ""
			}
			var site bool
			var name string
			for _, a := range t.Attr {
				site = site || a.Key == "property" && a.Val == "og:site_name"
				if a.Key == "content" {
					name = strings.TrimSpace(a.Val)
				}
			}
			if t.DataAtom == atom.Meta && site {
				return name
			}
		}
	}
}

var blocks = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true, atom.Li: true, atom.Ul: true, atom.Ol: true, atom.H1: true,
	atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.Tr: true, atom.Table: true, atom.Br: true, atom.Dt: true, atom.Dd: true, atom.Header: true,
	atom.Main: true, atom.Summary: true, atom.Details: true, atom.Blockquote: true, atom.Form: true, atom.Pre: true, atom.Button: true, atom.Label: true}

// dropSeen leaves out lines an earlier page already had (headers, calls to
// action repeated on every page).
func dropSeen(text string, seen map[string]bool) string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l == "" || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
