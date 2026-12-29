package payments

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type fixture struct {
	t      *testing.T
	m      *Module
	p      *platform.Platform
	st     *fakeStripe
	api    http.Handler
	site   http.Handler
	owner  string
	mu     sync.Mutex
	at     time.Time
	mails  []email.Message
	told   []Notice
	users  map[string]user // session cookie -> user
	events int
}

const shop = `{"project":"shop","apps":{"web":{"routes":["shop.test"]}},"services":{"payments":{"name":"The Shop","notify":"/api/paid","color":"#174ecb","offers":{
	"pack":{"price":"29 USD","lasts":"90 days"},"book":{"price":"19 USD"},"all":{"price":"39 USD","gives":["pack","book"]},
	"monthly":{"price":"19 USD / month","gives":"pro","trial":"7 days"},"yearly":{"price":"190 USD / year","gives":"pro"},
	"credits":{"price":"10 USD","again":true},"launch":{"price":"9 USD","gives":"pack","server":true},"quote":{"price":"any"}}}}}`

func (f *fixture) apply(config string) error {
	ctx := context.Background()
	man, err := manifest.Parse([]byte(config))
	if err != nil {
		return err
	}
	res, err := change.Resources(man)
	if err != nil {
		return err
	}
	plan, err := f.p.Engine.Plan(ctx, man.Project, res)
	if err != nil {
		return err
	}
	if _, err := f.p.Engine.Apply(ctx, change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "test"}, Authorize: func(*change.Plan) error { return nil }}); err != nil {
		return err
	}
	f.m.sites.Invalidate()
	if r, ok := res[change.KindService+"/payments"]; ok {
		return f.m.Reconcile(ctx, f.p, man.Project, change.KindService+"/payments", r.Spec)
	}
	return nil
}

func setup(t *testing.T) *fixture {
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
		PublicURL: "https://dashboard.box.test", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	f := &fixture{t: t, p: p, owner: owner, at: time.Now().UTC().Truncate(time.Second), users: map[string]user{}, m: mod}
	f.st = newFakeStripe(t, f.now)
	f.m.setup(p, &store{pgtest.Open(t, db)})
	f.m.secret.Store([]byte("0123456789abcdef0123456789abcdef"))
	f.m.now = f.now
	f.m.who = func(_ context.Context, _ string, h http.Header, _ string) (user, error) {
		for _, c := range (&http.Request{Header: h}).Cookies() {
			if c.Name == "session" {
				return f.users[c.Value], nil
			}
		}
		return user{}, nil
	}
	f.m.addr = func(_ context.Context, _, id string) (string, error) {
		for _, u := range f.users {
			if u.ID == id && u.Verified {
				return u.Email, nil
			}
		}
		return "", nil
	}
	f.m.mail = func(_ context.Context, _ string, msg email.Message) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if msg.Letter != nil {
			var err error
			if msg.HTML, msg.Text, err = msg.Letter.Render(); err != nil {
				return err
			}
		}
		f.mails = append(f.mails, msg)
		return nil
	}
	f.m.tell = func(_ context.Context, project, app, path string, body json.RawMessage) error {
		if project != "shop" || app != "web" || path != "/api/paid" {
			t.Errorf("told %s %s %s", project, app, path)
		}
		var n Notice
		if err := json.Unmarshal(body, &n); err != nil {
			t.Error(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.told = append(f.told, n)
		return nil
	}
	for _, x := range platform.Modules() {
		if x.Name() == "hooks" {
			if err := x.(platform.Starter).Start(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.api = api.New(api.Deps{DB: db, Engine: p.Engine, Tokens: tm, Platform: p}).Handler()
	f.site = f.m.handler()
	return f
}

// selling is setup with an account connected and the shop open.
func selling(t *testing.T) *fixture {
	f := setup(t)
	f.must("POST", "/v1/payments/accounts", obj{"key": "rk_live_aaa000000000000"})
	if err := f.apply(shop); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.at
}

func (f *fixture) pass(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.at = f.at.Add(d)
}

func (f *fixture) call(method, path string, body any) (int, []byte) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+f.owner)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

func (f *fixture) must(method, path string, body any) obj {
	f.t.Helper()
	c, b := f.call(method, path, body)
	if c >= 300 {
		f.t.Fatalf("%s %s: %d %s", method, path, c, b)
	}
	var out obj
	_ = json.Unmarshal(b, &out)
	return out
}

// browser is a visitor's, with its cookies.
type browser struct {
	f       *fixture
	cookies map[string]string
	host    string
}

func (f *fixture) browser() *browser { return &browser{f, map[string]string{}, "shop.test"} }

func (b *browser) header() string {
	var l []string
	for k, v := range b.cookies {
		l = append(l, k+"="+v)
	}
	return strings.Join(l, "; ")
}

func (b *browser) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	b.f.t.Helper()
	path = strings.TrimPrefix(path, "https://"+b.host)
	r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	r.Host = b.host
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://"+b.host)
	}
	r.Header.Set("Cookie", b.header())
	w := httptest.NewRecorder()
	b.f.site.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName && (!c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode) {
			b.f.t.Errorf("cookie %+v", c)
		}
		b.cookies[c.Name] = c.Value
	}
	return w
}

var urlRe = regexp.MustCompile(`url=(https?://[^"]+)"`)

// buy presses the button and gives the session it led to ("" for elsewhere).
func (b *browser) buy(offer string) (session, to string) {
	b.f.t.Helper()
	w := b.do("POST", basePath+"/"+offer, url.Values{"back": {"/thanks?x=1"}})
	m := urlRe.FindStringSubmatch(w.Body.String())
	if w.Code != 200 || m == nil {
		b.f.t.Fatalf("buy %s: %d %s", offer, w.Code, w.Body)
	}
	return strings.TrimPrefix(m[1], "https://checkout.stripe.test/"), m[1]
}

// back is the return from the payment page.
func (b *browser) back(session string) *httptest.ResponseRecorder {
	f := b.f.st.form[session]
	return b.do("GET", strings.Replace(f.Get("success_url"), "{CHECKOUT_SESSION_ID}", session, 1), nil)
}

func (f *fixture) ask(path string, body obj) (int, obj) {
	f.t.Helper()
	key, err := f.m.appKey(context.Background(), "shop")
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

// has is what is open to a browser, by the site's own question.
func (b *browser) has() string {
	b.f.t.Helper()
	return b.f.open(obj{"cookie": b.header(), "host": b.host})
}

func (f *fixture) open(body obj) string {
	f.t.Helper()
	c, out := f.ask("access", body)
	if c != 200 {
		f.t.Fatalf("access: %d %v", c, out)
	}
	var l []string
	for _, x := range out["open"].([]any) {
		l = append(l, x.(map[string]any)["name"].(string))
	}
	return strings.Join(l, " ")
}

// send posts a Stripe event to the account's webhook address, signed.
func (f *fixture) send(source, secret, kind string, o obj) {
	f.t.Helper()
	f.events++
	f.sendAs(source, secret, kind, fmt.Sprintf("evt_%d", f.events), o)
}

func (f *fixture) sendAs(source, secret, kind, id string, o obj) {
	f.t.Helper()
	body, _ := json.Marshal(obj{"id": id, "type": kind, "created": time.Now().Unix(), "data": obj{"object": o}})
	mac := hmac.New(sha256.New, []byte(secret))
	now := time.Now().Unix()
	fmt.Fprintf(mac, "%d.%s", now, body)
	r := httptest.NewRequest("POST", hooks.IngressPath+source, bytes.NewReader(body))
	r.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", now, hex.EncodeToString(mac.Sum(nil))))
	w := httptest.NewRecorder()
	hooks.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		f.t.Fatalf("webhook: %d %s", w.Code, w.Body)
	}
}

const live, liveSecret = "stripe", "whsec_rk_live_aaa"

func (f *fixture) eventually(what string, ok func() bool) {
	f.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if ok() {
			return
		}
	}
	f.t.Fatalf("never: %s", what)
}

func (f *fixture) orders() []*Order {
	f.t.Helper()
	l, err := f.m.store.find(context.Background(), "shop", `true ORDER BY o.id`)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

func (f *fixture) flush() { f.m.sendAll(context.Background()) }

func (f *fixture) tells() string {
	f.flush()
	f.mu.Lock()
	defer f.mu.Unlock()
	var l []string
	for _, n := range f.told {
		l = append(l, strings.TrimSuffix(n.Event+":"+n.Offer+":"+n.Reason, ":"))
	}
	f.told = nil
	return strings.Join(l, " ")
}

func (f *fixture) eq(what, got, want string) {
	f.t.Helper()
	if got != want {
		f.t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

// A guest buys with a plain form, is let in by their browser alone, and gets
// in elsewhere with the emailed link, once.
func TestGuest(t *testing.T) {
	f := selling(t)
	b := f.browser()
	f.eq("before", b.has(), "")
	s, _ := b.buy("pack")
	q := f.st.form[s]
	for k, want := range map[string]string{"mode": "payment", "branding_settings[display_name]": "The Shop", "branding_settings[button_color]": "#174ecb", "cancel_url": "https://shop.test/thanks?x=1", "payment_intent_data[metadata][offer]": "pack"} {
		f.eq(k, q.Get(k), want)
	}
	if again, _ := b.buy("pack"); again != s {
		t.Fatal("a second tab got another checkout")
	}
	f.eq("not paid", b.has(), "")
	f.eq("back too soon", fmt.Sprint(b.back(s).Code), "200")
	f.st.pay(s, "Ann@Example.com", "")
	other := f.browser()
	if w := other.back(s); w.Code != 303 || w.Header().Get("Location") != "/thanks?session_id="+s+"&x=1" {
		t.Fatalf("return: %d %s", w.Code, w.Header().Get("Location"))
	}
	f.eq("the address alone opens nothing", other.has(), "")
	f.eq("the browser that paid", b.has(), "pack")
	for range 5 { // the same news five times
		f.sendAs(live, liveSecret, "checkout.session.completed", "evt_same", f.st.set(s))
	}
	f.eq("told once", f.tells(), "paid:pack")
	if len(f.mails) != 1 || f.mails[0].To[0] != "ann@example.com" || !strings.Contains(f.mails[0].Text, "Pack, $29") {
		t.Fatalf("mails %+v", f.mails)
	}
	link := regexp.MustCompile(`https://shop.test(/_tiffin/pay/open\?key=\S+)`).FindStringSubmatch(f.mails[0].Text)[1]
	if w := other.do("GET", link, nil); w.Code != 200 || other.has() != "" {
		t.Fatal("a mail scanner spent the link")
	}
	key := url.Values{"key": {strings.SplitN(link, "=", 2)[1]}}
	if w := other.do("POST", basePath+"/open", key); w.Code != 303 || w.Header().Get("Location") != "/thanks?x=1" {
		t.Fatalf("open: %d %s", w.Code, w.Body)
	}
	f.eq("the other device", other.has(), "pack")
	third := f.browser()
	if w := third.do("POST", basePath+"/open", key); w.Code != 200 || third.has() != "" {
		t.Fatal("a link worked twice")
	}
	// Signing in later with that address, verified or not.
	f.users["a"], f.users["x"] = user{"u1", "ann@example.com", true}, user{"u2", "ann@example.com", false}
	third.cookies["session"] = "x"
	f.eq("unverified", third.has(), "")
	third.cookies["session"] = "a"
	f.eq("verified", third.has(), "pack")
	f.eq("asked by the site, unverified", f.open(obj{"for": "user:u2"}), "")
	f.eq("asked by the site, verified", f.open(obj{"for": "user:u1"}), "pack")
	// Bought again while open: the days add up.
	s, _ = b.buy("pack")
	f.st.pay(s, "ann@example.com", "")
	b.back(s)
	l := f.orders()
	if want := l[0].ClosesAt.AddDate(0, 0, 90); len(l) != 2 || !l[1].ClosesAt.Equal(want) {
		t.Fatalf("second pass closes %v, want %v", l[1].ClosesAt, want)
	}
	f.pass(100 * 24 * time.Hour)
	f.eq("still open", b.has(), "pack")
	f.pass(81 * 24 * time.Hour)
	f.eq("run out", b.has(), "")
}

func TestRestore(t *testing.T) {
	f := selling(t)
	b := f.browser()
	s, _ := b.buy("book")
	f.st.pay(s, "ann@example.com", "")
	b.back(s)
	if _, to := b.buy("book"); to != "https://shop.test/thanks?x=1" {
		t.Fatalf("bought for good twice: %s", to)
	}
	f.flush()
	f.mails = nil
	o := f.browser()
	yes := o.do("POST", basePath+"/restore", url.Values{"email": {"ANN@example.com"}}).Body.String()
	no := o.do("POST", basePath+"/restore", url.Values{"email": {"nobody@example.com"}}).Body.String()
	if yes != no {
		t.Fatal("the page says who bought")
	}
	count := func() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.mails) }
	f.eventually("a link", func() bool { return count() == 1 })
	// Refunded meanwhile: the link opens nothing.
	f.must("POST", "/v1/projects/shop/payments/orders/"+f.orders()[0].ID+"/refund", obj{})
	key := regexp.MustCompile(`open\?key=(\S+)`).FindStringSubmatch(f.mails[0].Text)[1]
	o.do("POST", basePath+"/open", url.Values{"key": {key}})
	f.eq("refunded", o.has(), "")
	f.eq("told", f.tells(), "paid:book ended:book:refund")
	// Old links do not work.
	f.must("POST", "/v1/projects/shop/payments/orders", obj{"offer": "book", "email": "ann@example.com"})
	o.do("POST", basePath+"/restore", url.Values{"email": {"ann@example.com"}})
	f.eventually("another link", func() bool { return count() == 2 })
	f.pass(31 * time.Minute)
	key = regexp.MustCompile(`open\?key=(\S+)`).FindStringSubmatch(f.mails[1].Text)[1]
	o.do("POST", basePath+"/open", url.Values{"key": {key}})
	f.eq("late", o.has(), "")
	for range 20 {
		o.do("POST", basePath+"/restore", url.Values{"email": {"ann@example.com"}})
	}
	time.Sleep(50 * time.Millisecond)
	if n := count(); n > 5 {
		t.Fatalf("%d emails to one address in an hour", n)
	}
}

// The tab was closed: the event does it, or our own check when that is lost.
func TestWithoutReturn(t *testing.T) {
	f := selling(t)
	b := f.browser()
	s, _ := b.buy("pack")
	f.send(live, liveSecret, "checkout.session.completed", f.st.pay(s, "a@example.com", ""))
	f.eventually("the event settles it", func() bool { return b.has() == "pack" })

	c := f.browser()
	s, _ = c.buy("book")
	f.st.pay(s, "c@example.com", "")
	f.m.checkAll(context.Background())
	f.eq("not yet", c.has(), "")
	f.pass(3 * time.Minute)
	f.m.checkAll(context.Background())
	f.eq("our own check", c.has(), "book")

	// A payment that clears days later.
	d := f.browser()
	s, _ = d.buy("book")
	f.st.pay(s, "d@example.com", "bank")
	if w := d.back(s); !strings.Contains(w.Body.String(), "can take a few days") || d.has() != "" {
		t.Fatalf("bank payment: %s", w.Body)
	}
	f.pass(72 * time.Hour)
	f.st.set(f.st.str(s, "payment_intent"), "status", "succeeded")
	f.st.set(s, "payment_status", "paid")
	f.m.checkAll(context.Background())
	f.eq("cleared", d.has(), "book")

	// A code for all of it.
	e := f.browser()
	s, _ = e.buy("book")
	f.st.pay(s, "e@example.com", "free")
	e.back(s)
	f.eq("free", e.has(), "book")

	// Nobody paid.
	g := f.browser()
	s, _ = g.buy("book")
	f.st.set(s, "status", "expired")
	f.pass(3 * time.Minute)
	f.m.checkAll(context.Background())
	if l := f.orders(); l[len(l)-1].Status != "expired" || l[len(l)-1].nextCheck != nil {
		t.Fatalf("%+v", l[len(l)-1])
	}
}

// What the mailroom goes by to write to somebody who did not finish.
func TestLapsed(t *testing.T) {
	f := selling(t)
	lapsed := func(session string) *Order {
		t.Helper()
		f.st.set(session, "status", "expired")
		f.pass(3 * time.Minute)
		f.m.checkAll(context.Background())
		l := f.orders()
		return l[len(l)-1]
	}
	const consent = "consent_collection[promotions]"
	buy := func(b *browser, form url.Values) string {
		t.Helper()
		m := urlRe.FindStringSubmatch(b.do("POST", basePath+"/pack", form).Body.String())
		if m == nil {
			t.Fatal("no checkout")
		}
		return strings.TrimPrefix(m[1], "https://checkout.stripe.test/")
	}
	// Ticked on the site.
	s := buy(f.browser(), url.Values{"email": {"A@example.com"}, "remind": {"yes"}})
	f.eq("filled in", f.st.form[s].Get("customer_email"), "a@example.com")
	if o := lapsed(s); !o.remind || o.lapsedAt == nil || o.Email != "a@example.com" {
		t.Errorf("%+v", o)
	}
	// Not ticked: the address goes to Stripe and no further.
	s = buy(f.browser(), url.Values{"email": {"b@example.com"}})
	if o := lapsed(s); o.remind || o.lapsedAt == nil || f.st.form[s].Get("customer_email") != "b@example.com" || f.st.form[s].Has(consent) {
		t.Errorf("%+v", o)
	}
	// Ticked for one address, and another typed at Stripe: no yes of theirs.
	s = buy(f.browser(), url.Values{"email": {"mine@example.com"}, "remind": {"yes"}})
	f.st.set(s, "customer_details", obj{"email": "theirs@example.com"})
	if o := lapsed(s); o.remind || o.Email != "theirs@example.com" {
		t.Errorf("%+v", o)
	}
	// What somebody typed is not who paid.
	c := f.browser()
	s = buy(c, url.Values{"email": {"typo@example.com"}, "remind": {"yes"}})
	f.st.pay(s, "c@example.com", "")
	c.back(s)
	f.eq("has it", c.has(), "pack")
	f.eq("the payer", f.orders()[3].Email, "c@example.com")

	// With an email about it in the mailroom, Stripe asks.
	if err := f.apply(strings.Replace(shop, `"services":{`, `"services":{"mailroom":{"emails":{"cart":{"abandons":"pack","after":"1 day","subject":"x","words":"y"}}},`, 1)); err != nil {
		t.Fatal(err)
	}
	s = buy(f.browser(), url.Values{})
	f.eq("asks", f.st.form[s].Get(consent), "auto")
	f.st.set(s, "consent", obj{"promotions": "opt_in"}, "customer_details", obj{"email": "d@example.com"})
	if o := lapsed(s); !o.remind || o.Email != "d@example.com" {
		t.Errorf("%+v", o)
	}
	f.st.noConsent = true // an account in a country where it may not ask
	s = buy(f.browser(), url.Values{})
	f.eq("then not", f.st.form[s].Get(consent), "")
	if other, _ := f.browser().buy("book"); f.st.form[other].Has(consent) {
		t.Error("asked for another offer")
	}
}

func TestRefundsAndDisputes(t *testing.T) {
	f := selling(t)
	b := f.browser()
	s, _ := b.buy("all")
	f.st.pay(s, "a@example.com", "")
	b.back(s)
	f.eq("both", b.has(), "book pack")
	o := f.orders()[0]
	path := "/v1/projects/shop/payments/orders/" + o.ID
	f.must("POST", path+"/refund", obj{"amount": 500})
	f.eq("a part", b.has(), "book pack")
	pi := f.st.str(s, "payment_intent")
	ch := f.st.str(pi, "latest_charge")
	dp := f.st.add("rk_live_aaa", "dp", obj{"charge": ch, "payment_intent": pi, "status": "needs_response"})
	f.st.set(ch, "disputed", true)
	news := func(kind string) { f.send(live, liveSecret, kind, f.st.set(dp)) }
	news("charge.dispute.created")
	f.eventually("disputed", func() bool { return b.has() == "" })
	f.st.set(dp, "status", "won")
	news("charge.dispute.closed")
	f.eventually("won", func() bool { return b.has() == "book pack" })
	f.st.set(dp, "status", "warning_closed")
	f.st.set(ch, "amount_refunded", int64(3900))
	f.send(live, liveSecret, "charge.refunded", f.st.set(ch))
	f.eventually("refunded in Stripe", func() bool { return b.has() == "" })
	f.eq("told", f.tells(), "paid:all changed:all:refund ended:all:dispute changed:all:dispute ended:all:dispute")
	if c, body := f.call("POST", path+"/refund", obj{}); c != 422 || !strings.Contains(string(body), "already been refunded") {
		t.Fatalf("refunded twice: %d %s", c, body)
	}

	// Paid and refunded before we heard of either.
	c := f.browser()
	s, _ = c.buy("book")
	f.st.pay(s, "c@example.com", "")
	ch = f.st.str(f.st.str(s, "payment_intent"), "latest_charge")
	f.st.set(ch, "amount_refunded", int64(1900))
	f.send(live, liveSecret, "charge.refunded", f.st.set(ch))
	f.eventually("the order is known", func() bool { l := f.orders(); return l[len(l)-1].Status == "paid" })
	f.eq("never open", c.has(), "")

	// The key may not refund: say where to do it.
	d := f.browser()
	s, _ = d.buy("book")
	f.st.pay(s, "d@example.com", "")
	d.back(s)
	f.st.deny = "refunds"
	l := f.orders()
	if code, body := f.call("POST", "/v1/projects/shop/payments/orders/"+l[len(l)-1].ID+"/refund", obj{}); code != 422 || !strings.Contains(string(body), "dashboard.stripe.com") {
		t.Fatalf("%d %s", code, body)
	}
}

func TestMembership(t *testing.T) {
	f := selling(t)
	f.users["a"] = user{"u1", "ann@example.com", true}
	b := f.browser()
	b.cookies["session"] = "a"
	s, _ := b.buy("monthly")
	q := f.st.form[s]
	if q.Get("subscription_data[trial_period_days]") != "7" || q.Get("customer_email") != "ann@example.com" || q.Get("metadata[tiffin_user]") != "u1" {
		t.Fatalf("%v", q)
	}
	f.st.pay(s, "billing@example.com", "")
	b.back(s)
	f.eq("trial", b.has(), "pro")
	phone := f.browser()
	phone.cookies["session"] = "a"
	f.eq("another device", phone.has(), "pro")
	f.users["p"] = user{"u9", "billing@example.com", true}
	payer := f.browser()
	payer.cookies["session"] = "p"
	f.eq("the payer's own account", payer.has(), "")

	sub := f.st.str(s, "subscription")
	news := func() { f.send(live, liveSecret, "customer.subscription.updated", f.st.set(sub)) }
	status := func() string { l := f.orders(); return l[0].SubStatus }
	f.st.set(sub, "status", "past_due")
	news()
	f.eventually("a failed card", func() bool { return status() == "past_due" })
	f.eq("grace", b.has(), "pro")
	if err := f.apply(strings.Replace(shop, `"payments":{`, `"payments":{"grace":false,`, 1)); err != nil {
		t.Fatal(err)
	}
	f.eq("no grace", b.has(), "")
	if err := f.apply(shop); err != nil {
		t.Fatal(err)
	}
	f.st.set(sub, "status", "active")
	news()
	f.eventually("paid after all", func() bool { return status() == "active" })

	// Wanting another plan leads to changing this one.
	if _, to := b.buy("yearly"); !strings.HasPrefix(to, "https://billing.stripe.test/cus_") {
		t.Fatalf("a second subscription: %s", to)
	}
	if w := b.do("GET", basePath+"/manage", nil); w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "https://billing.stripe.test/") {
		t.Fatalf("manage: %d", w.Code)
	}
	if n := f.st.count("bpc"); n != 1 {
		t.Fatalf("%d portal settings", n)
	}
	items, _ := f.m.catalog(context.Background(), "shop", must(f.m.spec(context.Background(), "shop")), must(hooks.Account(context.Background(), live)))
	year := f.now().AddDate(1, 0, 0).Unix()
	f.st.mu.Lock()
	f.st.objs[sub]["items"] = obj{"data": []any{obj{"current_period_end": year, "quantity": int64(1), "price": f.st.objs[items["yearly"].Price]}}}
	f.st.mu.Unlock()
	news()
	f.eventually("the other plan", func() bool { return f.orders()[0].Offer == "yearly" })

	// Cancelled: open to the end of what was paid.
	f.st.set(sub, "cancel_at_period_end", true)
	news()
	f.eventually("cancelling", func() bool { return f.orders()[0].CancelsAt != nil })
	f.eq("until the end", b.has(), "pro")
	f.eq("told", f.tells(), "paid:monthly changed:monthly:payment changed:monthly:payment changed:yearly:plan changed:yearly:cancel")
	f.pass(366 * 24 * time.Hour)
	f.eq("over", b.has(), "")
	f.st.set(sub, "status", "canceled")
	news()
	f.eventually("ended", func() bool { return status() == "canceled" })
	// Back again: no second trial, same customer.
	s, _ = b.buy("monthly")
	if q := f.st.form[s]; q.Has("subscription_data[trial_period_days]") || q.Get("customer") == "" {
		t.Fatalf("%v", q)
	}
	f.st.pay(s, "x", "")
	b.back(s)
	f.eq("back", b.has(), "pro")

	// A disputed renewal names only its charge.
	l := f.orders()
	last := l[len(l)-1]
	ch := f.st.add("rk_live_aaa", "ch", obj{"paid": true, "amount": int64(1900), "amount_refunded": int64(0), "disputed": true, "customer": last.Customer, "payment_intent": "pi_renewal"})
	f.st.mu.Lock()
	f.st.invoice("rk_live_aaa", last.Subscription, "pi_renewal")
	f.st.mu.Unlock()
	dp := f.st.add("rk_live_aaa", "dp", obj{"charge": ch, "payment_intent": "pi_renewal", "status": "needs_response"})
	uid := must(f.p.DB.ProjectUID(context.Background(), "shop"))
	f.st.add("rk_live_aaa", "pi", obj{"id": "pi_renewal", "metadata": obj{"app": hooks.Tag(uid)}})
	f.send(live, liveSecret, "charge.dispute.created", f.st.set(dp))
	f.eventually("disputed", func() bool { return b.has() == "" })
	// Closed by hand: cancelled there too.
	f.must("POST", "/v1/projects/shop/payments/orders/"+last.ID+"/end", nil)
	f.eq("cancelled in Stripe", f.st.str(last.Subscription, "status"), "canceled")
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// What a site's own server asks for.
func TestServer(t *testing.T) {
	f := selling(t)
	b := f.browser()
	for _, o := range []string{"launch", "quote", "nothing"} {
		if w := b.do("POST", basePath+"/"+o, url.Values{}); w.Code != 404 {
			t.Errorf("a plain form got %s: %d", o, w.Code)
		}
	}
	c, out := f.ask("checkout", obj{"offer": "launch", "host": "shop.test", "back": "/hi"})
	if c != 200 || !strings.HasPrefix(out["url"].(string), "https://shop.test/_tiffin/pay/go/order_") {
		t.Fatalf("%d %v", c, out)
	}
	to := out["url"].(string)
	w := b.do("GET", to, nil)
	s := strings.TrimPrefix(w.Header().Get("Location"), "https://checkout.stripe.test/")
	thief := f.browser()
	if x := thief.do("GET", to, nil); x.Code != 303 {
		t.Fatal(x.Code)
	}
	f.st.pay(s, "a@example.com", "")
	b.back(s)
	f.eq("the first browser there", b.has(), "pack")
	f.eq("the second", thief.has(), "")
	if w := b.do("GET", to[:len(to)-1]+"0x", nil); w.Code != 404 {
		t.Fatalf("a forged link: %d", w.Code)
	}

	// For a firm, with an amount, an end and a ref of the site's own.
	until := f.now().AddDate(0, 0, 10)
	c, out = f.ask("checkout", obj{"offer": "quote", "for": "firm:12", "amount": "12.50 EUR", "until": until, "ref": "q-7", "quantity": 2, "host": "shop.test", "cookie": b.header()})
	if c != 200 {
		t.Fatalf("%d %v", c, out)
	}
	s = strings.TrimPrefix(out["url"].(string), "https://checkout.stripe.test/")
	f.st.pay(s, "boss@example.com", "")
	b.back(s)
	f.eq("the firm", f.open(obj{"for": "firm:12"}), "quote")
	f.eq("another firm", f.open(obj{"for": "firm:13"}), "")
	f.eq("not its payer", b.has(), "pack")
	f.flush()
	if n := f.told[len(f.told)-1]; n.Ref != "q-7" || n.Total != 2500 || n.Currency != "eur" || n.For != "firm:12" || n.ID == "" || n.Version != 1 || !n.Until.Equal(until) {
		t.Fatalf("%+v", n)
	}
	for _, m := range f.mails {
		if m.To[0] == "boss@example.com" {
			t.Fatal("the site's own business got our email")
		}
	}
	f.pass(11 * 24 * time.Hour)
	f.eq("ended", f.open(obj{"for": "firm:12"}), "")

	for _, x := range []struct {
		body obj
		says string
	}{
		{obj{"offer": "quote", "host": "shop.test"}, "priced for each sale"},
		{obj{"offer": "pack", "amount": "1 USD", "host": "shop.test"}, "in the config"},
		{obj{"offer": "pack", "host": "pr-7.shop.test"}, "previews can't sell"},
		{obj{"offer": "nope", "host": "shop.test"}, "nothing called"},
		{obj{"offer": "monthly", "until": until.AddDate(1, 0, 0), "host": "shop.test"}, "until does not go"},
		{obj{"offer": "pack", "for": "me", "host": "shop.test"}, "a kind and an id"},
	} {
		if c, out := f.ask("checkout", x.body); c < 400 || !strings.Contains(fmt.Sprint(out["error"]), x.says) {
			t.Errorf("%v: %d %v", x.body, c, out)
		}
	}
	// Bought as often as wanted.
	for range 2 {
		s, _ = b.buy("credits")
		f.st.pay(s, "a@example.com", "")
		b.back(s)
	}
	if l := f.orders(); l[len(l)-1].Offer != "credits" || l[len(l)-2].Offer != "credits" {
		t.Fatal("credits once only")
	}
	// Sent again after the site's database went back a day.
	f.flush()
	n := len(f.told)
	if out := f.must("POST", "/v1/projects/shop/payments/resend", obj{"since": f.now().Add(-time.Hour)}); out["notices"] != 2.0 {
		t.Fatalf("%v", out)
	}
	f.flush()
	if len(f.told) != n+2 || f.told[n].ID != f.told[n-2].ID {
		t.Fatalf("%d then %d", n, len(f.told))
	}
	// Without the key, nothing.
	r := httptest.NewRequest("POST", "/v1/access", strings.NewReader(`{"for":"firm:12"}`))
	r.Header.Set("Authorization", "Bearer tpk_shop_"+strings.Repeat("0", 48))
	rec := httptest.NewRecorder()
	f.site.ServeHTTP(rec, r)
	if rec.Code != 401 {
		t.Fatalf("a wrong key: %d", rec.Code)
	}
	// Two reports bought in one browser: both are open, the latest first.
	for _, ref := range []string{"r-1", "r-2"} {
		if c, out = f.ask("checkout", obj{"offer": "launch", "ref": ref, "again": true, "host": "shop.test", "cookie": b.header()}); c != 200 {
			t.Fatalf("%d %v", c, out)
		}
		to := out["url"].(string)
		if strings.HasPrefix(to, "https://shop.test/") {
			to = b.do("GET", to, nil).Header().Get("Location")
		}
		s = strings.TrimPrefix(to, "https://checkout.stripe.test/")
		f.st.pay(s, "a@example.com", "")
		b.back(s)
	}
	_, out = f.ask("access", obj{"cookie": b.header()})
	var refs []string
	for _, g := range out["open"].([]any) {
		if r, _ := g.(map[string]any)["ref"].(string); r != "" {
			refs = append(refs, r)
		}
	}
	f.eq("each report", strings.Join(refs, " "), "r-2 r-1")
}

func TestPages(t *testing.T) {
	f := selling(t)
	b := f.browser()
	r := httptest.NewRequest("POST", basePath+"/pack", nil)
	r.Host = "shop.test"
	r.Header.Set("Origin", "https://evil.test")
	w := httptest.NewRecorder()
	f.site.ServeHTTP(w, r)
	if w.Code != 403 || f.st.count("cs") != 0 {
		t.Fatalf("another site's form: %d", w.Code)
	}
	if w := b.do("GET", basePath+"/pack?back=https://evil.test", nil); w.Code != 200 || strings.Contains(w.Body.String(), "evil") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for in, want := range map[string]string{"/a?b=c#d": "/a?b=c#d", "//evil.test": "/", "https://evil.test": "/", "/\\evil.test": "/", "/_tiffin/pay/manage": "/", "": "/", "javascript:x": "/"} {
		f.eq(in, localPath(in), want)
	}
	other := f.browser()
	other.host = "nowhere.test"
	if w := other.do("GET", basePath+"/restore", nil); w.Code != 404 {
		t.Fatalf("an unknown address: %d", w.Code)
	}
	// Stripe is down: a sorry page and an order that harms nobody; then it works.
	f.st.down = true
	if w := b.do("POST", basePath+"/pack", url.Values{}); w.Code != 503 || !strings.Contains(w.Body.String(), "nothing was charged") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.st.down = false
	s, _ := b.buy("pack")
	f.st.pay(s, "a@example.com", "")
	f.st.down = true
	if w := b.back(s); w.Header().Get("Refresh") == "" {
		t.Fatal("no second look")
	}
	f.eq("still answers", b.has(), "")
	f.st.down = false
	b.back(s)
	f.eq("after all", b.has(), "pack")
	// A hidden button for scripts.
	req := httptest.NewRequest("POST", basePath+"/credits", nil)
	req.Host = "shop.test"
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Accept", "application/json")
	w = httptest.NewRecorder()
	f.site.ServeHTTP(w, req)
	if !strings.HasPrefix(w.Body.String(), `{"url":"https://checkout.stripe.test/`) {
		t.Fatal(w.Body)
	}
}

// Two accounts, two projects, two modes and another box: nothing mixes.
func TestAccounts(t *testing.T) {
	f := setup(t)
	if err := f.apply(shop); err == nil || !strings.Contains(err.Error(), "tiffin payments connect") {
		t.Fatalf("sold without an account: %v", err)
	}
	f.must("POST", "/v1/payments/accounts", obj{"key": "rk_live_aaa000000000000"})
	if err := f.apply(shop); err != nil {
		t.Fatal(err)
	}
	if out := f.must("POST", "/v1/payments/accounts", obj{"key": "rk_live_aaa111111111111"}); out["first"] != true || f.st.count("we") != 1 {
		t.Fatalf("a new key for the same account: %v, %d endpoints", out, f.st.count("we"))
	}
	if c, b := f.call("POST", "/v1/payments/accounts", obj{"key": "rk_live_bbb000000000000"}); c != 409 || !strings.Contains(string(b), "acct_aaa") {
		t.Fatalf("another account over the first: %d %s", c, b)
	}
	f.must("POST", "/v1/payments/accounts", obj{"name": "studio", "key": "rk_live_bbb000000000000"})
	f.must("POST", "/v1/payments/accounts", obj{"key": "rk_test_aaa000000000000"})
	two := `{"project":"studio","apps":{"web":{"routes":["studio.test"]}},"services":{"payments":{"account":"studio","offers":{"pack":{"price":"5 USD"}}}}}`
	if err := f.apply(two); err != nil {
		t.Fatal(err)
	}
	b := f.browser()
	b.host = "studio.test"
	s, _ := b.buy("pack")
	if f.st.str(s, "_of") != "rk_live_bbb" || f.st.objs[s]["amount_total"] != int64(500) {
		t.Fatalf("%v", f.st.objs[s])
	}
	// The other project's cookie, order and event change nothing here.
	f.st.pay(s, "a@example.com", "")
	f.send("studio", "whsec_rk_live_bbb", "checkout.session.completed", f.st.set(s))
	f.eventually("its own event", func() bool {
		l := must(f.m.store.find(context.Background(), "studio", `o.status = 'paid'`))
		return len(l) == 1
	})
	b.host = "shop.test"
	f.eq("the other project", b.has(), "")

	// Another box's sale on the same account goes to nobody here.
	f.send(live, liveSecret, "charge.refunded", obj{"id": "ch_x", "metadata": obj{"app": hooks.SaleTag + "00000000-0000-0000-0000-000000000000"}, "payment_intent": "pi_x"})

	// Test mode is its own world.
	if err := f.apply(strings.Replace(shop, `"payments":{`, `"payments":{"test":true,`, 1)); err != nil {
		t.Fatal(err)
	}
	c := f.browser()
	s, _ = c.buy("book")
	f.eq("mode", f.st.str(s, "_of"), "rk_test_aaa")
	f.st.pay(s, "t@example.com", "")
	c.back(s)
	f.eq("in test", c.has(), "book")
	if err := f.apply(shop); err != nil {
		t.Fatal(err)
	}
	f.eq("a test purchase on the live site", c.has(), "")

	// Moved to the other account: old sales are refunded where they were made.
	d := f.browser()
	s, _ = d.buy("book")
	f.eq("live", f.st.str(s, "_of"), "rk_live_aaa")
	f.st.pay(s, "d@example.com", "")
	d.back(s)
	if err := f.apply(strings.Replace(shop, `"payments":{`, `"payments":{"account":"studio",`, 1)); err != nil {
		t.Fatal(err)
	}
	f.eq("kept", d.has(), "book")
	l := f.orders()
	if o := f.must("POST", "/v1/projects/shop/payments/orders/"+l[len(l)-1].ID+"/refund", obj{}); o["refunded"] != 1900.0 {
		t.Fatalf("%v", o)
	}
	f.eq("refunded", d.has(), "")
	out := f.must("GET", "/v1/projects/shop/payments", nil)
	if out["account"] != "studio" || out["live"] != true || len(out["offers"].([]any)) != 8 {
		t.Fatalf("%v", out)
	}
	code, body := f.call("GET", "/v1/projects/shop/payments/orders?find=D@example.com", nil)
	if code != 200 || strings.Count(string(body), `"id":"order_`) != 1 {
		t.Fatalf("%d %s", code, body)
	}
}

// A sale from before the site sold through the box.
func TestImport(t *testing.T) {
	f := selling(t)
	old := f.st.add("rk_live_aaa", "cs", obj{"mode": "payment", "status": "complete", "payment_status": "paid", "amount_total": int64(1900), "currency": "usd", "client_reference_id": "their-own", "metadata": obj{"app": "old-shop"},
		"customer_details": obj{"email": "Old@example.com"}, "payment_intent": "pi_old"})
	f.st.add("rk_live_aaa", "ch", obj{"id": "ch_old", "paid": true, "amount": int64(1900), "amount_refunded": int64(0), "disputed": false, "payment_intent": "pi_old", "created": f.now().AddDate(0, -1, 0).Unix()})
	f.st.add("rk_live_aaa", "pi", obj{"id": "pi_old", "status": "succeeded", "metadata": obj{"app": "old-shop"}, "latest_charge": "ch_old"})
	for range 2 {
		o := f.must("POST", "/v1/projects/shop/payments/import", obj{"session": old, "offer": "pack"})
		if o["email"] != "old@example.com" || o["open"] != true {
			t.Fatalf("%v", o)
		}
	}
	l := f.orders()
	if len(l) != 1 || l[0].ClosesAt.After(f.now().AddDate(0, 0, 62)) {
		t.Fatalf("%d orders, %+v", len(l), l[0])
	}
	f.eq("nobody told", f.tells(), "")
	if len(f.mails) != 0 {
		t.Fatal("the buyer was written to")
	}
	f.users["o"] = user{"u5", "old@example.com", true}
	b := f.browser()
	b.cookies["session"] = "o"
	f.eq("theirs", b.has(), "pack")
	// Its refund carries the old tag, which no project claims.
	f.st.set("ch_old", "amount_refunded", int64(1900))
	f.send(live, liveSecret, "charge.refunded", f.st.set("ch_old"))
	f.eventually("the refund found it", func() bool { return b.has() == "" })
}
