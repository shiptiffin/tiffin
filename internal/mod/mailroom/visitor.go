package mailroom

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/letter"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// The visitors' side, on every address of a project with a mailroom:
//
//	POST /_tiffin/mail/<topic>   a plain form on the site
//	     /_tiffin/mail/confirm   the link in the email that follows
//	     /_tiffin/mail/stop      the link under every email, and a mail
//	                             program's own unsubscribe button (RFC 8058)
//
// Mail scanners open links, so only a press of a button changes anything.

func (m *Module) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(basePath+"/{topic}", m.site(m.form))
	mux.HandleFunc(basePath+"/confirm", m.site(m.confirm))
	mux.HandleFunc(basePath+"/stop", m.site(m.stop))
	mux.HandleFunc("POST /v1/subscribe", m.app(m.appSubscribe))
	mux.HandleFunc("POST /v1/unsubscribe", m.app(m.appUnsubscribe))
	mux.HandleFunc("POST /v1/forget", m.app(m.appForget))
	mux.HandleFunc("POST /v1/schedule", m.app(m.appSchedule))
	mux.HandleFunc("POST /v1/cancel", m.app(m.appCancel))
	return mux
}

type visit struct {
	*shop
	app, host string
}

func (m *Module) site(h func(http.ResponseWriter, *http.Request, visit)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sitepage.Headers(w)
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
			// Links in emails that went out keep working without the config.
			if !strings.HasPrefix(r.URL.Path, basePath+"/stop") {
				http.NotFound(w, r)
				return
			}
			s = m.bare(r.Context(), site.Project)
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		h(w, r, visit{s, site.App, strings.ToLower(r.Host)})
	}
}

func (v visit) home() (link, text string) { return "/", "Back to " + v.brand.Name }

func (m *Module) say(w http.ResponseWriter, v visit, status int, p sitepage.Page) {
	if p.Link == "" && p.Form == "" {
		p.Link, p.LinkText = v.home()
	}
	sitepage.Write(w, v.brand, status, p)
}

func (m *Module) sorry(w http.ResponseWriter, r *http.Request, v visit, what string, err error) {
	m.p.Log.Error("mailroom: "+what, "project", v.project, "err", err)
	if !errors.Is(err, platform.ErrDatabaseStarting) {
		m.p.Report(context.WithoutCancel(r.Context()), m.problem(v.project, what, "A visitor could not "+what, err.Error()))
	}
	if wantsJSON(r) {
		reply(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Something went wrong on our side. Please try again in a minute."})
		return
	}
	m.say(w, v, http.StatusServiceUnavailable, sitepage.Page{Title: "Sorry, that didn't work", Text: "Something went wrong on our side. Please try again in a minute."})
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// form takes a signup. What it answers never says whether an address was
// known already.
func (m *Module) form(w http.ResponseWriter, r *http.Request, v visit) {
	key := r.PathValue("topic")
	t, ok := v.room.Topics[key]
	if !ok {
		m.say(w, v, http.StatusNotFound, sitepage.Page{Title: "There's nothing to sign up for here", Text: "The page you came from may be out of date."})
		return
	}
	page := sitepage.Page{Title: "Get " + t.Name, Text: t.About, Form: basePath + "/" + key, Email: true, Button: "Sign up"}
	for _, f := range slices.Sorted(maps.Keys(t.Asks)) {
		kind := t.Asks[f]
		page.Fields = append(page.Fields, sitepage.Field{Name: f, Label: fieldLabel(f), Kind: kind})
	}
	if r.Method != http.MethodPost {
		page.Hidden = map[string]string{"back": sitepage.Path(r.URL.Query().Get("back"), basePath)}
		m.say(w, v, http.StatusOK, page)
		return
	}
	refuse := func(status int, why string) {
		if wantsJSON(r) {
			reply(w, status, map[string]any{"ok": false, "error": why})
			return
		}
		page.Error, page.Hidden = why, map[string]string{"back": sitepage.Path(r.FormValue("back"), basePath)}
		m.say(w, v, status, page)
	}
	if !sitepage.Own(r) {
		refuse(http.StatusForbidden, "Please sign up on the site itself.")
		return
	}
	address, ok := cleanAddress(r.FormValue("email"))
	if !ok {
		refuse(http.StatusBadRequest, "That doesn't look like an email address.")
		return
	}
	got, err := facts(t, r.FormValue)
	if err != nil {
		refuse(http.StatusBadRequest, err.Error())
		return
	}
	now := m.now()
	if !m.limit.Allow(now, "form:"+sitepage.ClientIP(r), 30) {
		refuse(http.StatusTooManyRequests, "Please wait a while before signing up again.")
		return
	}
	from := sitepage.CameFrom(r)
	back := sitepage.Path(r.FormValue("back"), basePath)
	bot := r.FormValue("website") != "" // a field nobody sees
	if !bot && m.limit.Allow(now, "address:"+v.project+":"+address, 6) {
		words := "Get " + t.Name
		if t.About != "" {
			words += ". " + t.About
		}
		in := signup{Email: address, Name: oneLine(r.FormValue("name"), 100), Facts: got, Page: strings.SplitN(from, "?", 2)[0], Back: back, How: "form", Words: words}
		x, err := m.ask(context.WithoutCancel(r.Context()), v.project, key, in)
		if err != nil {
			m.sorry(w, r, v, "sign up", err)
			return
		}
		if x.send {
			go m.mailConfirm(context.WithoutCancel(r.Context()), v, key, address, x)
		}
		m.note(r, v, key, in.Page)
	}
	if wantsJSON(r) {
		reply(w, http.StatusOK, map[string]any{"ok": true, "confirm": true})
		return
	}
	if r.FormValue("back") != "" && back != "/" {
		u, _ := url.Parse(back) // checked by Path
		q := u.Query()
		q.Set("mail", "confirm")
		u.RawQuery = q.Encode()
		http.Redirect(w, r, u.String(), http.StatusSeeOther)
		return
	}
	m.say(w, v, http.StatusOK, sitepage.Page{Title: "Check your email", Text: "We sent a link to " + address + ". Press the button in it and you're in. If you don't see it in a few minutes, look in your spam folder.", Link: sitepage.Path(orRoot(from), basePath), LinkText: "Back to " + v.brand.Name})
}

func orRoot(s string) string {
	if s == "" {
		return "/"
	}
	return s
}

// fieldLabel makes a label of a field's name: examDate is Exam date.
func fieldLabel(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			b.WriteByte(' ')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return sitepage.Words(b.String())
}

// note puts the signup in the visitor's visit.
func (m *Module) note(r *http.Request, v visit, topic, page string) {
	c, err := r.Cookie(edge.ConsentCookie)
	if r.Header.Get("Sec-GPC") == "1" || r.Header.Get("DNT") == "1" || err == nil && c.Value == "no" {
		return
	}
	m.noteVisit(context.WithoutCancel(r.Context()), v, topic, page, sitepage.ClientIP(r), r.UserAgent())
}

func (m *Module) noteVisit(ctx context.Context, v visit, topic, page, ip, ua string) {
	if rec := m.visits(); rec != nil {
		rec.NoteVisit(ctx, platform.VisitNote{Project: v.project, App: v.app, URL: "https://" + v.host + orRoot(page), IP: ip, UA: ua, Event: "signup", Props: map[string]any{"topic": topic}})
	}
}

// confirmKey names one signup: who, for what and when they asked.
func (m *Module) confirmKey(ctx context.Context, topic string, x pending) (string, error) {
	at := keyTime(x.at)
	mac, err := m.mac(ctx, "confirm:"+x.uid+":"+topic+":"+at, 32)
	return x.uid + "." + topic + "." + at + "." + mac, err
}

func keyTime(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 36) }

// timeKey reads keyTime; zero when it is none, or older than good.
func (m *Module) timeKey(s string, good time.Duration) time.Time {
	ms, err := strconv.ParseInt(s, 36, 64)
	if t := time.UnixMilli(ms).UTC(); err == nil && m.now().Before(t.Add(good)) {
		return t
	}
	return time.Time{}
}

func (m *Module) mailConfirm(ctx context.Context, v visit, topic, address string, x pending) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	key, err := m.confirmKey(ctx, topic, x)
	if err == nil {
		t := v.room.Topics[topic]
		about := ""
		if t.About != "" {
			about = "\n\n> " + letter.Plain(t.About)
		}
		// Nothing a visitor typed is in it: the address may be somebody else's.
		foot := []string{"Didn't ask for this? Do nothing, and you won't hear from us."}
		if a := v.address(); a != "" {
			foot = append(foot, letter.Plain(a))
		}
		err = m.send(ctx, v.project, email.Message{To: []string{address}, Subject: "Please confirm: " + t.Name, Letter: &letter.Letter{Brand: v.brand.Letter(),
			Words: "You asked for " + letter.Plain(t.Name) + " from " + letter.Plain(v.brand.Name) + ". Press the button to say that this address is yours." + about + "\n\n" + letter.Button("Yes, sign me up", "https://"+v.host+basePath+"/confirm?k="+key), Foot: foot}})
	}
	if err != nil {
		m.p.Log.Error("mailroom: send a confirmation", "project", v.project, "err", err)
		m.p.Report(ctx, m.problem(v.project, "confirm", "Somebody signed up and could not be sent the link to confirm", err.Error()))
		if err := m.unask(ctx, v.project, topic, x); err != nil {
			m.p.Log.Error("mailroom: take back a signup", "project", v.project, "err", err)
		}
		return
	}
	m.p.Solved(ctx, m.problem(v.project, "confirm", "", ""))
}

func (m *Module) confirm(w http.ResponseWriter, r *http.Request, v visit) {
	key := r.FormValue("k")
	part := strings.Split(key, ".")
	good, asked := len(part) == 4, time.Time{}
	if good {
		want, err := m.mac(r.Context(), "confirm:"+part[0]+":"+part[1]+":"+part[2], 32)
		if err != nil {
			m.sorry(w, r, v, "confirm", err)
			return
		}
		asked = m.timeKey(part[2], askGood)
		good = hmac.Equal([]byte(want), []byte(part[3])) && !asked.IsZero()
	}
	old := sitepage.Page{Title: "That link is too old", Text: "Only the button in the newest email works, for 7 days. Please sign up once more on the site."}
	if !good {
		m.say(w, v, http.StatusOK, old)
		return
	}
	t, ok := v.room.Topics[part[1]]
	if !ok {
		m.say(w, v, http.StatusOK, old)
		return
	}
	if r.Method != http.MethodPost || !sitepage.Own(r) {
		m.say(w, v, http.StatusOK, sitepage.Page{Title: "Get " + t.Name + "?", Text: t.About, Form: basePath + "/confirm", Hidden: map[string]string{"k": key}, Button: "Yes, sign me up"})
		return
	}
	_, back, ok, err := m.join(context.WithoutCancel(r.Context()), v.project, part[1], byUID(r.Context(), part[0]), nil, asked)
	switch {
	case errors.Is(err, errNobody), err == nil && !ok:
		m.say(w, v, http.StatusOK, old)
	case err != nil:
		m.sorry(w, r, v, "confirm", err)
	default:
		m.say(w, v, http.StatusOK, sitepage.Page{Title: "You're in", Text: "You'll get " + t.Name + " by email. Every one has a link at the end to stop them.", Link: sitepage.Path(orRoot(back), basePath), LinkText: "Back to " + v.brand.Name})
	}
}

func byUID(ctx context.Context, uid string) func(platdb.Tx, time.Time) (*person, error) {
	return func(tx platdb.Tx, _ time.Time) (*person, error) {
		return onePerson(ctx, tx, `p.uid = $2 FOR UPDATE`, uid)
	}
}

// stop is where every email's unsubscribe link leads.
func (m *Module) stop(w http.ResponseWriter, r *http.Request, v visit) {
	ctx := context.WithoutCancel(r.Context())
	key := r.URL.Query().Get("k")
	if key == "" {
		key = r.FormValue("k")
	}
	part := strings.Split(key, ".")
	good := len(part) == 3
	if good {
		want, err := m.mac(ctx, "stop:"+part[0]+":"+part[1], 24)
		if err != nil {
			m.sorry(w, r, v, "unsubscribe", err)
			return
		}
		good = hmac.Equal([]byte(want), []byte(part[2]))
	}
	if !good {
		m.say(w, v, http.StatusOK, sitepage.Page{Title: "That link isn't complete", Text: "Please use the link at the end of the last email you got."})
		return
	}
	uid, topic := part[0], part[1]
	var p *person
	var on map[string]time.Time
	look := func() error {
		return m.db.In(ctx, v.project, func(tx platdb.Tx) (err error) {
			if p, err = onePerson(ctx, tx, `p.uid = $2`, uid); err == nil {
				on, err = topicsOf(ctx, tx, p.id)
			}
			return err
		})
	}
	gone := sitepage.Page{Title: "You're unsubscribed", Text: "You won't get any more of these emails."}
	err := look()
	if errors.Is(err, errNobody) { // deleted: they get nothing
		m.say(w, v, http.StatusOK, gone)
		return
	}
	if err != nil {
		m.sorry(w, r, v, "unsubscribe", err)
		return
	}
	hidden := map[string]string{"k": key}
	if r.Method != http.MethodPost {
		m.say(w, v, http.StatusOK, m.stopPage(v, p, on, hidden, ""))
		return
	}
	// A mail program's own button. It says so in the body; it is not our page.
	if r.PostFormValue("List-Unsubscribe") == "One-Click" {
		var topics []string
		if topic != "" {
			topics = []string{topic}
		}
		if _, err := m.leave(ctx, v.project, uid, topics, "mail program", "stopped"); err != nil && !errors.Is(err, errNobody) {
			http.Error(w, "please try again", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	if !sitepage.Own(r) {
		m.say(w, v, http.StatusForbidden, m.stopPage(v, p, on, hidden, "Please press the button once more."))
		return
	}
	var left time.Time
	undone := false
	switch r.PostFormValue("do") {
	case "all":
		left, err = m.leave(ctx, v.project, uid, nil, "link", "stopped")
	case "back":
		// Only what the page before did, and only for as long as it may
		// still be open: the link in an old email must not undo a no.
		at, mac, _ := strings.Cut(r.PostFormValue("undo"), ".")
		var want string
		if want, err = m.mac(ctx, "undo:"+uid+":"+at, 24); err == nil && hmac.Equal([]byte(want), []byte(mac)) {
			if t := m.timeKey(at, time.Hour); !t.IsZero() {
				undone, err = m.back(ctx, v.project, uid, t)
			}
		}
	case "choose":
		var off []string
		for _, t := range slices.Sorted(maps.Keys(on)) {
			if r.PostFormValue("t-"+t) != "yes" {
				off = append(off, t)
			}
		}
		if len(off) > 0 {
			left, err = m.leave(ctx, v.project, uid, off, "link", "")
		}
	default:
		m.say(w, v, http.StatusOK, m.stopPage(v, p, on, hidden, ""))
		return
	}
	if err == nil {
		err = look()
	}
	if err != nil {
		m.sorry(w, r, v, "unsubscribe", err)
		return
	}
	switch do := r.PostFormValue("do"); {
	case do == "back" && !undone:
		m.say(w, v, http.StatusOK, sitepage.Page{Title: "That took a little long", Text: "To get the emails again, please sign up once more on the site."})
	case do == "back":
		m.say(w, v, http.StatusOK, sitepage.Page{Title: "Welcome back", Text: "Nothing has changed: you'll get the emails as before."})
	case do == "choose" && len(on) > 0:
		m.say(w, v, http.StatusOK, sitepage.Page{Title: "Saved", Text: "From now on you only get what you chose."})
	default:
		if !left.IsZero() {
			mac, err := m.mac(ctx, "undo:"+uid+":"+keyTime(left), 24)
			if err != nil {
				m.sorry(w, r, v, "unsubscribe", err)
				return
			}
			gone.Then = &sitepage.Second{Form: basePath + "/stop", Button: "That was a mistake, put me back", Hidden: map[string]string{"k": key, "do": "back", "undo": keyTime(left) + "." + mac}}
		}
		gone.Link, gone.LinkText = v.home()
		m.say(w, v, http.StatusOK, gone)
	}
}

func (m *Module) stopPage(v visit, p *person, on map[string]time.Time, hidden map[string]string, problem string) sitepage.Page {
	if p.stopped != nil {
		return sitepage.Page{Title: "You're unsubscribed", Text: p.Email + " doesn't get any of these emails."}
	}
	if len(on) < 2 {
		what := "emails from " + v.brand.Name
		for t := range on {
			if x := v.room.Topics[t]; x.Name != "" {
				what = x.Name
			}
		}
		hidden["do"] = "all"
		return sitepage.Page{Title: "Unsubscribe?", Text: p.Email + " will stop getting " + what + ". Receipts and sign-in links still arrive.", Form: basePath + "/stop", Hidden: hidden, Button: "Unsubscribe", Error: problem}
	}
	var l []sitepage.Check
	for _, t := range slices.Sorted(maps.Keys(on)) {
		x := v.room.Topics[t]
		if x.Name == "" {
			x.Name = sitepage.Words(t)
		}
		l = append(l, sitepage.Check{Name: "t-" + t, Label: x.Name, About: x.About, On: true})
	}
	all := maps.Clone(hidden)
	hidden["do"], all["do"] = "choose", "all"
	return sitepage.Page{Title: "Which emails do you want?", Text: "This is what " + p.Email + " gets from " + v.brand.Name + ".", Form: basePath + "/stop", Hidden: hidden, Checks: l, Button: "Save", Error: problem,
		Then: &sitepage.Second{Form: basePath + "/stop", Hidden: all, Button: "Stop all of them"}}
}

// bare is a project whose config has no mailroom any more.
func (m *Module) bare(ctx context.Context, project string) *shop {
	return &shop{project: project, room: &emptyRoom, brand: sitepage.BrandOf(ctx, m.p, m.sites, project)}
}
