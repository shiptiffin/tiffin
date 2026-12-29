// Package sitepage is what the box's own pages on a project's site share:
// the look of the site, the page itself, and the checks on who asks.
package sitepage

import (
	"context"
	"encoding/json"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/letter"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Brand is how a project looks to its visitors.
type Brand struct {
	Name  string
	Icon  string // a path on the site
	Color string // #rrggbb
	Host  string // the address people know it by
}

// Letter is the brand as emails show it.
func (b Brand) Letter() letter.Brand {
	l := letter.Brand{Name: b.Name, Color: b.Color}
	if b.Host != "" {
		l.Home = "https://" + b.Host
		if b.Icon != "" {
			l.Icon = l.Home + b.Icon
		}
	}
	return l
}

// BrandOf reads a project's look from its config: what mailroom says, else
// payments, else the project's title.
func BrandOf(ctx context.Context, p *platform.Platform, sites *edgelog.Sites, project string) Brand {
	b := Brand{Host: MainHost(ctx, p, sites, project)}
	_, res, err := p.DB.Load(ctx, project)
	if err == nil {
		var room manifest.Mailroom
		var pay manifest.Payments
		var t struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(res[change.KindService+"/mailroom"].Spec, &room)
		_ = json.Unmarshal(res[change.KindService+"/payments"].Spec, &pay)
		_ = json.Unmarshal(res[change.KindProject].Spec, &t)
		first := func(l ...string) string {
			for _, s := range l {
				if s != "" {
					return s
				}
			}
			return ""
		}
		b.Name, b.Icon, b.Color = first(room.Name, pay.Name, t.Title), first(room.Icon, pay.Icon), first(room.Color, pay.Color)
	}
	if b.Name == "" {
		b.Name = Words(project)
	}
	return b
}

// Words makes a name of a slug: big-pack is Big pack.
func Words(slug string) string {
	s := strings.NewReplacer("-", " ", "_", " ").Replace(slug)
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// MainHost is the address people know a project by: its own domain first.
func MainHost(ctx context.Context, p *platform.Platform, sites *edgelog.Sites, project string) string {
	hosts := sites.Hosts(ctx, project, "")
	own := func(h string) bool {
		return !strings.HasSuffix(h, "."+p.AppsDomain()) && !strings.HasPrefix(h, "*")
	}
	sort.Slice(hosts, func(i, j int) bool {
		if a, b := own(hosts[i]), own(hosts[j]); a != b {
			return a
		}
		if len(hosts[i]) != len(hosts[j]) {
			return len(hosts[i]) < len(hosts[j])
		}
		return hosts[i] < hosts[j]
	})
	if len(hosts) == 0 {
		return ""
	}
	return hosts[0]
}

// ---- who asks ----

// Limiter counts per key in memory, over an hour.
type Limiter struct {
	mu   sync.Mutex
	from time.Time
	n    map[string]int
}

func (l *Limiter) Reset(now time.Time) { l.from, l.n = now, map[string]int{} }

// Allow counts one more of key and reports whether that is within most.
func (l *Limiter) Allow(now time.Time, key string, most int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n == nil || now.Sub(l.from) >= time.Hour {
		l.Reset(now)
	}
	l.n[key]++
	return l.n[key] <= most
}

// Own: the request comes from a page of the same site. A browser that hides
// the address still says so in Sec-Fetch-Site.
func Own(r *http.Request) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" {
		return s == "same-origin"
	}
	o, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && o.Host != "" && strings.EqualFold(o.Host, r.Host)
}

// ClientIP is the visitor's address: the edge appends it to X-Forwarded-For.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// Path keeps a path on the site itself, "/" for anything else, and for the
// pages under not.
func Path(s, not string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.ContainsAny(s, "\\\r\n\t") || len(s) > 1000 || strings.HasPrefix(u.Path, not) {
		return "/"
	}
	return s
}

// CameFrom is the page of the same site a request came from, or "".
func CameFrom(r *http.Request) string {
	if ref, err := url.Parse(r.Referer()); err == nil && strings.EqualFold(ref.Host, r.Host) {
		return ref.RequestURI()
	}
	return ""
}

// ---- the pages ----

// Page is a page of the box's own on a project's site.
type Page struct {
	Title, Text, Error string
	Form, Button       string
	Email              bool // ask for an address
	Fields             []Field
	Hidden             map[string]string
	Checks             []Check
	Then               *Second // another button, less loud
	Link, LinkText     string

	Site, Icon string
	Color, On  template.CSS
}

// Field is another line to fill in: Kind is text, date or number.
type Field struct{ Name, Label, Kind string }

// Check is a box to tick in the form.
type Check struct {
	Name, Label, About string
	On                 bool
}

// Second is a second form under the first.
type Second struct {
	Form, Button string
	Hidden       map[string]string
}

// Headers keep a page of ours out of caches and search engines.
func Headers(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Referrer-Policy", "same-origin")
}

// Write shows a page in the project's look.
func Write(w http.ResponseWriter, b Brand, status int, p Page) {
	p.Site, p.Icon, p.Color, p.On = b.Name, b.Icon, "#1a1a1a", "#ffffff"
	if b.Color != "" { // checked to be #rrggbb
		p.Color, p.On = template.CSS(b.Color), template.CSS(letter.OnColor(b.Color))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = pageHTML.Execute(w, p)
}

var pageHTML = template.Must(template.New("page").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex">
<title>{{.Title}} · {{.Site}}</title><style>
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:#f6f6f4;color:#1a1a1a;font:17px/1.55 system-ui,-apple-system,"Segoe UI",sans-serif}
main{width:100%;max-width:440px;background:#fff;border:1px solid #e4e4e0;border-radius:14px;padding:32px}
.site{display:flex;align-items:center;gap:10px;margin:0 0 20px;font-size:15px;color:#55554f}.site img{width:28px;height:28px;border-radius:6px}
h1{margin:0 0 8px;font-size:25px;line-height:1.25;text-wrap:balance}p{margin:0 0 20px}label{display:block;margin:0 0 6px;font-size:15px}
input.i{width:100%;font:inherit;padding:12px 14px;border:1px solid #8a8a82;border-radius:9px;background:#fff;color:inherit;margin:0 0 14px}
.c{display:flex;gap:12px;align-items:flex-start;margin:0;padding:14px 0;border-top:1px solid #e4e4e0;font-size:17px;cursor:pointer}.c input{width:20px;height:20px;margin:3px 0 0;accent-color:{{.Color}}}.c small{display:block;font-size:15px;color:#55554f}.cs{margin:0 0 20px;border-bottom:1px solid #e4e4e0}
button,.b{display:inline-block;width:100%;font:inherit;font-weight:600;text-align:center;text-decoration:none;padding:12px 18px;border:0;border-radius:9px;background:{{.Color}};color:{{.On}};cursor:pointer}
.two{margin:12px 0 0}.two button{background:#fff;color:#1a1a1a;border:1px solid #8a8a82;font-weight:500}
:focus-visible{outline:3px solid #6a9bff;outline-offset:2px}.e{color:#a3231a;font-size:15px;margin:0 0 14px}
</style></head><body><main><p class="site">{{if .Icon}}<img src="{{.Icon}}" alt="">{{end}}<span>{{.Site}}</span></p><h1>{{.Title}}</h1>{{if .Text}}<p>{{.Text}}</p>{{end}}
{{if .Form}}<form method="post" action="{{.Form}}">{{range $k, $v := .Hidden}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
{{if .Email}}<label for="email">Email address</label><input class="i" id="email" type="email" name="email" autocomplete="email" required maxlength="254">{{end}}
{{range .Fields}}<label for="f-{{.Name}}">{{.Label}}</label><input class="i" id="f-{{.Name}}" name="{{.Name}}" maxlength="200" {{if eq .Kind "date"}}type="date"{{else if eq .Kind "number"}}type="text" inputmode="decimal"{{else}}type="text"{{end}}>{{end}}
{{if .Checks}}<div class="cs">{{range .Checks}}<label class="c"><input type="checkbox" name="{{.Name}}" value="yes"{{if .On}} checked{{end}}><span>{{.Label}}{{if .About}}<small>{{.About}}</small>{{end}}</span></label>{{end}}</div>{{end}}
{{if .Error}}<p class="e" role="alert">{{.Error}}</p>{{end}}<button>{{.Button}}</button></form>{{end}}
{{with .Then}}<form class="two" method="post" action="{{.Form}}">{{range $k, $v := .Hidden}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}<button>{{.Button}}</button></form>{{end}}
{{if .Link}}<a class="b" href="{{.Link}}">{{.LinkText}}</a>{{end}}</main></body></html>`))

// Leave sends a visitor on after a form. Not with a redirect: a site whose
// Content-Security-Policy says form-action 'self' has the browser block one
// that goes elsewhere. A script that asked for JSON gets the address.
func Leave(w http.ResponseWriter, r *http.Request, to string) {
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"url": to})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = leaveHTML.Execute(w, to)
}

var leaveHTML = template.Must(template.New("leave").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>One moment</title>
<meta http-equiv="refresh" content="0;url={{.}}"><style>body{font:16px/1.5 system-ui,sans-serif;margin:20vh auto;text-align:center;color:#555}a{color:inherit}</style></head><body><a href="{{.}}">Continue</a></body></html>`))
