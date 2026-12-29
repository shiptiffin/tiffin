package mailroom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/ids"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type obj = map[string]any

type gone struct {
	id, project string
	msg         email.Message
}

type fixture struct {
	t     *testing.T
	m     *Module
	p     *platform.Platform
	api   http.Handler
	site  http.Handler
	owner string

	mu     sync.Mutex
	at     time.Time
	sent   []gone          // taken by email under an id
	mails  []email.Message // sent plainly: confirmations and tests
	status map[string]string
	writes func(asked) (Written, error)
	fail   error // of handing over
	home   string
}

const school = `{"project":"school","apps":{"web":{"routes":["school.test"]}},"services":{"email":{},
	"payments":{"offers":{"pack":{"price":"29 USD","name":"Exam Pack","lasts":"90 days"},"book":{"price":"19 USD"}}},
	"mailroom":{"name":"Exam School","address":"PO Box 1, Austin, TX","write":"/api/mail",
	"topics":{"tips":{"name":"Study tips","about":"One email a week.","asks":{"examDate":"date"}},"news":{"name":"News"}},
	"emails":{
		"welcome":{"joins":"tips","subject":"Hi {name|there}","words":"Welcome, {name|friend}.\n\n[Practice](/practice)"},
		"later":{"joins":"tips","after":"3 days","subject":"Still there?","words":"Hello."},
		"week":{"date":"examDate","before":"7 days","unless":"pack","subject":"One week left","words":"Your exam is on {examDate}."},
		"thanks":{"buys":"any","after":"2 days","subject":"How is it?","words":"You bought {offer}."},
		"ends":{"ends":"pack","before":"3 days","subject":"It ends soon","words":"{offer} ends {until}."},
		"cart":{"abandons":"pack","after":"1 day","subject":"Your {offer}","words":"[Finish](/buy)"},
		"room":{"app":true,"subject":"Booking {code}","words":"See you in room {room}."},
		"score":{"app":true}}}}}`

// loud fails the test on every error that is only logged.
type loud struct{ t *testing.T }

func (l loud) Enabled(_ context.Context, v slog.Level) bool { return v >= slog.LevelError }
func (l loud) WithAttrs([]slog.Attr) slog.Handler           { return l }
func (l loud) WithGroup(string) slog.Handler                { return l }
func (l loud) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool { r.Message += " " + a.String(); return true })
	l.t.Error(r.Message)
	return nil
}

type noted struct{ all []platform.VisitNote }

func (n *noted) CurrentVisit(context.Context, string, string, string) string { return "" }
func (n *noted) NoteVisit(_ context.Context, v platform.VisitNote)           { n.all = append(n.all, v) }

func setup(t *testing.T, config string) *fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	root := t.TempDir()
	db, err := state.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tm := tokens.NewManager(db)
	owner, _, err := tm.Bootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sec, err := platform.OpenSecrets(db, root)
	if err != nil {
		t.Fatal(err)
	}
	p := &platform.Platform{DB: db, Tokens: tm, Engine: change.NewEngine(db), Secrets: sec, Home: root, DataRoot: root, Domain: "box.test",
		PublicURL: "https://dashboard.box.test", Log: slog.New(loud{t})}
	f := &fixture{t: t, p: p, owner: owner, at: time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC), status: map[string]string{}, home: "one", m: mod}
	f.m.setup(p, pgtest.Open(t, db))
	f.m.secret.Store([]byte("0123456789abcdef0123456789abcdef"))
	f.m.now = f.now
	f.m.home = func() string { return f.home }
	f.m.once = func(_ context.Context, project, id string, msg email.Message) (*email.Result, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.fail != nil {
			return nil, f.fail
		}
		if !slices.ContainsFunc(f.sent, func(g gone) bool { return g.id == id }) {
			f.sent = append(f.sent, gone{id, project, msg})
		}
		return &email.Result{ID: id}, nil
	}
	f.m.send = func(_ context.Context, _ string, msg email.Message) error {
		if msg.Letter != nil {
			var err error
			if msg.HTML, msg.Text, err = msg.Letter.Render(); err != nil {
				return err
			}
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.mails = append(f.mails, msg)
		return nil
	}
	f.m.status = func(_ context.Context, _, id string) (string, string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if s := f.status[id]; s != "" {
			return s, "of " + s
		}
		return email.StatusSent, ""
	}
	f.m.write = func(_ context.Context, project, path string, body []byte) ([]byte, error) {
		if project != "school" || path != "/api/mail" {
			t.Errorf("asked %s %s", project, path)
		}
		var a asked
		if err := json.Unmarshal(body, &a); err != nil {
			t.Error(err)
		}
		w, err := f.writes(a)
		if err != nil {
			return nil, err
		}
		return json.Marshal(w)
	}
	f.api = api.New(api.Deps{DB: db, Engine: p.Engine, Tokens: tm, Platform: p}).Handler()
	f.site = f.m.handler()
	if config != "" {
		f.apply(config)
	}
	return f
}

func (f *fixture) apply(config string) {
	f.t.Helper()
	ctx := context.Background()
	man, err := manifest.Parse([]byte(config))
	if err != nil {
		f.t.Fatal(err)
	}
	res, err := change.Resources(man)
	if err != nil {
		f.t.Fatal(err)
	}
	plan, err := f.p.Engine.Plan(ctx, man.Project, res)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.p.Engine.Apply(ctx, change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "test"}, Authorize: func(*change.Plan) error { return nil }}); err != nil {
		f.t.Fatal(err)
	}
	f.m.sites.Invalidate()
	for _, x := range platform.Modules() {
		if r, ok := res[change.KindService+"/email"]; ok && x.Name() == "email" {
			if err := x.(platform.Reconciler).Reconcile(ctx, f.p, man.Project, change.KindService+"/email", r.Spec); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	if r, ok := res[change.KindService+"/mailroom"]; ok {
		if err := f.m.Reconcile(ctx, f.p, man.Project, change.KindService+"/mailroom", r.Spec); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.at
}

// pass lets time go by with the box running: a round every two hours.
func (f *fixture) pass(d time.Duration) {
	f.t.Helper()
	end := f.now().Add(d)
	for {
		f.mu.Lock()
		if f.at = f.at.Add(2 * time.Hour); f.at.After(end) {
			f.at = end
		}
		f.mu.Unlock()
		f.round()
		if !f.now().Before(end) {
			return
		}
	}
}

func (f *fixture) round() {
	f.t.Helper()
	if err := f.m.round(context.Background()); err != nil {
		f.t.Fatal(err)
	}
}

// went are the subjects sent since the last call, with to whom.
func (f *fixture) went() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var l []string
	for _, g := range f.sent {
		if g.project != "" {
			name, _, _ := strings.Cut(g.msg.To[0], "@")
			l = append(l, name+": "+g.msg.Subject)
		}
	}
	for i := range f.sent {
		f.sent[i].project = ""
	}
	return strings.Join(l, "; ")
}

func (f *fixture) last() gone {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent[len(f.sent)-1]
}

func (f *fixture) eq(what, got, want string) {
	f.t.Helper()
	if got != want {
		f.t.Fatalf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func (f *fixture) sql(q string, args ...any) {
	f.t.Helper()
	if err := f.m.db.In(context.Background(), "school", func(tx platdb.Tx) error {
		_, err := tx.Exec(context.Background(), q, append([]any{tx.Project}, args...)...)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) one(q string, args ...any) (s string) {
	f.t.Helper()
	if err := f.m.db.In(context.Background(), "school", func(tx platdb.Tx) error {
		return tx.QueryRow(context.Background(), q, append([]any{tx.Project}, args...)...).Scan(&s)
	}); err != nil {
		f.t.Fatal(err)
	}
	return s
}

// why is what was left out and why.
func (f *fixture) why(name string) string {
	return f.one(`SELECT coalesce(string_agg(why, '; ' ORDER BY id), '') FROM mail.sends WHERE project_id = $1 AND email = $2 AND state = 'skipped'`, name)
}

func (f *fixture) call(method, path string, body any) (int, []byte) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	if body == nil {
		b = nil
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+f.owner)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

func get[T any](f *fixture, method, path string, body any) (out T) {
	f.t.Helper()
	c, b := f.call(method, path, body)
	if c >= 300 {
		f.t.Fatalf("%s %s: %d %s", method, path, c, b)
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			f.t.Fatal(err)
		}
	}
	return out
}

func (f *fixture) app(path string, body obj) (int, obj) {
	f.t.Helper()
	key, err := f.m.appKey(context.Background(), "school")
	if err != nil {
		f.t.Fatal(err)
	}
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/v1/"+path, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	f.site.ServeHTTP(w, r)
	var out obj
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (f *fixture) do(method, path string, form url.Values, head ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, strings.TrimPrefix(path, "https://school.test"), strings.NewReader(form.Encode()))
	r.Host = "school.test"
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://school.test")
	}
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	w := httptest.NewRecorder()
	f.site.ServeHTTP(w, r)
	return w
}

var linkRe = regexp.MustCompile(`https://school\.test/_tiffin/mail/(?:confirm|stop)\?k=[^"\s)>]+`)

// asked waits for the nth confirmation email.
func (f *fixture) asked(n int) email.Message {
	f.t.Helper()
	for range 500 {
		f.mu.Lock()
		if len(f.mails) >= n {
			defer f.mu.Unlock()
			return f.mails[n-1]
		}
		f.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no confirmation email %d", n)
	return email.Message{}
}

// join signs somebody up as the app does for a confirmed address.
func (f *fixture) join(address, topic string, about obj) {
	f.t.Helper()
	if c, out := f.app("subscribe", obj{"email": address, "topic": topic, "about": about, "confirmed": true}); c != 200 || out["state"] != "joined" {
		f.t.Fatalf("join: %d %v", c, out)
	}
}

func (f *fixture) order(address, offer, more string) string {
	f.t.Helper()
	uid := ids.NewAt("order", f.now())
	f.sql(`INSERT INTO sales.orders (project_id, uid, source, live, offer, name, gives, email, created_at, currency) VALUES ($1, $2, 'stripe', true, $3, $3, ARRAY[$3], $4, $5, 'usd')`, uid, offer, address, f.now())
	if more != "" {
		f.sql(`UPDATE sales.orders SET `+more+` WHERE project_id = $1 AND uid = $2`, uid)
	}
	return uid
}

func ts(t time.Time) string { return "'" + t.Format(time.RFC3339) + "'" }

func (f *fixture) paid(address, offer string) string {
	return f.order(address, offer, "status = 'paid', total = 2900, paid_at = "+ts(f.now()))
}

func (f *fixture) person(address string) *PersonView {
	f.t.Helper()
	l := get[struct{ Items []PersonInfo }](f, "GET", "/v1/mailroom/people?project=school&search="+url.QueryEscape(address), nil)
	if len(l.Items) != 1 {
		f.t.Fatalf("%d people for %s", len(l.Items), address)
	}
	v := get[PersonView](f, "GET", "/v1/projects/school/mailroom/people/"+l.Items[0].ID, nil)
	return &v
}

func (v *PersonView) happened() string {
	var l []string
	for _, h := range v.History {
		l = append(l, strings.TrimSpace(h.What+" "+h.Topic))
	}
	slices.Reverse(l)
	return strings.Join(l, ", ")
}

// ----------------------------------------------------------------------------

func TestSignup(t *testing.T) {
	f := setup(t, school)
	form := url.Values{"email": {" Ann@Example.com "}, "name": {"Ann\nBcc: x"}, "examDate": {"2027-01-20"}, "back": {"/tips?a=1"}}
	if w := f.do("GET", basePath+"/tips", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "One email a week.") || !strings.Contains(w.Body.String(), `type="date"`) {
		t.Fatalf("the hosted page: %d %s", w.Code, w.Body)
	}
	if w := f.do("POST", basePath+"/tips", form, "Origin", "https://evil.test"); w.Code != 403 {
		t.Fatalf("another site: %d", w.Code)
	}
	if w := f.do("POST", basePath+"/tips", url.Values{"email": {"nope"}}); w.Code != 400 || !strings.Contains(w.Body.String(), "look like an email") {
		t.Fatalf("bad address: %d", w.Code)
	}
	if w := f.do("POST", basePath+"/tips", url.Values{"email": {"a@example.com"}, "examDate": {"soon"}}); w.Code != 400 {
		t.Fatalf("bad date: %d", w.Code)
	}
	if w := f.do("POST", basePath+"/hats", form); w.Code != 404 {
		t.Fatalf("no topic: %d", w.Code)
	}
	bot := url.Values{"email": {"bot@example.com"}, "website": {"x"}}
	if w := f.do("POST", basePath+"/tips", bot); w.Code != 200 {
		t.Fatalf("a bot is told nothing: %d", w.Code)
	}
	if w := f.do("POST", basePath+"/tips", form); w.Code != 303 || w.Header().Get("Location") != "/tips?a=1&mail=confirm" {
		t.Fatalf("back: %d %s", w.Code, w.Header())
	}
	msg := f.asked(1)
	if msg.To[0] != "ann@example.com" || msg.Subject != "Please confirm: Study tips" || strings.Contains(msg.Text, "Bcc") || !strings.Contains(msg.Text, "PO Box 1") {
		t.Fatalf("%+v", msg)
	}
	f.round()
	f.eq("nothing before the yes", f.went(), "")

	link := linkRe.FindString(msg.Text)
	if w := f.do("GET", link, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Yes, sign me up") {
		t.Fatalf("confirm page: %d %s", w.Code, w.Body)
	}
	f.round()
	f.eq("a scanner opened the link", f.went(), "")
	yes := url.Values{"k": {strings.SplitN(link, "k=", 2)[1]}}
	if w := f.do("POST", basePath+"/confirm", yes); !strings.Contains(w.Body.String(), "in</h1>") || !strings.Contains(w.Body.String(), `/tips?a=1`) {
		t.Fatalf("confirmed: %s", w.Body)
	}
	if w := f.do("POST", basePath+"/confirm", yes); !strings.Contains(w.Body.String(), "in</h1>") {
		t.Fatalf("twice: %s", w.Body)
	}
	f.round()
	f.round()
	f.eq("welcome, once", f.went(), "ann: Hi Ann Bcc: x")
	got := f.last().msg
	for _, want := range []string{"Welcome, Ann Bcc: x.", "https://school.test/practice", "You get this because you signed up for Study tips at Exam School", "PO Box 1, Austin, TX"} {
		if !strings.Contains(got.Text, want) {
			t.Errorf("no %q in\n%s", want, got.Text)
		}
	}
	if got.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" || !strings.HasPrefix(got.Headers["List-Unsubscribe"], "<https://school.test/_tiffin/mail/stop?k=psn_") {
		t.Errorf("%v", got.Headers)
	}
	f.pass(3 * 24 * time.Hour)
	f.eq("three days on", f.went(), "ann: Still there?")
	f.pass(7 * 24 * time.Hour) // to Jan 14
	f.eq("a week before", f.went(), "ann: One week left")
	if !strings.Contains(f.last().msg.Text, "Your exam is on January 20.") {
		t.Error(f.last().msg.Text)
	}
	v := f.person("ann@example.com")
	f.eq("history", v.happened(), "asked tips, joined tips")
	if len(v.Emails) != 3 || v.Facts["examDate"] != "2027-01-20" || v.History[1].Words != "Get Study tips. One email a week." || v.History[1].Page != "" {
		t.Errorf("%+v", v)
	}
	if n := f.one(`SELECT count(*)::text FROM mail.people WHERE project_id = $1 AND email LIKE 'bot%'`); n != "0" {
		t.Error("the bot was written down")
	}
}

// Somebody types another's address again and again.
func TestAskedAgain(t *testing.T) {
	f := setup(t, school)
	ask := func(topic string) {
		if w := f.do("POST", basePath+"/"+topic, url.Values{"email": {"v@example.com"}}, "Accept", "application/json", "X-Forwarded-For", ids.NewAt("x", time.Now())); w.Code != 200 || !strings.Contains(w.Body.String(), `"confirm":true`) {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	count := func(want int) {
		t.Helper()
		f.asked(want)
		time.Sleep(50 * time.Millisecond)
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.mails) != want {
			t.Fatalf("%d confirmations, want %d", len(f.mails), want)
		}
	}
	ask("tips")
	ask("tips")
	count(1)
	ask("news") // another topic needs its own
	count(2)
	for range 5 {
		f.mu.Lock()
		f.at = f.at.Add(20 * time.Minute)
		f.mu.Unlock()
		f.m.limit.Reset(f.now())
		ask("tips")
	}
	count(3)
	// A link that is too old, or tampered with.
	link := linkRe.FindString(f.asked(1).Text)
	if w := f.do("POST", basePath+"/confirm", url.Values{"k": {strings.SplitN(link, "k=", 2)[1] + "0"}}); !strings.Contains(w.Body.String(), "too old") {
		t.Fatal(w.Body)
	}
	f.pass(8 * 24 * time.Hour)
	if w := f.do("POST", basePath+"/confirm", url.Values{"k": {strings.SplitN(link, "k=", 2)[1]}}); !strings.Contains(w.Body.String(), "too old") {
		t.Fatal(w.Body)
	}
	if err := f.m.tidy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := f.one(`SELECT count(*)::text FROM mail.people WHERE project_id = $1`); n != "0" {
		t.Error("kept without a yes")
	}
}

func TestStop(t *testing.T) {
	f := setup(t, school)
	stopOf := func() string {
		return strings.Trim(f.last().msg.Headers["List-Unsubscribe"], "<>")
	}
	f.join("one@example.com", "tips", nil)
	f.round()
	f.went()
	link := stopOf()
	if w := f.do("GET", link, nil); !strings.Contains(w.Body.String(), "will stop getting Study tips") {
		t.Fatal(w.Body)
	}
	// The mail program's button: no cookie, no origin.
	r := httptest.NewRequest("POST", strings.TrimPrefix(link, "https://school.test"), strings.NewReader("List-Unsubscribe=One-Click"))
	r.Host = "school.test"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.site.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, e := range f.person("one@example.com").Emails {
		if e.State == "planned" {
			t.Errorf("%s still looks as if it goes to somebody who left", e.Email)
		}
	}
	for _, e := range get[Status](f, "GET", "/v1/projects/school/mailroom", nil).Emails {
		if e.Waiting != 0 && e.Name != "welcome" { // that one is on its way
			t.Errorf("%s waits for %d", e.Name, e.Waiting)
		}
	}
	f.pass(4 * 24 * time.Hour)
	f.eq("nothing after", f.went(), "")
	f.eq("why", f.why("later"), "They unsubscribed.")

	// On two topics: a choice, and a way back.
	f.join("two@example.com", "tips", nil)
	f.join("two@example.com", "news", nil)
	f.round()
	f.eq("welcome", f.went(), "two: Hi there")
	k := strings.SplitN(stopOf(), "k=", 2)[1]
	if w := f.do("GET", stopOf(), nil); !strings.Contains(w.Body.String(), "Which emails do you want?") {
		t.Fatal(w.Body)
	}
	if w := f.do("POST", basePath+"/stop", url.Values{"k": {k}, "do": {"choose"}, "t-news": {"yes"}}); !strings.Contains(w.Body.String(), "Saved") {
		t.Fatal(w.Body)
	}
	f.eq("topics", strings.Join(f.person("two@example.com").Topics, ","), "news")
	later := func(d time.Duration) {
		f.mu.Lock()
		f.at = f.at.Add(d)
		f.mu.Unlock()
	}
	later(time.Second)
	w = f.do("POST", basePath+"/stop", url.Values{"k": {k}, "do": {"all"}})
	undo := regexp.MustCompile(`name="undo" value="([^"]+)"`).FindStringSubmatch(w.Body.String())
	if undo == nil || !strings.Contains(w.Body.String(), "That was a mistake") {
		t.Fatal(w.Body)
	}
	if v := f.person("two@example.com"); v.Stopped == nil || len(v.Topics) != 0 {
		t.Fatalf("%+v", v)
	}
	back := func(undo string) string {
		return f.do("POST", basePath+"/stop", url.Values{"k": {k}, "do": {"back"}, "topics": {"news,tips"}, "undo": {undo}}).Body.String()
	}
	if s := back(""); strings.Contains(s, "Welcome back") {
		t.Fatal("undone with the link of an email alone")
	}
	if s := back(undo[1]); !strings.Contains(s, "Welcome back") {
		t.Fatal(s)
	}
	v := f.person("two@example.com")
	f.eq("back", strings.Join(v.Topics, ","), "news")
	f.eq("history", v.happened(), "joined tips, joined news, left tips, stopped, back news")

	// The undo of one time does not undo the next.
	later(time.Minute)
	f.do("POST", basePath+"/stop", url.Values{"k": {k}, "do": {"all"}})
	if s := back(undo[1]); strings.Contains(s, "Welcome back") || f.person("two@example.com").Stopped == nil {
		t.Fatal(s)
	}

	f.join("two@example.com", "news", nil)
	later(time.Minute)
	undo = regexp.MustCompile(`name="undo" value="([^"]+)"`).FindStringSubmatch(f.do("POST", basePath+"/stop", url.Values{"k": {k}, "do": {"all"}}).Body.String())
	later(time.Minute)
	get[PersonView](f, "POST", "/v1/projects/school/mailroom/people/"+f.person("two@example.com").ID+"/stop", nil)
	if s := back(undo[1]); strings.Contains(s, "Welcome back") {
		t.Fatal("the owner's stop was undone")
	}

	// Another site can't press the buttons, nor a made-up key.
	if w := f.do("POST", basePath+"/stop", url.Values{"k": {k}, "do": {"all"}}, "Origin", "https://evil.test"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := f.do("GET", basePath+"/stop?k="+k+"0", nil); !strings.Contains(w.Body.String(), "isn&#39;t complete") {
		t.Fatal(w.Body)
	}

	// The platform database comes back from a backup without the no.
	f.join("three@example.com", "tips", nil)
	f.round()
	f.went()
	if _, err := f.m.leave(context.Background(), "school", f.person("three@example.com").ID, []string{"tips"}, "link", ""); err != nil {
		t.Fatal(err)
	}
	f.sql(`UPDATE mail.joins SET left_at = NULL WHERE project_id = $1`)
	f.pass(4 * 24 * time.Hour)
	if s := f.went(); strings.Contains(s, "three") {
		t.Fatal(s)
	}
	// Links in old mail work after the mailroom left the config.
	f.apply(`{"project":"school","apps":{"web":{"routes":["school.test"]}},"services":{"email":{}}}`)
	if w := f.do("POST", basePath+"/stop", url.Values{"k": {k}, "do": {"all"}}); !strings.Contains(w.Body.String(), "unsubscribed") {
		t.Fatal(w.Body)
	}
	if w := f.do("GET", basePath+"/tips", nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestDates(t *testing.T) {
	f := setup(t, school)
	f.join("a@example.com", "tips", obj{"examDate": "2027-01-20"})
	f.round()
	f.eq("planned", f.one(`SELECT at::date::text FROM mail.sends WHERE project_id = $1 AND email = 'week'`), "2027-01-13")
	f.join("a@example.com", "tips", obj{"examDate": "2027-02-20"}) // it was moved
	f.round()
	f.eq("moved", f.one(`SELECT string_agg(at::date::text, ',') FROM mail.sends WHERE project_id = $1 AND email = 'week'`), "2027-02-13")
	f.join("near@example.com", "tips", obj{"examDate": "2027-01-06"}) // the day to write is long gone
	f.round()
	f.eq("not late", f.one(`SELECT count(*)::text FROM mail.sends d JOIN mail.people p ON p.id = d.person_id WHERE d.project_id = $1 AND d.email = 'week' AND p.email = 'near@example.com'`), "0")
	f.went()
	f.paid("a@example.com", "pack")
	f.pass(41 * 24 * time.Hour)
	f.eq("unless", f.why("week"), "They already bought Exam Pack.")

	// An email that is new, or starts with something else now, begins now.
	f.apply(strings.Replace(school, `"later":{"joins":"tips"`, `"later":{"joins":"news"`, 1))
	f.round()
	f.eq("no backfill", f.one(`SELECT count(*)::text FROM mail.sends WHERE project_id = $1 AND email = 'later' AND state = 'planned'`), "0")
}

func TestOrders(t *testing.T) {
	f := setup(t, school)
	f.pass(time.Hour)
	f.paid("b@example.com", "pack")
	f.sql(`UPDATE sales.orders SET closes_at = $2 WHERE project_id = $1`, f.now().AddDate(0, 0, 90))
	back := f.paid("r@example.com", "book")
	f.sql(`UPDATE sales.orders SET refunded = total WHERE project_id = $1 AND uid = $2`, back)
	f.pass(3 * 24 * time.Hour)
	f.eq("after buying", f.went(), "b: How is it?")
	if txt := f.last().msg.Text; !strings.Contains(txt, "You bought Exam Pack.") || !strings.Contains(txt, "because you bought Exam Pack") {
		t.Error(txt)
	}
	f.eq("refunded", f.why("thanks"), "The order was refunded.")

	// Left at the checkout.
	lapse := "status = 'expired', remind = true, lapsed_at = " + ts(f.now().Add(24*time.Hour))
	f.order("cart@example.com", "pack", lapse)
	f.order("again@example.com", "pack", lapse)
	f.order("no@example.com", "pack", strings.Replace(lapse, "remind = true, ", "", 1)) // never asked for it
	f.pass(30 * time.Hour)
	f.eq("the nudge", f.went(), "again: Your Exam Pack; cart: Your Exam Pack")
	if !strings.Contains(f.last().msg.Text, "you asked for a reminder at checkout") {
		t.Error(f.last().msg.Text)
	}
	f.order("cart@example.com", "pack", "status = 'expired', remind = true, lapsed_at = "+ts(f.now()))
	f.order("late@example.com", "pack", "status = 'expired', remind = true, lapsed_at = "+ts(f.now()))
	f.paid("late@example.com", "pack")
	f.pass(30 * time.Hour)
	f.eq("once each, and not to who bought", f.went(), "")
	f.eq("why", f.why("cart"), "They bought it after all.")
	f.order("gave@example.com", "pack", "status = 'expired', remind = true, lapsed_at = "+ts(f.now()))
	f.paid("gave@example.com", "pack")
	f.sql(`UPDATE sales.orders SET refunded = total WHERE project_id = $1 AND email = 'gave@example.com' AND status = 'paid'`)
	f.pass(30 * time.Hour)
	f.eq("nor to who gave it back", f.went(), "late: How is it?")

	// A subscription that was cancelled, with the offer bought for good beside it.
	sub := func(who, more string) {
		f.paid(who, "pack")
		f.sql(`UPDATE sales.orders SET subscription = 'sub', sub_status = 'active', paid_until = $2, `+more+` WHERE project_id = $1 AND email = '`+who+`'`, f.now().AddDate(0, 0, 5))
	}
	sub("over@example.com", "cancels_at = "+ts(f.now().AddDate(0, 0, 5)))
	sub("kept@example.com", "cancels_at = "+ts(f.now().AddDate(0, 0, 5)))
	f.paid("kept@example.com", "pack")
	f.pass(3 * 24 * time.Hour)
	f.eq("ends for one", f.went(), "kept: How is it?; over: How is it?; over: It ends soon; kept: How is it?")
	f.eq("not the other", f.why("ends"), "They have it for longer already.")

	f.pass(85 * 24 * time.Hour)
	if s := f.went(); !strings.Contains(s, "b: It ends soon") {
		t.Fatal(s)
	}
	for _, g := range f.sent {
		if g.msg.Subject == "It ends soon" && g.msg.To[0] == "b@example.com" && !strings.Contains(g.msg.Text, "Exam Pack ends April 4.") {
			t.Error(g.msg.Text)
		}
	}
	// People who bought are known, and get no announcement.
	if s := get[Status](f, "GET", "/v1/projects/school/mailroom", nil); s.People != 0 {
		t.Errorf("%+v", s)
	}
	f.eq("bought", strings.Join(f.person("b@example.com").Bought, ","), "pack")
}

// Two emails for one person on one day: the second waits.
func TestOneADay(t *testing.T) {
	f := setup(t, school)
	f.join("a@example.com", "tips", nil)
	f.round()
	f.went()
	f.pass(2 * 24 * time.Hour)
	f.paid("a@example.com", "book") // two days on: "thanks", a day after "later"
	f.pass(26 * time.Hour)
	f.eq("day 3", f.went(), "a: Still there?")
	f.sql(`UPDATE mail.sends SET next_try = $2, at = $2 WHERE project_id = $1 AND email = 'thanks'`, f.now())
	f.round()
	f.eq("the same day", f.went(), "")
	f.pass(26 * time.Hour)
	f.eq("the day after", f.went(), "a: How is it?")
}

func TestApp(t *testing.T) {
	f := setup(t, school)
	at := f.now().Add(48 * time.Hour)
	book := obj{"send": "room", "email": "a@example.com", "key": "booking-1", "at": at, "data": obj{"room": 12, "code": "X1"}}
	if c, out := f.app("schedule", book); c != 200 || out["state"] != "planned" {
		t.Fatalf("%d %v", c, out)
	}
	book["at"], book["data"] = f.now().Add(4*time.Hour), obj{"room": "14", "code": "X1"}
	f.app("schedule", book)
	f.pass(6 * time.Hour)
	f.eq("moved, not doubled", f.went(), "a: Booking X1")
	if !strings.Contains(f.last().msg.Text, "See you in room 14.") {
		t.Error(f.last().msg.Text)
	}
	if _, out := f.app("schedule", book); out["state"] != "sent" && out["state"] != "handed" {
		t.Fatalf("it is gone: %v", out)
	}
	book["key"], book["at"] = "booking-2", at
	f.app("schedule", book)
	if _, out := f.app("cancel", obj{"send": "room", "email": "a@example.com", "key": "booking-2"}); out["canceled"] != true {
		t.Fatal(out)
	}
	f.pass(72 * time.Hour)
	f.eq("cancelled", f.went(), "")
	for want, body := range map[string]obj{"app: true": {"send": "welcome", "email": "a@example.com", "key": "k"}, "give a key": {"send": "room", "email": "a@example.com"}, "not an email address": {"send": "room", "email": "x", "key": "k"}} {
		if c, out := f.app("schedule", body); c != 400 || !strings.Contains(fmt.Sprint(out["error"]), want) {
			t.Errorf("%d %v, want %s", c, out, want)
		}
	}
	if c, out := f.app("subscribe", obj{"email": "a@example.com"}); c != 400 {
		t.Errorf("two topics, none named: %d %v", c, out)
	}
	if c, _ := f.app("unsubscribe", obj{"email": "nobody@example.com"}); c != 200 {
		t.Error("somebody not there")
	}
	// A signup through the site's code joins the visit it came from, once.
	seen := &noted{}
	f.m.visits = func() platform.VisitRecorder { return seen }
	who := obj{"ip": "203.0.113.9", "ua": "Firefox"}
	f.app("subscribe", obj{"email": "gone@example.com", "topic": "tips", "confirmed": true, "page": "/quiz", "visitor": who})
	f.app("subscribe", obj{"email": "asks@example.com", "topic": "tips", "visitor": who})
	f.app("subscribe", obj{"email": "quiet@example.com", "topic": "tips"})
	if len(seen.all) != 2 || seen.all[0].Event != "signup" || seen.all[0].URL != "https://school.test/quiz" || seen.all[0].IP != "203.0.113.9" {
		t.Errorf("%+v", seen.all)
	}
	for range 2 { // safe to repeat
		if c, out := f.app("forget", obj{"email": "gone@example.com"}); c != 200 {
			t.Errorf("%d %v", c, out)
		}
	}
	f.eq("forgotten", f.one(`SELECT count(*) FROM mail.people WHERE project_id = $1 AND email = 'gone@example.com'`), "0")
	f.app("subscribe", obj{"email": "gone@example.com", "topic": "tips", "confirmed": true})
	f.eq("back by their own wish", f.one(`SELECT count(*) FROM mail.people WHERE project_id = $1 AND email = 'gone@example.com' AND stopped_at IS NULL`), "1")
	f.app("forget", obj{"email": "gone@example.com"})
	r := httptest.NewRequest("POST", "/v1/subscribe", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer tmk_school_00")
	w := httptest.NewRecorder()
	f.site.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Error(w.Code)
	}

	// The site writes it.
	tries := 0
	f.writes = func(a asked) (Written, error) {
		if tries++; tries < 3 {
			return Written{}, errors.New("the site answered 500")
		}
		if a.Email != "score" || a.To.Email != "s@example.com" || a.Data["score"] != 81.0 || a.Preview {
			t.Errorf("%+v", a)
		}
		return Written{Subject: "You scored 81", HTML: "<html><body><p>Well done</p></body></html>", Text: "Well done"}, nil
	}
	f.app("schedule", obj{"send": "score", "email": "s@example.com", "key": "q1", "data": obj{"score": 81}})
	f.round()
	f.eq("the site is down", f.went(), "")
	f.pass(3 * time.Hour)
	f.pass(3 * time.Hour)
	f.eq("written by the site", f.went(), "s: You scored 81")
	if m := f.last().msg; !strings.Contains(m.HTML, "Well done") || !strings.Contains(m.HTML, "/_tiffin/mail/stop?k=") || !strings.Contains(m.Text, "PO Box 1") {
		t.Errorf("%s\n%s", m.HTML, m.Text)
	}
	f.writes = func(asked) (Written, error) { return Written{Skip: "They passed already."}, nil }
	f.app("schedule", obj{"send": "score", "email": "s@example.com", "key": "q2"})
	f.round()
	f.eq("the site says no", f.why("score"), "They passed already.")
	f.writes = func(asked) (Written, error) { return Written{Skip: " "}, nil }
	f.app("schedule", obj{"send": "score", "email": "blank@example.com", "key": "q2"})
	f.round()
	f.eq("without a word", f.why("score"), "They passed already.; Your site left it out.")

	// Cancelled, or changed, while the site writes it.
	q3 := obj{"send": "score", "email": "s@example.com", "key": "q3"}
	f.writes = func(asked) (Written, error) {
		f.app("cancel", q3)
		return Written{Subject: "Too late", Words: "x"}, nil
	}
	f.app("schedule", q3)
	f.round()
	f.eq("cancelled meanwhile", f.went(), "")
	q4 := obj{"send": "score", "email": "s@example.com", "key": "q4", "data": obj{"score": 1}}
	f.writes = func(a asked) (Written, error) {
		if a.Data["score"] == 1.0 {
			q4["data"] = obj{"score": 2}
			f.app("schedule", q4)
		}
		return Written{Subject: fmt.Sprint("Score ", a.Data["score"]), Words: "x"}, nil
	}
	f.app("schedule", q4)
	f.round()
	f.eq("the newer one", f.went(), "s: Score 2")
	q5 := obj{"send": "score", "email": "s@example.com", "key": "q5"}
	f.writes = func(a asked) (Written, error) {
		q5["at"] = f.now().Add(24 * time.Hour)
		f.app("schedule", q5)
		return Written{Skip: "Not today."}, nil
	}
	f.app("schedule", q5)
	f.round()
	f.eq("put off while it was skipped", f.one(`SELECT state || ' ' || (next_try = $2)::text FROM mail.sends WHERE project_id = $1 AND cause = 'app:q5'`, f.now().Add(24*time.Hour)), "planned true")
	f.app("cancel", q5)

	// A no from somebody not known here holds when they turn up.
	f.app("unsubscribe", obj{"email": "never@example.com"})
	f.app("schedule", obj{"send": "room", "email": "never@example.com", "key": "b", "data": obj{"room": "1", "code": "N"}})
	f.round()
	f.eq("they said no before", f.went(), "")
}

// A link confirms the signup its email was about, and none once they left.
func TestConfirmsOne(t *testing.T) {
	f := setup(t, school)
	ask := func(day string) {
		f.mu.Lock()
		f.at = f.at.Add(time.Second)
		f.mu.Unlock()
		if w := f.do("POST", basePath+"/tips", url.Values{"email": {"v@example.com"}, "examDate": {day}}, "Accept", "application/json"); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	press := func(n int) string {
		k := strings.SplitN(linkRe.FindString(f.asked(n).Text), "k=", 2)[1]
		return f.do("POST", basePath+"/confirm", url.Values{"k": {k}}).Body.String()
	}
	ask("2027-02-01")
	f.asked(1)
	ask("2027-03-01") // somebody else, or a correction
	f.asked(2)
	if s := press(1); !strings.Contains(s, "too old") {
		t.Fatal(s)
	}
	f.app("unsubscribe", obj{"email": "v@example.com"})
	if s := press(2); !strings.Contains(s, "too old") {
		t.Fatal(s)
	}
	ask("2027-04-01")
	if s := press(3); !strings.Contains(s, "You&#39;re in") {
		t.Fatal(s)
	}
	f.eq("the date of that email", f.person("v@example.com").Facts["examDate"], "2027-04-01")
	// They leave, and the platform database comes back without that.
	f.mu.Lock()
	f.at = f.at.Add(time.Minute)
	f.mu.Unlock()
	f.app("unsubscribe", obj{"email": "v@example.com"})
	f.sql(`UPDATE mail.people SET stopped_at = NULL WHERE project_id = $1`)
	if s := press(3); !strings.Contains(s, "too old") {
		t.Fatal(s)
	}
	f.round()
	f.eq("the no holds", f.went(), "")

	// An email that could not be sent does not keep them waiting.
	send := f.m.send
	f.m.send = func(context.Context, string, email.Message) error { return errors.New("full") }
	f.p.Log = slog.New(slog.DiscardHandler)
	x, err := f.m.ask(context.Background(), "school", "news", signup{Email: "w@example.com"})
	if err != nil || !x.send {
		t.Fatal(x, err)
	}
	s, _ := f.m.spec(context.Background(), "school")
	f.m.mailConfirm(context.Background(), visit{shop: s, host: "school.test"}, "news", "w@example.com", x)
	f.m.send = send
	if x, err = f.m.ask(context.Background(), "school", "news", signup{Email: "w@example.com"}); err != nil || !x.send {
		t.Fatal("trying again sends nothing", err)
	}
}

// The mailroom leaves the config and comes back: people stay, plans don't.
func TestTakenOut(t *testing.T) {
	f := setup(t, school)
	f.join("a@example.com", "tips", nil)
	f.round()
	f.eq("welcome", f.went(), "a: Hi there")
	x := get[Announcement](f, "POST", "/v1/projects/school/mailroom/announcements", obj{"subject": "Soon", "words": "Hello."})
	get[Announcement](f, "POST", "/v1/projects/school/mailroom/announcements/"+x.ID+"/send", obj{"people": 1, "at": f.now().Add(time.Hour)})
	f.pass(time.Minute)
	if err := f.m.Reconcile(context.Background(), f.p, "school", change.KindService+"/mailroom", nil); err != nil {
		t.Fatal(err)
	}
	f.eq("nothing planned", f.one(`SELECT count(*)::text FROM mail.sends WHERE project_id = $1 AND state = 'planned'`), "0")
	f.apply(school)
	f.pass(5 * 24 * time.Hour)
	f.eq("nothing from before", f.went(), "")
	f.eq("a draft again", get[Announcement](f, "GET", "/v1/projects/school/mailroom/announcements/"+x.ID, nil).State, "draft")
	f.eq("still on it", strings.Join(f.person("a@example.com").Topics, ","), "tips")
}

// The box stops between handing an email over and noting it.
func TestCrash(t *testing.T) {
	f := setup(t, school)
	f.join("a@example.com", "tips", nil)
	f.round()
	f.sql(`UPDATE mail.sends SET state = 'planned', next_try = at WHERE project_id = $1 AND email = 'welcome'`)
	f.round()
	f.eq("once", f.went(), "a: Hi there")
	// All of the plan is lost: the same emails get the same ids.
	id := f.last().id
	f.sql(`DELETE FROM mail.sends WHERE project_id = $1`)
	f.round()
	f.eq("the same id", f.one(`SELECT uid FROM mail.sends WHERE project_id = $1 AND email = 'welcome'`), id)
	f.eq("still once", f.went(), "")

	// It stops between saying so and handing over: email never got it.
	f.join("c@example.com", "tips", nil)
	f.fail = errors.New("the box stops")
	f.round()
	f.sql(`UPDATE mail.sends SET state = 'handed', taken = false, next_try = $2, done_at = $2 WHERE project_id = $1 AND email = 'welcome' AND state = 'planned'`, f.now())
	f.fail = nil
	status := f.m.status
	f.m.status = func(context.Context, string, string) (string, string) { return "", "" }
	f.round()
	f.m.status = status
	f.eq("not lost", f.went(), "c: Hi there")

	// Mail is full, then not.
	f.join("b@example.com", "tips", nil)
	f.fail = &email.RateLimitError{RetryAfter: time.Hour}
	f.round()
	f.mu.Lock()
	f.fail = nil
	f.mu.Unlock()
	f.round()
	f.eq("it waits", f.went(), "")
	f.pass(2 * time.Hour)
	f.eq("then goes", f.went(), "b: Hi there")
}

func TestMayLeave(t *testing.T) {
	ctx := context.Background()
	f := setup(t, school)
	f.join("a@example.com", "tips", nil)
	f.round()
	id := f.last().id
	may := func() string {
		why, err := f.m.MayLeave(ctx, "school", id)
		if err != nil {
			return "wait: " + err.Error()
		}
		return why
	}
	f.eq("it may", may(), "")
	get[Status](f, "POST", "/v1/projects/school/mailroom/pause?email=welcome", nil)
	f.eq("paused", may(), "wait: paused")
	f.pass(5 * 24 * time.Hour)
	get[Status](f, "POST", "/v1/projects/school/mailroom/resume?email=welcome", nil)
	f.eq("a pause too long", may(), "Its time had passed: it was due on January 4.")
	f.sql(`UPDATE mail.sends SET at = $2 WHERE project_id = $1`, f.now())
	f.eq("it may again", may(), "")
	if err := f.m.Heard(ctx, "school", id, "a@example.com", "unsubscribe"); err != nil {
		t.Fatal(err)
	}
	f.eq("said no on the way", may(), "They unsubscribed from everything.")
	get[any](f, "DELETE", "/v1/projects/school/mailroom/people/"+f.person("a@example.com").ID, nil)
	f.eq("deleted on the way", may(), "The person was deleted.")
	f.paid("a@example.com", "book")
	f.order("a@example.com", "pack", "status = 'expired', remind = true, lapsed_at = "+ts(f.now()))
	f.round()
	if n := f.one(`SELECT count(*)::text FROM mail.people WHERE project_id = $1`); n != "0" {
		t.Error("an order brought a deleted person back")
	}
	if why, err := f.m.MayLeave(ctx, "nothing", id); err != nil || why == "" {
		t.Errorf("a deleted project: %q %v", why, err)
	}
}

func TestComplaints(t *testing.T) {
	f := setup(t, school)
	for _, n := range []string{"a", "b", "c", "d"} {
		f.join(n+"@example.com", "tips", nil)
	}
	f.round()
	f.went()
	for _, g := range f.sent[:3] {
		if err := f.m.Heard(context.Background(), "school", g.id, g.msg.To[0], "complaint"); err != nil {
			t.Fatal(err)
		}
	}
	s := get[Status](f, "GET", "/v1/projects/school/mailroom", nil)
	if !s.Paused || !strings.Contains(s.Why, "3 people marked your emails as spam") || s.Left != 3 || s.People != 1 {
		t.Fatalf("%+v", s)
	}
	f.pass(76 * time.Hour)
	f.eq("nothing goes", f.went(), "")
	get[Status](f, "POST", "/v1/projects/school/mailroom/resume", nil)
	f.round()
	f.eq("resumed", f.went(), "d: Still there?")
}

func TestHeld(t *testing.T) {
	f := setup(t, school)
	f.join("a@example.com", "tips", nil)
	f.round()
	f.went()
	f.home = "two" // the disk was copied to another server
	f.join("b@example.com", "tips", nil)
	f.round()
	f.eq("held", f.went(), "")
	if b := get[BoxInfo](f, "GET", "/v1/mailroom/box", nil); !strings.Contains(b.Held, "another one") {
		t.Fatalf("%+v", b)
	}
	get[BoxInfo](f, "POST", "/v1/mailroom/release", nil)
	f.round()
	f.eq("released", f.went(), "b: Hi there")
	box := func(want string) {
		t.Helper()
		if b := get[BoxInfo](f, "GET", "/v1/mailroom/box", nil); want == "" && b.Held != "" || !strings.Contains(b.Held, want) {
			t.Fatalf("%+v", b)
		}
	}
	if err := f.p.DB.KVPut(context.Background(), kvNS, "mark", []byte(`{"home":"two","word":"x"}`)); err != nil {
		t.Fatal(err)
	}
	f.sql(`DELETE FROM mail.mark WHERE $1::uuid IS NOT NULL`) // from before the first one
	box("restored from a backup")
	get[BoxInfo](f, "POST", "/v1/mailroom/release", nil)
	// The platform database comes back as it was before the last emails.
	word := f.one(`SELECT word FROM mail.mark WHERE $1::uuid IS NOT NULL`)
	f.join("c@example.com", "tips", nil)
	f.round()
	f.eq("one more", f.went(), "c: Hi there")
	box("")
	f.sql(`UPDATE mail.mark SET word = $2 WHERE $1::uuid IS NOT NULL`, word)
	box("restored from a backup")
	get[BoxInfo](f, "POST", "/v1/mailroom/release", nil)
	box("")
	// The whole box does.
	if err := f.p.DB.KVPut(context.Background(), kvNS, "restored", []byte("yes")); err != nil {
		t.Fatal(err)
	}
	f.join("d@example.com", "tips", nil)
	f.round()
	f.eq("held again", f.went(), "")
	box("restored from a backup")
	get[BoxInfo](f, "POST", "/v1/mailroom/release", nil)
	f.round()
	f.eq("released again", f.went(), "d: Hi there")
	get[BoxInfo](f, "PUT", "/v1/mailroom/box", obj{"address": "1 Main St,\n Austin"})
	f.eq("address", get[BoxInfo](f, "GET", "/v1/mailroom/box", nil).Address, "1 Main St, Austin")
}

func TestAnnouncements(t *testing.T) {
	f := setup(t, school)
	f.apply(strings.Replace(school, `"welcome":{"joins":"tips","subject":"Hi {name|there}","words":"Welcome, {name|friend}.\n\n[Practice](/practice)"},
		"later":{"joins":"tips","after":"3 days","subject":"Still there?","words":"Hello."},`, "", 1))
	for i := range 130 {
		f.join(fmt.Sprintf("p%03d@example.com", i), "news", nil)
	}
	f.join("tips@example.com", "tips", nil)
	f.paid("buyer@example.com", "book")
	const base = "/v1/projects/school/mailroom/"
	body := obj{"topic": "news", "subject": "New: {name|friend}", "words": "It is here.\n\n[Look](/new)"}
	x := get[Announcement](f, "POST", base+"announcements", body)
	if x.State != "draft" || x.People != 130 {
		t.Fatalf("%+v", x)
	}
	v := get[Preview](f, "POST", base+"look", body)
	if v.People != 130 || v.Minutes < 1 || v.Subject != "New: Sam" || !strings.Contains(v.HTML, "https://school.test/new") || !strings.Contains(v.Text, "you signed up for News") {
		t.Fatalf("%+v", v)
	}
	for words, want := range map[string]string{"Hi {name}": "Not everybody gave their name", "{color}": "Nothing is known as {color}", "[x](javascript:1)": "is not a link"} {
		body["words"] = words
		if c, b := f.call("POST", base+"look", body); c != 422 || !strings.Contains(string(b), want) {
			t.Errorf("look at %s: %d %s", words, c, b)
		}
		get[Announcement](f, "PUT", base+"announcements/"+x.ID, body)
		if c, b := f.call("POST", base+"announcements/"+x.ID+"/send", obj{"people": 130}); c != 422 || !strings.Contains(string(b), want) {
			t.Errorf("%s: %d %s", words, c, b)
		}
	}
	body["words"] = "It is here."
	get[Announcement](f, "PUT", base+"announcements/"+x.ID, body)
	get[any](f, "POST", base+"announcements/"+x.ID+"/test", obj{"to": "me@example.com"})
	if m := f.asked(1); m.Subject != "Test: New: Sam" || m.To[0] != "me@example.com" {
		t.Fatalf("%+v", m)
	}
	if c, b := f.call("POST", base+"announcements/"+x.ID+"/send", obj{"people": 12}); c != 409 || !strings.Contains(string(b), "130 people, not 12") {
		t.Fatalf("%d %s", c, b)
	}
	// For tomorrow, then not after all.
	at := f.now().Add(24 * time.Hour)
	if y := get[Announcement](f, "POST", base+"announcements/"+x.ID+"/send", obj{"people": 130, "at": at}); y.State != "scheduled" {
		t.Fatalf("%+v", y)
	}
	if c, _ := f.call("PUT", base+"announcements/"+x.ID, body); c != 409 {
		t.Error("changed while scheduled")
	}
	if y := get[Announcement](f, "POST", base+"announcements/"+x.ID+"/stop", nil); y.State != "draft" {
		t.Fatalf("%+v", y)
	}
	// Somebody changes it in another window after it was read.
	f.mu.Lock()
	f.at = f.at.Add(time.Second)
	f.mu.Unlock()
	read := get[Announcement](f, "GET", base+"announcements/"+x.ID, nil).ChangedAt
	y := get[Announcement](f, "PUT", base+"announcements/"+x.ID, body)
	if c, b := f.call("POST", base+"announcements/"+x.ID+"/send", obj{"people": 130, "read": read}); c != 409 || !strings.Contains(string(b), "changed it since") {
		t.Fatalf("%d %s", c, b)
	}
	if c, b := f.call("POST", base+"announcements/"+x.ID+"/send", obj{"people": 129, "read": y.ChangedAt}); c != 409 || get[Announcement](f, "GET", base+"announcements/"+x.ID, nil).State != "draft" {
		t.Fatalf("%d %s", c, b)
	}
	get[Announcement](f, "POST", base+"announcements/"+x.ID+"/send", obj{"people": 130, "read": y.ChangedAt})
	id := f.one(`SELECT min(uid) FROM mail.sends WHERE project_id = $1 AND cause = $2`, x.ID)
	// Planned again, at another time, they are the same emails.
	f.sql(`DELETE FROM mail.sends WHERE project_id = $1 AND cause = $2`, x.ID)
	f.sql(`UPDATE mail.announcements SET state = 'scheduled' WHERE project_id = $1 AND uid = $2`, x.ID)
	f.mu.Lock()
	f.at = f.at.Add(time.Minute)
	f.mu.Unlock()
	f.round()
	f.eq("the same ids", f.one(`SELECT min(uid) FROM mail.sends WHERE project_id = $1 AND cause = $2`, x.ID), id)
	n := strings.Count(f.went(), "New: friend")
	if pace, _, _ := f.m.pace(context.Background(), "school"); n != pace || n >= 130 {
		t.Fatalf("%d in the first minute, pace %d", n, pace)
	}
	get[Announcement](f, "POST", base+"announcements/"+x.ID+"/stop", nil)
	f.pass(3 * time.Hour)
	f.eq("stopped", f.went(), "")
	y = get[Announcement](f, "GET", base+"announcements/"+x.ID, nil)
	if y.State != "stopped" || y.Sent != int64(n) || y.Skipped != int64(130-n) {
		t.Fatalf("%+v", y)
	}
	if c, _ := f.call("DELETE", base+"announcements/"+x.ID, nil); c != 409 {
		t.Error("what went out was deleted")
	}

	// To everybody who joined something, which no buyer did.
	z := get[Announcement](f, "POST", base+"announcements", obj{"subject": "All", "words": "Hello."})
	if z.People != 131 {
		t.Fatalf("%d people", z.People)
	}
	get[Announcement](f, "POST", base+"announcements/"+z.ID+"/send", obj{"people": 131})
	f.pass(26 * time.Hour) // those who got the last one today wait
	for range 70 {
		f.pass(time.Minute)
	}
	if s := f.went(); strings.Count(s, ": All") != 131 || strings.Contains(s, "buyer") {
		t.Fatalf("%d got it", strings.Count(s, ": All"))
	}
	if y := get[Announcement](f, "GET", base+"announcements/"+z.ID, nil); y.State != "sent" {
		t.Fatalf("%+v", y)
	}
	d := get[Announcement](f, "POST", base+"announcements", obj{"subject": "", "words": ""})
	get[any](f, "DELETE", base+"announcements/"+d.ID, nil)
	if l := get[[]Announcement](f, "GET", base+"announcements", nil); len(l) != 2 {
		t.Fatalf("%d announcements", len(l))
	}
	// A page of people, and the next.
	p1 := get[struct {
		Items      []PersonInfo
		NextCursor string
	}](f, "GET", "/v1/mailroom/people?limit=100&show=joined", nil)
	p2 := get[struct {
		Items      []PersonInfo
		NextCursor string
	}](f, "GET", "/v1/mailroom/people?limit=100&show=joined&cursor="+p1.NextCursor, nil)
	if len(p1.Items) != 100 || len(p2.Items) != 31 || p2.NextCursor != "" || p1.Items[0].Project != "school" {
		t.Fatalf("%d and %d", len(p1.Items), len(p2.Items))
	}
}

func TestOwner(t *testing.T) {
	f := setup(t, school)
	f.writes = func(a asked) (Written, error) {
		if !a.Preview || a.To.Email != "sam@example.com" {
			t.Errorf("%+v", a)
		}
		return Written{Subject: "Your score", Words: "Hi {name}"}, nil
	}
	s := get[Status](f, "GET", "/v1/projects/school/mailroom", nil)
	var l []string
	for _, e := range s.Emails {
		l = append(l, e.Name+": "+e.Start+", "+e.When)
		v := get[Preview](f, "GET", "/v1/projects/school/mailroom/emails/"+e.Name+"/preview", nil)
		if v.Subject == "" || !strings.Contains(v.HTML, "Exam School") || v.To != "sam@example.com" {
			t.Errorf("%s: %+v", e.Name, v)
		}
		get[any](f, "POST", "/v1/projects/school/mailroom/emails/"+e.Name+"/test", obj{"to": "me@example.com"})
	}
	f.eq("emails", strings.Join(l, "\n"), `welcome: Joins Study tips, Right away
later: Joins Study tips, 3 days after they join
week: Exam date, 7 days before the day
cart: Leaves the checkout of Exam Pack, 1 day after they left
thanks: Buys anything, 2 days after they buy
ends: Exam Pack ends, 3 days before it ends
room: Your code, When your code says so
score: Your code, When your code says so`)
	if !s.On || !s.Sells || s.Address != "PO Box 1, Austin, TX" || len(s.Problems) != 1 || !strings.Contains(s.Problems[0], "dev inbox") {
		t.Errorf("%+v", s)
	}

	// What came after an email.
	f.join("a@example.com", "tips", nil)
	f.round()
	f.pass(6 * time.Hour)
	f.paid("a@example.com", "book")
	e := get[EmailView](f, "GET", "/v1/projects/school/mailroom/emails/welcome", nil)
	if e.Sent != 1 || e.Bought != 1 || len(e.Went) != 1 || e.Went[0].To != "a@example.com" || e.Went[0].Subject != "Hi there" {
		t.Errorf("%+v", e)
	}
	e = get[EmailView](f, "GET", "/v1/projects/school/mailroom/emails/later", nil)
	if len(e.Next) != 1 {
		t.Fatalf("%+v", e)
	}
	get[any](f, "DELETE", "/v1/projects/school/mailroom/sends/"+e.Next[0].ID, nil)
	f.pass(4 * 24 * time.Hour)
	f.eq("taken out", f.why("later"), "You took it out.")
	f.mu.Lock()
	f.status[f.sent[0].id] = email.StatusBounced
	f.mu.Unlock()

	id := f.person("a@example.com").ID
	if v := get[PersonView](f, "POST", "/v1/projects/school/mailroom/people/"+id+"/stop", nil); v.Stopped == nil || v.happened() != "joined tips, bought book, stopped" {
		t.Errorf("%+v", v)
	}
	if c, _ := f.call("GET", "/v1/projects/none/mailroom", nil); c != 404 {
		t.Error(c)
	}
	f.apply(`{"project":"plain","apps":{"web":{}}}`)
	if s := get[Status](f, "GET", "/v1/projects/plain/mailroom", nil); s.On || len(s.Problems) != 0 {
		t.Errorf("%+v", s)
	}
	if c, _ := f.call("GET", "/v1/projects/plain/mailroom/emails/x", nil); c != 409 {
		t.Error(c)
	}
}

func TestBounced(t *testing.T) {
	f := setup(t, school)
	f.join("a@example.com", "tips", nil)
	f.round()
	f.status[f.last().id] = email.StatusSuppressed
	f.pass(time.Minute)
	f.eq("why", f.why("welcome"), "of suppressed")
}

// A deleted project's people go with it, and a new project under its name
// starts with nobody.
func TestDeletedProject(t *testing.T) {
	f := setup(t, school)
	ctx := context.Background()
	f.join("a@example.com", "tips", obj{"examDate": "2027-02-01"})
	f.round()
	f.went()
	get[Announcement](f, "POST", "/v1/projects/school/mailroom/announcements", obj{"topic": "tips", "subject": "New", "words": "Hello."})
	old := f.one(`SELECT $1::uuid::text`)
	if err := f.p.DB.RetireProject(ctx, "school"); err != nil {
		t.Fatal(err)
	}
	f.pass(4 * 24 * time.Hour)
	f.eq("nothing after", f.went(), "")
	if err := f.m.db.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"people", "forgotten", "joins", "history", "emails", "pauses", "announcements", "sends"} {
		var n int
		if err := f.m.db.Every(ctx, func(tx platdb.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM mail.`+table+` WHERE project_id = $1`, old).Scan(&n)
		}); err != nil {
			t.Errorf("%s: %v", table, err)
		} else if n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	if s := get[Status](f, "GET", "/v1/projects/school/mailroom", nil); s.People != 0 {
		t.Errorf("%+v", s)
	}
}
