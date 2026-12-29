package payments

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/stripeapi"
)

// The buyers' side, on every address of a project that sells:
//
//	POST /_tiffin/pay/<offer>    a plain form on the site: off to the payment page
//	GET  /_tiffin/pay/go/<order> the same for a checkout the site's server made
//	GET  /_tiffin/pay/done       back from the payment page
//	     /_tiffin/pay/restore    an emailed link, for another device
//	     /_tiffin/pay/open       that link
//	GET  /_tiffin/pay/manage     card, invoices, cancelling
//	GET  /_tiffin/pay/access     what is open to this visitor, for a static page

const (
	// cookieName: what tells a browser that bought without an account.
	cookieName = "__Host-tiffin-pay"
	cookieDays = 400 // the longest browsers keep one

	restoreGood = 30 * time.Minute
	mailGood    = 7 * 24 * time.Hour // the link in the purchase email
)

// limiter counts per key in memory, over an hour.
type limiter struct {
	mu   sync.Mutex
	from time.Time
	n    map[string]int
}

func (l *limiter) reset(now time.Time) { l.from, l.n = now, map[string]int{} }

func (l *limiter) allow(now time.Time, key string, most int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.from) >= time.Hour {
		l.reset(now)
	}
	l.n[key]++
	return l.n[key] <= most
}

func (m *Module) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(basePath+"/{offer}", m.site(m.pay))
	mux.HandleFunc(basePath+"/go/{order}", m.site(m.goOn))
	mux.HandleFunc(basePath+"/done", m.site(m.done))
	mux.HandleFunc(basePath+"/restore", m.site(m.restore))
	mux.HandleFunc(basePath+"/open", m.site(m.openLink))
	mux.HandleFunc(basePath+"/manage", m.site(m.manage))
	mux.HandleFunc(basePath+"/access", m.site(m.visitorAccess))
	mux.HandleFunc("POST /v1/access", m.app(m.appAccess))
	mux.HandleFunc("POST /v1/checkout", m.app(m.appCheckout))
	mux.HandleFunc("POST /v1/manage", m.app(m.appManage))
	return mux
}

// visit is a request from a visitor of a project's site.
type visit struct {
	project, app, host string
	s                  *manifest.Payments
	brand              brand
}

// site finds the project a visitor's request is for. Only its live addresses
// are known here, so a preview can't sell.
func (m *Module) site(h func(http.ResponseWriter, *http.Request, visit)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex")
		w.Header().Set("Referrer-Policy", "same-origin")
		site, ok := m.sites.Lookup(r.Context(), r.Host, "/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		s, err := m.spec(r.Context(), site.Project)
		if err != nil {
			http.Error(w, "please try again", http.StatusServiceUnavailable)
			return
		}
		if s == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r, visit{site.Project, site.App, strings.ToLower(r.Host), s, m.brand(r.Context(), site.Project, s)})
	}
}

// ownPage: the request comes from a page of the same site. A browser that
// hides the address still says so in Sec-Fetch-Site.
func ownPage(r *http.Request) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" {
		return s == "same-origin"
	}
	o, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && o.Host != "" && strings.EqualFold(o.Host, r.Host)
}

func secret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func browserOf(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil && len(c.Value) == 43 {
		return c.Value
	}
	return ""
}

// remember gives the browser its cookie, or keeps the one it has.
func remember(w http.ResponseWriter, r *http.Request) string {
	b := browserOf(r)
	if b == "" {
		b = secret()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: b, Path: "/", MaxAge: cookieDays * 86400, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	return b
}

// askerOf is who a visitor's request speaks for.
func (m *Module) askerOf(ctx context.Context, project string, h http.Header, host, browser string) (asker, user, error) {
	u, err := m.who(ctx, project, h, host)
	if err != nil {
		return asker{}, u, err
	}
	a := asker{Browser: browser}
	if u.ID != "" {
		a.Subject = "user:" + u.ID
		if u.Verified {
			a.Email = u.Email
		}
	}
	return a, u, nil
}

func (m *Module) pay(w http.ResponseWriter, r *http.Request, v visit) {
	key := r.PathValue("offer")
	o, ok := v.s.Offers[key]
	if !ok || o.Server || o.Price == manifest.PriceAny {
		m.page(w, v, http.StatusNotFound, page{Title: "This isn't for sale", Text: "The offer you're looking for isn't available. Please go back to the site and try again.", Link: "/", LinkText: "Back to " + v.brand.Name})
		return
	}
	if r.Method != http.MethodPost {
		back := localPath(r.URL.Query().Get("back"))
		m.page(w, v, http.StatusOK, page{Title: offerName(key, o), Text: o.Description, Form: basePath + "/" + key, Hidden: map[string]string{"back": back}, Button: "Continue to payment"})
		return
	}
	if !ownPage(r) {
		m.page(w, v, http.StatusForbidden, page{Title: "Please try that again", Text: "Go back to the site and press the button there.", Link: "/", LinkText: "Back to " + v.brand.Name})
		return
	}
	if !m.limit.allow(m.now(), "pay:"+clientIP(r), 60) {
		m.page(w, v, http.StatusTooManyRequests, page{Title: "Please wait a little", Text: "You've opened quite a few checkouts. Please try again in an hour.", Link: "/", LinkText: "Back to " + v.brand.Name})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	back := r.FormValue("back")
	if back == "" {
		if ref, err := url.Parse(r.Referer()); err == nil && strings.EqualFold(ref.Host, r.Host) {
			back = ref.RequestURI()
		}
	}
	a, u, err := m.askerOf(r.Context(), v.project, r.Header, r.Host, remember(w, r))
	var out *sale
	if err == nil {
		out, err = m.sell(context.WithoutCancel(r.Context()), v.project, v.s, key, buyer{asker: a, Mail: u.Email, Host: v.host, Back: back}, Terms{})
	}
	if err != nil {
		m.sorry(w, r, v, "checkout", err)
		return
	}
	if out.State == "checkout" {
		m.note(r, v, "checkout", out.Order)
	}
	m.leave(w, r, out.URL)
}

// leave sends the buyer on. Not with a redirect: a site whose
// Content-Security-Policy says form-action 'self' has the browser block the
// one that follows a form.
func (m *Module) leave(w http.ResponseWriter, r *http.Request, to string) {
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

// goOn gives the browser its cookie on the way to a checkout that the site's
// server made without knowing the browser. The first one there is the buyer.
func (m *Module) goOn(w http.ResponseWriter, r *http.Request, v visit) {
	uid, mac, _ := strings.Cut(r.PathValue("order"), ".")
	want, err := m.goMAC(r.Context(), uid)
	if err != nil || mac != want {
		http.NotFound(w, r)
		return
	}
	o, err := m.store.order(r.Context(), v.project, uid)
	if errors.Is(err, errNoOrder) {
		http.NotFound(w, r)
		return
	}
	if err == nil && o.Status == "open" && o.For == "" {
		_, err = m.store.claim(r.Context(), v.project, o, remember(w, r))
	}
	if err != nil {
		m.sorry(w, r, v, "checkout", err)
		return
	}
	to := o.sessionURL
	if o.Status != "open" || o.sessionEnds != nil && m.now().After(*o.sessionEnds) || to == "" {
		to = localPath(o.back)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// done is where the payment page sends a buyer back to. The address itself
// opens nothing: what is open goes by the browser's cookie or the account.
func (m *Module) done(w http.ResponseWriter, r *http.Request, v visit) {
	q := r.URL.Query()
	o, err := m.store.order(r.Context(), v.project, q.Get("order"))
	if errors.Is(err, errNoOrder) || err == nil && (o.session == "" || o.session != q.Get("session_id")) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err == nil && o.Status != "paid" {
		o, err = m.settle(context.WithoutCancel(r.Context()), v.project, o.ID)
	}
	if err != nil {
		m.p.Log.Error("payments: settle on return", "project", v.project, "order", q.Get("order"), "err", err)
		n, _ := strconv.Atoi(q.Get("n"))
		if n < 5 {
			q.Set("n", strconv.Itoa(n+1))
			w.Header().Set("Refresh", "3;url="+basePath+"/done?"+q.Encode())
			m.page(w, v, http.StatusOK, page{Title: "Checking your payment", Text: "One moment, please. This page goes on by itself."})
			return
		}
		m.failed(r.Context(), v.project, "settle", "A sale could not be checked with Stripe", err)
		m.page(w, v, http.StatusOK, page{Title: "Thank you", Text: "We're still confirming your payment with the bank. We'll email you as soon as it's through, usually within a few minutes. There's no need to pay again.", Link: localPath("/"), LinkText: "Back to " + v.brand.Name})
		return
	}
	if o.Status == "expired" {
		m.page(w, v, http.StatusOK, page{Title: "The payment didn't go through", Text: "You haven't been charged. Please go back and try again, or use another way to pay.", Link: localPath(o.back), LinkText: "Back to " + v.brand.Name})
		return
	}
	if o.Status != "paid" {
		m.page(w, v, http.StatusOK, page{Title: "Thank you", Text: "Your bank is still working on the payment, which can take a few days. We'll email you as soon as it's through. There's no need to pay again.", Link: localPath(o.back), LinkText: "Back to " + v.brand.Name})
		return
	}
	m.note(r, v, "purchase", o)
	// The page's own analytics joins the visit to the sale by this id.
	http.Redirect(w, r, withQuery(localPath(o.back), "session_id", o.session), http.StatusSeeOther)
}

func withQuery(path, k, v string) string {
	u, err := url.Parse(path)
	if err != nil {
		return path
	}
	q := u.Query()
	q.Set(k, v)
	u.RawQuery = q.Encode()
	return u.String()
}

// note puts a step of the sale in the buyer's visit, once.
func (m *Module) note(r *http.Request, v visit, event string, o *Order) {
	c, err := r.Cookie(edge.ConsentCookie)
	rec := m.p.Visits()
	if rec == nil || o == nil || r.Header.Get("Sec-GPC") == "1" || r.Header.Get("DNT") == "1" || err == nil && c.Value == "no" || !m.limit.allow(m.now(), event+":"+o.ID, 1) {
		return
	}
	rec.NoteVisit(context.WithoutCancel(r.Context()), platform.VisitNote{Project: v.project, App: v.app, URL: "https://" + v.host + strings.SplitN(localPath(o.back), "?", 2)[0], IP: clientIP(r), UA: r.UserAgent(),
		Event: event, Props: map[string]any{"offer": o.Offer}})
}

const restoreSent = "If anything was bought with that address, a link is on its way. It works once, for 30 minutes. Remember to look in your spam folder too."

func (m *Module) restore(w http.ResponseWriter, r *http.Request, v visit) {
	form := page{Title: "Get back in", Text: "Type the email address you paid with. We'll send you a link that opens your purchase on this device.", Form: basePath + "/restore", Email: true, Button: "Email me a link"}
	if r.Method != http.MethodPost {
		m.page(w, v, http.StatusOK, form)
		return
	}
	if !ownPage(r) {
		m.page(w, v, http.StatusForbidden, form)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	a, err := mail.ParseAddress(r.FormValue("email"))
	if err != nil || len(a.Address) > 254 {
		form.Error = "That doesn't look like an email address."
		m.page(w, v, http.StatusBadRequest, form)
		return
	}
	if !m.limit.allow(m.now(), "restore:"+clientIP(r), 12) {
		form.Error = "Please wait a while before asking for another link."
		m.page(w, v, http.StatusTooManyRequests, form)
		return
	}
	// The same answer whether the address bought something, in the same time.
	if to := cleanEmail(a.Address); m.limit.allow(m.now(), "restore:"+v.project+":"+to, 4) {
		go m.sendLink(context.WithoutCancel(r.Context()), v.project, v.s, v.host, to)
	}
	m.page(w, v, http.StatusOK, page{Title: "Check your email", Text: restoreSent, Link: "/", LinkText: "Back to " + v.brand.Name})
}

// openLink is the emailed link. Mail scanners open links, so it takes a press
// of the button to spend one.
func (m *Module) openLink(w http.ResponseWriter, r *http.Request, v visit) {
	if r.Method != http.MethodPost {
		m.page(w, v, http.StatusOK, page{Title: "Welcome back", Text: "Press the button to open your purchase on this device.", Form: basePath + "/open", Hidden: map[string]string{"key": r.URL.Query().Get("key")}, Button: "Open on this device"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if !ownPage(r) || !m.limit.allow(m.now(), "open:"+clientIP(r), 60) {
		m.page(w, v, http.StatusForbidden, page{Title: "Please try that again", Text: "Open the link in your email once more.", Link: basePath + "/restore", LinkText: "Get a new link"})
		return
	}
	ok, orders, err := m.store.useLink(r.Context(), v.project, r.FormValue("key"), remember(w, r), m.now())
	if err != nil {
		m.sorry(w, r, v, "restore", err)
		return
	}
	to := "/"
	for _, o := range orders {
		if o.open(m.now(), v.s.GraceOn()) {
			to = localPath(o.back)
			break
		}
	}
	if !ok {
		m.page(w, v, http.StatusOK, page{Title: "That link has been used", Text: "Links work once. Type the email address you paid with and we'll send you a new one.", Form: basePath + "/restore", Email: true, Button: "Email me a link"})
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (m *Module) manage(w http.ResponseWriter, r *http.Request, v visit) {
	back := localPath(r.URL.Query().Get("back"))
	a, _, err := m.askerOf(r.Context(), v.project, r.Header, r.Host, browserOf(r))
	var to string
	if err == nil {
		to, err = m.manageURL(r.Context(), v.project, v.s, a, v.host, back)
	}
	if err != nil {
		m.sorry(w, r, v, "manage", err)
		return
	}
	if to == "" {
		m.page(w, v, http.StatusOK, page{Title: "Get back in", Text: "We don't see a subscription on this device. If you have an account, sign in first. If not, type the email address you paid with and we'll send you a link.", Form: basePath + "/restore", Email: true, Button: "Email me a link"})
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// manageURL is Stripe's page for the asker's subscription: an open one if
// there is one, else their latest. "" without any.
func (m *Module) manageURL(ctx context.Context, project string, s *manifest.Payments, a asker, host, back string) (string, error) {
	mine, err := m.store.of(ctx, project, a)
	if err != nil {
		return "", err
	}
	var best *Order
	for _, o := range mine {
		if o.Subscription != "" && o.Customer != "" && (best == nil || !best.open(m.now(), true) && o.open(m.now(), true)) {
			best = o
		}
	}
	if best == nil {
		return "", nil
	}
	acct, err := hooks.SettleAccount(ctx, project, s.Account, s.Test)
	if err != nil {
		return "", err
	}
	items := map[string]item{}
	if acct.Source == best.Account { // its plans can only be offered on the account it is on
		if items, err = m.catalog(ctx, project, s, acct); err != nil {
			return "", err
		}
	}
	return m.portalFor(ctx, project, s, items, best, host, back)
}

func (m *Module) visitorAccess(w http.ResponseWriter, r *http.Request, v visit) {
	a, _, err := m.askerOf(r.Context(), v.project, r.Header, r.Host, browserOf(r))
	var out Access
	if err == nil {
		out, err = m.access(r.Context(), v.project, v.s, a)
	}
	if err != nil {
		reply(w, http.StatusServiceUnavailable, map[string]string{"error": "please try again"})
		return
	}
	reply(w, http.StatusOK, out)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// sorry tells the visitor that it is us, not them, and the owner what it was.
func (m *Module) sorry(w http.ResponseWriter, r *http.Request, v visit, what string, err error) {
	m.p.Log.Error("payments: "+what, "project", v.project, "err", err)
	if !errors.Is(err, platform.ErrDatabaseStarting) {
		m.failed(r.Context(), v.project, what, map[string]string{"checkout": "A buyer could not get to the payment page", "manage": "A subscriber could not get to their billing page"}[what], err)
	}
	m.page(w, v, http.StatusServiceUnavailable, page{Title: "Sorry, that didn't work", Text: "Something went wrong on our side and nothing was charged. Please try again in a minute.", Link: "/", LinkText: "Back to " + v.brand.Name})
}

func (m *Module) failed(ctx context.Context, project, group, title string, err error) {
	if title == "" {
		title = "Payments: " + group + " failed"
	}
	detail := err.Error()
	if stripeapi.Denied(err) {
		detail += "\nThe Stripe key lacks a permission; tiffin payments connect takes a new one for the same account."
	}
	m.p.Report(context.WithoutCancel(ctx), m.problem(project, group, title, detail))
}

// clientIP is the visitor's address: the edge appends it to X-Forwarded-For.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// ---- the pages ----

type page struct {
	Title, Text, Error string
	Form, Button       string
	Email              bool
	Hidden             map[string]string
	Link, LinkText     string

	Site, Icon   string
	Color, Text2 template.CSS
}

func (m *Module) page(w http.ResponseWriter, v visit, status int, p page) {
	p.Site, p.Color, p.Text2 = v.brand.Name, "#1a1a1a", "#fff"
	if v.brand.Icon != "" {
		p.Icon = v.s.Icon
	}
	if v.brand.Color != "" { // checked to be #rrggbb
		p.Color = template.CSS(v.brand.Color)
		if light(v.brand.Color) {
			p.Text2 = "#111"
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = pageHTML.Execute(w, p)
}

// light reports whether dark text reads better on a color.
func light(hex string) bool {
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return err == nil && 299*(n>>16&255)+587*(n>>8&255)+114*(n&255) > 160_000
}

var pageHTML = template.Must(template.New("page").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex">
<title>{{.Title}} · {{.Site}}</title><style>
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:#f6f6f4;color:#1a1a1a;font:17px/1.55 system-ui,-apple-system,"Segoe UI",sans-serif}
main{width:100%;max-width:440px;background:#fff;border:1px solid #e4e4e0;border-radius:14px;padding:32px}
.site{display:flex;align-items:center;gap:10px;margin:0 0 20px;font-size:15px;color:#55554f}.site img{width:28px;height:28px;border-radius:6px}
h1{margin:0 0 8px;font-size:25px;line-height:1.25;text-wrap:balance}p{margin:0 0 20px}label{display:block;margin:0 0 6px;font-size:15px}
input[type=email]{width:100%;font:inherit;padding:12px 14px;border:1px solid #8a8a82;border-radius:9px;background:#fff;color:inherit;margin:0 0 14px}
button,.b{display:inline-block;width:100%;font:inherit;font-weight:600;text-align:center;text-decoration:none;padding:12px 18px;border:0;border-radius:9px;background:{{.Color}};color:{{.Text2}};cursor:pointer}
:focus-visible{outline:3px solid #6a9bff;outline-offset:2px}.e{color:#a3231a;font-size:15px;margin:0 0 14px}
</style></head><body><main><p class="site">{{if .Icon}}<img src="{{.Icon}}" alt="">{{end}}<span>{{.Site}}</span></p><h1>{{.Title}}</h1>{{if .Text}}<p>{{.Text}}</p>{{end}}
{{if .Form}}<form method="post" action="{{.Form}}">{{range $k, $v := .Hidden}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
{{if .Email}}<label for="email">Email address</label><input id="email" type="email" name="email" autocomplete="email" required maxlength="254">{{end}}
{{if .Error}}<p class="e" role="alert">{{.Error}}</p>{{end}}<button>{{.Button}}</button></form>{{end}}
{{if .Link}}<a class="b" href="{{.Link}}">{{.LinkText}}</a>{{end}}</main></body></html>`))

// mainHost is the address people know a project by: its own domain first.
func (m *Module) mainHost(ctx context.Context, project string) string {
	hosts := m.sites.Hosts(ctx, project, "")
	own := func(h string) bool { return !strings.HasSuffix(h, "."+m.p.AppsDomain()) && !strings.HasPrefix(h, "*") }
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
