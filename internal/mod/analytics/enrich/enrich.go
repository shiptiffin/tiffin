// Package enrich turns a raw hit (IP, user agent, URL, referrer) into the
// privacy-safe fields analytics stores: country, browser, OS, device type,
// referrer source, UTM tags and a clean path. Raw IPs and user agents are
// never returned from here, only what is derived from them.
//
// Data sources and their licences:
//   - bot list: isbot (Unlicense), isbot-patterns.json
//   - cloud and hosting IP ranges: zgo.at/isbot (MIT), built from
//     rezmoss/cloud-provider-ip-addresses (CC0)
//   - referrer spam: matomo-org/referrer-spam-list (public domain),
//     referrer-spam.txt; refresh it from spammers.txt in that repository
//   - user agents: uap-go and its regexes (Apache-2.0)
//   - countries: DB-IP Lite (CC-BY-4.0, attribution required:
//     "IP Geolocation by DB-IP", https://db-ip.com)
package enrich

import (
	_ "embed"
	"encoding/json"
	"net"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/dlclark/regexp2/v2"
	"github.com/oschwald/maxminddb-golang/v2"
	"github.com/ua-parser/uap-go/uaparser"
	"net/netip"
	"zgo.at/isbot"
)

//go:embed isbot-patterns.json
var isbotJSON []byte

//go:embed referrer-spam.txt
var spamList string

// Bots detects crawlers, monitors, previews and scripts by user agent.
type Bots struct {
	re    *regexp2.Regexp
	mu    sync.Mutex
	cache map[string]bool
}

// NewBots compiles the isbot list (it uses lookarounds, hence regexp2).
func NewBots() *Bots {
	var pats []string
	if err := json.Unmarshal(isbotJSON, &pats); err != nil {
		panic("enrich: isbot-patterns.json: " + err.Error())
	}
	re := regexp2.MustCompile(strings.Join(pats, "|"), regexp2.IgnoreCase|regexp2.ECMAScript)
	return &Bots{re: re, cache: map[string]bool{}}
}

// IsBot reports whether ua looks automated. An empty user agent is a bot.
func (b *Bots) IsBot(ua string) bool {
	ua = strings.TrimSpace(ua)
	if ua == "" || len(ua) < 8 {
		return true
	}
	b.mu.Lock()
	v, ok := b.cache[ua]
	b.mu.Unlock()
	if ok {
		return v
	}
	m, err := b.re.MatchString(ua)
	v = err == nil && m
	lower := strings.ToLower(ua)
	// Browsers never put a link in their user agent; crawlers do.
	if strings.Contains(lower, "headless") || strings.Contains(lower, "lighthouse") || strings.Contains(lower, "pingdom") || strings.Contains(ua, "://") {
		v = true
	}
	b.mu.Lock()
	if len(b.cache) > 20000 {
		b.cache = map[string]bool{}
	}
	b.cache[ua] = v
	b.mu.Unlock()
	return v
}

// Datacenter reports whether ip belongs to a cloud or hosting provider
// (AWS, Google Cloud, Azure, DigitalOcean, Hetzner, Linode, Oracle, OVH,
// Alibaba). People browse from homes, offices and phones; crawlers, AI
// agents and headless scrapers run from these. Loopback and private
// addresses are not datacenters: a box on a laptop or a LAN counts.
func Datacenter(ip string) bool {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	a = a.Unmap()
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
		return false
	}
	return isbot.Is(isbot.IPRange(a.String()))
}

var spamHosts = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, h := range strings.Fields(spamList) {
		m[strings.ToLower(h)] = true
	}
	return m
})

// SpamReferrer reports whether the referrer URL's host, or a domain it is
// under, is on Matomo's referrer spam list: sites that fake visits to get
// their name into analytics dashboards.
func SpamReferrer(ref string) bool {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return false
	}
	spam := spamHosts()
	for h := StripPort(strings.ToLower(u.Host)); h != ""; _, h, _ = strings.Cut(h, ".") {
		if spam[h] {
			return true
		}
	}
	return false
}

// Agent is what we keep from a user agent.
type Agent struct {
	Browser string `json:"browser"`
	OS      string `json:"os"`
	Device  string `json:"device"` // desktop, mobile, tablet
}

// Agents parses user agents with uap-go, cached.
type Agents struct {
	p     *uaparser.Parser
	mu    sync.Mutex
	cache map[string]Agent
}

// NewAgents builds the parser from uap-go's embedded regexes.
func NewAgents() *Agents {
	p, err := uaparser.New(uaparser.WithCacheSize(64))
	if err != nil {
		panic("enrich: uap-go: " + err.Error())
	}
	return &Agents{p: p, cache: map[string]Agent{}}
}

// Parse returns the browser, OS and device type for ua.
func (a *Agents) Parse(ua string) Agent {
	a.mu.Lock()
	v, ok := a.cache[ua]
	a.mu.Unlock()
	if ok {
		return v
	}
	c := a.p.Parse(ua)
	v = Agent{Browser: orUnknown(c.UserAgent.Family), OS: orUnknown(c.Os.Family), Device: deviceType(ua, c)}
	a.mu.Lock()
	if len(a.cache) > 20000 {
		a.cache = map[string]Agent{}
	}
	a.cache[ua] = v
	a.mu.Unlock()
	return v
}

func orUnknown(s string) string {
	if s == "" || s == "Other" {
		return "Unknown"
	}
	return s
}

func deviceType(ua string, c *uaparser.Client) string {
	l := strings.ToLower(ua)
	fam := strings.ToLower(c.Device.Family)
	switch {
	case strings.Contains(l, "ipad") || strings.Contains(l, "tablet") || strings.Contains(fam, "tablet") || fam == "ipad" ||
		(strings.Contains(l, "android") && !strings.Contains(l, "mobile")):
		return "tablet"
	case strings.Contains(l, "mobi") || strings.Contains(l, "iphone") || strings.Contains(l, "ipod"):
		return "mobile"
	}
	return "desktop"
}

// Geo maps IPs to ISO country codes with a DB-IP Lite MMDB file.
type Geo struct {
	db *maxminddb.Reader
}

// OpenGeo opens an MMDB file. A missing file is not an error: lookups then
// return "" (shown as "Unknown").
func OpenGeo(path string) (*Geo, error) {
	db, err := maxminddb.Open(path)
	if err != nil {
		return &Geo{}, err
	}
	return &Geo{db: db}, nil
}

// Loaded reports whether a database is open.
func (g *Geo) Loaded() bool { return g != nil && g.db != nil }

// Country returns the two-letter country code for ip, or "".
func (g *Geo) Country(ip string) string {
	if !g.Loaded() {
		return ""
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ""
	}
	var rec struct {
		CountryCode string `maxminddb:"country_code"`
		Country     struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := g.db.Lookup(addr.Unmap()).Decode(&rec); err != nil {
		return ""
	}
	if rec.CountryCode != "" {
		return strings.ToUpper(rec.CountryCode)
	}
	return strings.ToUpper(rec.Country.ISOCode)
}

// Close closes the database.
func (g *Geo) Close() error {
	if g.Loaded() {
		return g.db.Close()
	}
	return nil
}

// Page is a cleaned page URL.
type Page struct {
	Host     string            // lowercased, without port
	Path     string            // path only, no query or fragment; "/" when empty
	UTM      map[string]string // utm_source, utm_medium, utm_campaign, utm_term, utm_content, ref
	Valid    bool
	RawQuery string // kept query: only utm_* and ref
	// CheckoutID is a Stripe Checkout Session id (cs_...) from a session_id
	// tag: the page a buyer comes back to. It is never stored with the page.
	CheckoutID string
}

// RedactEmails replaces path segments holding an email address (a sign-up
// confirmation page, say) with [email], so none is stored.
func RedactEmails(path string) string {
	if !strings.Contains(path, "@") && !strings.Contains(path, "%40") {
		return path
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		// A local part, then a domain with a dot: not a handle like /@ada.
		if d, err := url.PathUnescape(s); err == nil && strings.Index(d, "@") > 0 && strings.Contains(d[strings.Index(d, "@"):], ".") {
			segs[i] = "[email]"
		}
	}
	return strings.Join(segs, "/")
}

// PrivateSegment stands for a path segment that lets whoever has it in: a
// sign-in, invitation or manage link's code.
const PrivateSegment = "[private]"

var (
	pathUUID  = regexp.MustCompile(`^(?i)[\da-f]{8}-[\da-f]{4}-[\da-f]{4}-[\da-f]{4}-[\da-f]{12}$`)
	pathHex   = regexp.MustCompile(`^(?i)[\da-f]{20,}$`)
	pathToken = regexp.MustCompile(`^[A-Za-z0-9._~=-]{16,}$`)
	// Pages whose next segment is a code even when it reads like a word.
	pathDoor = regexp.MustCompile(`^(?i)(?:auth|magic|magic-link|reset|reset-password|invite|invitation|verify-email|confirm-email|unsubscribe|token)$`)
)

// RedactPath takes out of a path what must not be kept in statistics or
// shown to whoever reads them: email addresses, the codes in private links
// ([private]) and record IDs ([id]). Words, slugs, dates and numbers stay.
func RedactPath(path string) string {
	path = RedactEmails(path)
	if len(path) < 17 {
		return path
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		d, err := url.PathUnescape(s)
		switch {
		case err != nil || !pathToken.MatchString(d):
		case pathUUID.MatchString(d) || pathHex.MatchString(d) && strings.ContainsAny(d, "0123456789"):
			segs[i] = "[id]"
		case randomLooking(d) || i > 0 && pathDoor.MatchString(segs[i-1]) && !strings.Contains(d, "-"):
			segs[i] = PrivateSegment
		}
	}
	return strings.Join(segs, "/")
}

// randomLooking tells a random code from words: inside its parts, small
// letters, capitals and digits keep changing places.
func randomLooking(s string) bool {
	const small, capital, digit = 1, 2, 3
	turns, prev := 0, 0
	for _, c := range s {
		kind := 0
		switch {
		case c >= 'a' && c <= 'z':
			kind = small
		case c >= 'A' && c <= 'Z':
			kind = capital
		case c >= '0' && c <= '9':
			kind = digit
		}
		// A capital before small letters begins a word.
		if prev != 0 && kind != 0 && kind != prev && !(prev == capital && kind == small) {
			turns++
		}
		prev = kind
	}
	return turns >= 4 && turns*6 >= len(s)
}

// StripQuery drops a URL's query string and fragment, and what RedactPath
// takes out of its path.
func StripQuery(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			return raw[:i]
		}
		return raw
	}
	if u.Host == "" {
		return RedactPath(u.EscapedPath())
	}
	return u.Scheme + "://" + u.Host + RedactPath(u.EscapedPath())
}

// ParsePage parses a full URL (or a request URI with a separate host).
// Query strings are dropped except utm_* and ref, and what is private in
// the path goes (RedactPath).
func ParsePage(rawURL, host string) Page {
	u, err := url.Parse(rawURL)
	if err != nil {
		return Page{}
	}
	h := u.Host
	if h == "" {
		h = host
	}
	p := Page{Host: StripPort(strings.ToLower(h)), Path: RedactPath(u.EscapedPath()), UTM: map[string]string{}, Valid: true}
	if p.Path == "" {
		p.Path = "/"
	}
	if len(p.Path) > 512 {
		p.Path = p.Path[:512]
	}
	keep := url.Values{}
	for k, vs := range u.Query() {
		lk := strings.ToLower(k)
		if lk == "session_id" && len(vs) > 0 && (strings.HasPrefix(vs[0], "cs_live_") || strings.HasPrefix(vs[0], "cs_test_")) && len(vs[0]) <= 255 {
			p.CheckoutID = vs[0]
			continue
		}
		if (strings.HasPrefix(lk, "utm_") || lk == "ref") && len(vs) > 0 {
			v := vs[0]
			if len(v) > 200 {
				v = v[:200]
			}
			switch lk {
			case "utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content", "ref":
				p.UTM[lk] = v
				keep.Set(lk, v)
			}
		}
	}
	p.RawQuery = keep.Encode()
	return p
}

// StripPort removes a :port suffix.
func StripPort(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return strings.TrimSuffix(h, ".")
}

// knownSources maps referrer hosts (without www.) to friendly names.
var knownSources = map[string]string{
	"bing.com":             "Bing",
	"duckduckgo.com":       "DuckDuckGo",
	"search.yahoo.com":     "Yahoo",
	"baidu.com":            "Baidu",
	"ecosia.org":           "Ecosia",
	"search.brave.com":     "Brave Search",
	"kagi.com":             "Kagi",
	"t.co":                 "X (Twitter)",
	"twitter.com":          "X (Twitter)",
	"x.com":                "X (Twitter)",
	"facebook.com":         "Facebook",
	"m.facebook.com":       "Facebook",
	"l.facebook.com":       "Facebook",
	"lm.facebook.com":      "Facebook",
	"instagram.com":        "Instagram",
	"l.instagram.com":      "Instagram",
	"linkedin.com":         "LinkedIn",
	"lnkd.in":              "LinkedIn",
	"reddit.com":           "Reddit",
	"com.reddit.frontpage": "Reddit", // the Reddit app (android-app:// referrer)
	"old.reddit.com":       "Reddit",
	"out.reddit.com":       "Reddit",
	"news.ycombinator.com": "Hacker News",
	"github.com":           "GitHub",
	"youtube.com":          "YouTube",
	"m.youtube.com":        "YouTube",
	"bsky.app":             "Bluesky",
	"threads.net":          "Threads",
	"chatgpt.com":          "ChatGPT",
	"chat.openai.com":      "ChatGPT",
	"claude.ai":            "Claude",
	"perplexity.ai":        "Perplexity",
	"gemini.google.com":    "Gemini",

	"com.google.android.googlequicksearchbox": "Google", // the Google app (android-app:// referrer)
}

// searchEngines are named by their search hosts: google.com, google.de,
// google.co.uk, google.com.au, yandex.ru.
var searchEngines = map[string]string{"google": "Google", "yandex": "Yandex"}

// Referrer normalises a referrer URL relative to the page host. It returns
// the source name ("Google", "news.example.com") and the referrer host, or
// empty strings for direct and internal traffic.
func Referrer(ref, pageHost string, utm map[string]string) (source, host string) {
	if s := utm["utm_source"]; s != "" {
		source = SourceName(s)
	} else if s := utm["ref"]; s != "" {
		source = SourceName(s)
	}
	ref = strings.TrimSpace(ref)
	if ref != "" {
		if u, err := url.Parse(ref); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "android-app") {
			host = strings.TrimPrefix(StripPort(strings.ToLower(u.Host)), "www.")
		}
	}
	if host != "" && (host == strings.TrimPrefix(pageHost, "www.")) {
		host = "" // internal navigation
	}
	if PaymentHost(host) {
		host = "" // back from paying: the visit keeps the source that brought it
	}
	if source == "" && host != "" {
		source = sourceName(host)
	}
	return source, host
}

// paymentHosts are checkout and billing pages of payment providers. A
// visitor coming back from one is finishing a purchase, not arriving from
// somewhere new.
var paymentHosts = map[string]bool{
	"checkout.stripe.com":            true,
	"billing.stripe.com":             true,
	"invoice.stripe.com":             true,
	"pay.stripe.com":                 true,
	"hooks.stripe.com":               true, // 3-D Secure and bank redirects
	"link.com":                       true, // Stripe Link
	"checkout.link.com":              true,
	"buy.polar.sh":                   true,
	"polar.sh":                       true,
	"sandbox.polar.sh":               true,
	"checkout.paddle.com":            true,
	"buy.paddle.com":                 true,
	"sandbox-checkout.paddle.com":    true,
	"paypal.com":                     true,
	"sandbox.paypal.com":             true,
	"checkout.dodopayments.com":      true,
	"test.checkout.dodopayments.com": true,
	"pay.gocardless.com":             true,
}

// PaymentHost reports whether host is a payment provider's checkout or
// billing page (any *.lemonsqueezy.com store included).
func PaymentHost(host string) bool {
	host = strings.TrimPrefix(host, "www.")
	return paymentHosts[host] || strings.HasSuffix(host, ".lemonsqueezy.com")
}

// tagNames are the names links are tagged with (utm_source, ref), in lower
// case, for sources that referrers name too.
var tagNames = func() map[string]string {
	m := map[string]string{"twitter": "X (Twitter)", "x": "X (Twitter)", "fb": "Facebook", "ig": "Instagram", "hn": "Hacker News", "hackernews": "Hacker News"}
	for _, names := range []map[string]string{knownSources, searchEngines} {
		for _, n := range names {
			m[strings.ToLower(n)] = n
		}
	}
	return m
}()

// SourceName is a tagged link's source under the name its referrer would
// have, so utm_source=google and a click from google.com are one source.
// Any other tag stays as it was written.
func SourceName(tag string) string {
	t := strings.ToLower(strings.TrimSpace(tag))
	if n, ok := tagNames[t]; ok {
		return n
	}
	if n := sourceName(strings.TrimPrefix(t, "www.")); n != strings.TrimPrefix(t, "www.") {
		return n
	}
	return tag
}

func sourceName(host string) string {
	if n, ok := knownSources[host]; ok {
		return n
	}
	// Only the search hosts themselves: mail.google.com, docs.google.com and
	// the like show as their host.
	if name, tld, ok := strings.Cut(host, "."); ok && searchEngines[name] != "" {
		sld, cc, two := strings.Cut(tld, ".")
		if !strings.Contains(tld, ".") || two && (sld == "co" || sld == "com") && len(cc) == 2 {
			return searchEngines[name]
		}
	}
	return host
}
