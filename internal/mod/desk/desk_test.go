package desk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/llm"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type fixture struct {
	t     *testing.T
	m     *Module
	p     *platform.Platform
	owner string
	api   http.Handler
	asked []question
	says  answer
	fails error
}

var site = map[string]string{
	"/": `<html><head><title>Crisp Hours: time tracking for teams</title><meta name="description" content="Track time."><meta property="og:site_name" content="Crisp Hours"></head><body>
		<nav><a href="/pricing">Pricing</a><a href="/blog/a">Blog</a><a href="https://elsewhere.test/x">x</a></nav>
		<main><h1>Track time without the fuss</h1><p>Start a timer, <b>stop</b> it, send an invoice.</p><script>secret()</script><p hidden>not shown</p></main></body></html>`,
	"/pricing":     `<html><head><title>Pricing</title></head><body><h1>Pricing</h1><p>Teams pay $5 a person each month. The first 30 days are free, and you can cancel whenever you like.</p></body></html>`,
	"/blog/a":      `<html><head><title>Post</title></head><body><p>Start a timer, stop it, send an invoice.</p><p>` + "A long post about how to bill by the hour, with enough words to be worth keeping around." + `</p></body></html>`,
	"/sitemap.xml": `<?xml version="1.0"?><urlset><url><loc>https://crisphours.test/blog/a</loc></url><url><loc>https://crisphours.test/pricing</loc></url></urlset>`,
}

func setup(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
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
	p := &platform.Platform{DB: db, Tokens: tm, Engine: change.NewEngine(db), Home: root, DataRoot: root, Domain: "box.test", Secrets: sec,
		PublicURL: "https://dashboard.box.test", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	man, err := manifest.Parse([]byte(`{"project":"crisp","apps":{"web":{"routes":["crisphours.test"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := change.Resources(man)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := p.Engine.Plan(ctx, man.Project, res)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Engine.Apply(ctx, change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "test"},
		Authorize: func(*change.Plan) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	st := &store{pgtest.Open(t, db)}
	f := &fixture{t: t, p: p, owner: owner, says: answer{Reply: "It's $5 a person each month. See /pricing.", Answered: true, Kind: "question", Topic: "Price", micros: 2000}}
	for _, x := range platform.Modules() {
		if m, ok := x.(*Module); ok {
			f.m = m
		}
	}
	f.m.setup(p, st)
	f.m.proofs.bits = 8
	f.m.ask = func(_ context.Context, key string, q question) (answer, error) {
		if key != map[string]string{"anthropic": "sk-ant-test", "openai": "sk-proj-test"}[q.model.Provider] {
			t.Errorf("key %q", key)
		}
		f.asked = append(f.asked, q)
		return f.says, f.fails
	}
	f.m.fetch = func(_ context.Context, host, path string) (*http.Response, error) {
		w := httptest.NewRecorder()
		if body, ok := site[path]; ok && host == "crisphours.test" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, body)
		} else {
			w.WriteHeader(404)
		}
		return w.Result(), nil
	}
	f.api = api.New(api.Deps{DB: db, Engine: p.Engine, Tokens: tm, Platform: p}).Handler()
	return f
}

func (f *fixture) call(method, path string, body any) (int, map[string]any) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
	r.Header.Set("Authorization", "Bearer "+f.owner)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// visit sends a message the way the chat does, with the proof it has worked out.
func (f *fixture) visit(path, origin, ip string, body map[string]any) (int, map[string]any) {
	f.t.Helper()
	body["proof"] = f.proof()
	return f.post(path, origin, ip, body)
}

func (f *fixture) proof() string {
	pass := f.m.proofs.pass("crisphours.test")
	return pass + ":" + edge.SolveChallenge(pass, f.m.proofs.bits)
}

func (f *fixture) post(path, origin, ip string, body map[string]any) (int, map[string]any) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "https://crisphours.test"+basePath+path, strings.NewReader(string(b)))
	r.Header.Set("Origin", origin)
	r.Header.Set("X-Forwarded-For", ip)
	w := httptest.NewRecorder()
	f.m.handler().ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

const home = "https://crisphours.test"

func TestReadsTheSite(t *testing.T) {
	f := setup(t)
	k, err := f.m.learn(t.Context(), "crisp")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(k.Pages, []string{"/", "/pricing", "/blog/a"}) {
		t.Errorf("pages %v: pricing goes before posts, other sites are left out", k.Pages)
	}
	for _, want := range []string{"Start a timer, stop it, send an invoice.", "$5 a person", "Track time."} {
		if !strings.Contains(k.body, want) {
			t.Errorf("missing %q in\n%s", want, k.body)
		}
	}
	for _, no := range []string{"secret()", "not shown", "elsewhere"} {
		if strings.Contains(k.body, no) {
			t.Errorf("kept %q", no)
		}
	}
	if n := strings.Count(k.body, "Start a timer"); n != 1 {
		t.Errorf("a line repeated on two pages is there %d times", n)
	}
}

// A site with more pages than it reads: it still knows their addresses.
func TestKnowsPagesItDidNotRead(t *testing.T) {
	f := setup(t)
	read := f.m.fetch
	f.m.fetch = func(ctx context.Context, host, path string) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch {
		case path == "/sitemap.xml":
			_, _ = io.WriteString(w, "<urlset>")
			for i := range 60 {
				_, _ = fmt.Fprintf(w, "<url><loc>https://crisphours.test/p/%d</loc></url>", i)
			}
			_, _ = io.WriteString(w, "</urlset>")
		case strings.HasPrefix(path, "/p/"):
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<p>"+strings.Repeat("Words about "+path+". ", 10)+"</p>")
		default:
			return read(ctx, host, path)
		}
		return w.Result(), nil
	}
	k, err := f.m.learn(t.Context(), "crisp")
	if err != nil {
		t.Fatal(err)
	}
	_, others, _ := strings.Cut(k.body, "## Our other pages, by address only\n")
	if len(k.Pages) != maxPages || !strings.Contains(others, "/p/59\n") || strings.Contains(others, k.Pages[maxPages-1]+"\n") {
		t.Errorf("read %d pages, others:\n%s", len(k.Pages), others)
	}
}

// Safari before 16.4 can't read a lookbehind: one stops the whole script.
func TestScriptRunsInOlderSafari(t *testing.T) {
	for _, no := range []string{"(?<=", "(?<!"} {
		if strings.Contains(string(widgetJS), no) {
			t.Errorf("desk.js has a lookbehind, %s", no)
		}
	}
}

// Chrome on an iPhone puts its bar for passwords, cards and addresses over the
// keyboard of every textarea, so the question box isn't one.
func TestQuestionBoxIsNoFormField(t *testing.T) {
	if js := string(widgetJS); strings.Contains(js, "el('textarea'") || !strings.Contains(js, "plaintext-only") {
		t.Error("the question box in desk.js is a form field")
	}
}

// The button used to leave as someone scrolled, often just as a finger came
// down on it. Only the keyboard moves it aside now.
func TestButtonStaysWhileScrolling(t *testing.T) {
	js := string(widgetJS)
	if n := strings.Count(js, "classList.toggle('away'"); n != 1 || !strings.Contains(js, "classList.toggle('away', !!typing)") {
		t.Error("something other than typing hides the chat button")
	}
}

// A press that takes focus from the text box resizes the chat on a phone, and
// Send moved out from under the finger: the first tap did nothing.
func TestPressingSendKeepsFocus(t *testing.T) {
	if !strings.Contains(string(widgetJS), "panel.addEventListener('mousedown', e => { if (e.target.closest('button,a')) e.preventDefault() })") {
		t.Error("pressing a button in the chat takes focus from the text box")
	}
}

func TestFace(t *testing.T) {
	f := setup(t)
	f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"})
	script := func() string {
		w := httptest.NewRecorder()
		f.m.handler().ServeHTTP(w, httptest.NewRequest("GET", home+scriptPath, nil))
		return w.Body.String()
	}
	get := func(name string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		f.m.handler().ServeHTTP(w, httptest.NewRequest("GET", home+facePath+name, nil))
		return w
	}
	set := func(body map[string]any) (int, map[string]any) {
		return f.call("PATCH", "/v1/projects/crisp/desk", body)
	}

	if c, d := set(map[string]any{"enabled": true}); c != 200 {
		t.Fatalf("on: %d %v", c, d)
	}
	if js := script(); !strings.Contains(js, `"face":"`+facePath+`man?v=`) || !strings.Contains(js, "thanks for stopping by") {
		t.Fatalf("the default is the man and a warm hello: %.300s", js)
	}
	if w := get("man"); w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("man: %d", w.Code)
	}
	if c, _ := set(map[string]any{"avatar": "own"}); c != 422 {
		t.Fatalf("own without a picture: %d", c)
	}
	if w := get("own"); w.Code != 404 {
		t.Fatalf("no picture yet: %d", w.Code)
	}
	if c, _ := set(map[string]any{"picture": []byte("<svg onload=alert(1)>")}); c != 422 {
		t.Fatalf("not a picture: %d", c)
	}
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewGray(image.Rect(0, 0, 300, 500)))
	c, d := set(map[string]any{"picture": pic.Bytes()})
	if s, _ := d["settings"].(map[string]any); c != 200 || s["avatar"] != "own" || d["picture"] == nil {
		t.Fatalf("picture: %d %v", c, d)
	}
	w := get("own")
	cfg, kind, err := image.DecodeConfig(w.Body)
	if w.Code != 200 || err != nil || kind != "jpeg" || cfg.Width != faceSize || cfg.Height != faceSize {
		t.Fatalf("own: %d %s %+v %v", w.Code, kind, cfg, err)
	}
	// The picture is kept for later while another face is shown.
	set(map[string]any{"avatar": "woman"})
	if js := script(); !strings.Contains(js, facePath+"woman?v=") || get("own").Code != 404 {
		t.Fatal("the woman is chosen, the own picture is still public")
	}
	if c, _ := set(map[string]any{"avatar": "own"}); c != 200 || get("own").Code != 200 {
		t.Fatalf("back to the own picture: %d", c)
	}
	// The line under the name can be the owner's, and goes back to the usual one.
	if set(map[string]any{"tagline": "Ask me about hats"}); !strings.Contains(script(), `"tagline":"Ask me about hats"`) {
		t.Fatalf("tagline: %.300s", script())
	}
	if set(map[string]any{"tagline": ""}); !strings.Contains(script(), `"tagline":"Your AI assistant"`) {
		t.Fatalf("usual tagline: %.300s", script())
	}
	set(map[string]any{"avatar": "none"})
	if js := script(); strings.Contains(js, `"face"`) {
		t.Fatalf("none: %.300s", js)
	}
}

func TestVisitorConversation(t *testing.T) {
	f := setup(t)
	if hosts := f.m.scriptHosts(); hosts != nil {
		t.Fatalf("no key, no button: %v", hosts)
	}
	if c, _ := f.visit("/chat", home, "1.1.1.1", map[string]any{"text": "How much is it?"}); c != 404 {
		t.Fatalf("a site without a front desk answered %d", c)
	}
	if c, b := f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"}); c >= 300 {
		t.Fatalf("key: %d %v", c, b)
	}
	if _, err := f.m.learn(t.Context(), "crisp"); err != nil {
		t.Fatal(err)
	}
	c, d := f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": true, "notes": "Refunds within 30 days.", "hide": []string{"/app/*"}, "only": []string{"/", "/pricing"},
		"bubble": " Can I cancel? ", "bubbleTest": true})
	if c != 200 || d["live"] != true {
		t.Fatalf("set: %d %v", c, d)
	}
	if hosts := f.m.scriptHosts(); !slices.Equal(hosts["crisphours.test"], []string{scriptPath}) {
		t.Fatalf("hosts %v", hosts)
	}

	w := httptest.NewRecorder()
	f.m.handler().ServeHTTP(w, httptest.NewRequest("GET", home+scriptPath, nil))
	if js := w.Body.String(); !strings.Contains(js, `"name":"Crisp Hours help"`) || !strings.Contains(js, `"hide":["/app/*"],"only":["/","/pricing"]`) || !strings.Contains(js, `"bubble":"Can I cancel?","bubbleTest":true`) || strings.Contains(js, "Refunds") {
		t.Fatalf("script: %.300s", js)
	}

	c, r := f.visit("/chat", home, "1.1.1.1", map[string]any{"text": "How much is it?", "page": "/pricing?email=a@b.co"})
	if c != 200 || r["offer"] != false || !strings.Contains(r["reply"].(string), "$5") {
		t.Fatalf("chat: %d %v", c, r)
	}
	q := f.asked[0]
	if q.page != "/pricing" || q.site != "Crisp Hours" || q.notes != "Refunds within 30 days." || !strings.Contains(q.knowledge, "$5 a person") {
		t.Fatalf("asked with %+v", q)
	}
	// The next question carries the conversation; one without an answer offers a reply by email.
	f.says = answer{Reply: "I don't know.", Kind: "request", Topic: "Jira integration", micros: 500}
	c, r = f.visit("/chat", home, "1.1.1.1", map[string]any{"chat": r["chat"], "text": "Does it work with Jira?", "page": "/"})
	if c != 200 || r["offer"] != true || len(f.asked[1].history) != 1 {
		t.Fatalf("second: %d %v", c, r)
	}
	if c, _ := f.visit("/contact", home, "1.1.1.1", map[string]any{"chat": r["chat"], "email": "nope"}); c != 400 {
		t.Fatalf("a bad address: %d", c)
	}
	if c, _ := f.visit("/contact", home, "1.1.1.1", map[string]any{"chat": r["chat"], "email": "jane@example.com"}); c != 200 {
		t.Fatalf("contact: %d", c)
	}

	_, out := f.call("GET", "/v1/desk/chats?show=unanswered", nil)
	chats := out["items"].([]any)
	if len(chats) != 1 || chats[0].(map[string]any)["email"] != "jane@example.com" || len(chats[0].(map[string]any)["messages"].([]any)) != 2 {
		t.Fatalf("chats: %v", out)
	}
	_, out = f.call("GET", "/v1/desk/topics?project=crisp", nil)
	if ts := out["topics"].([]any); len(ts) != 2 || ts[0].(map[string]any)["example"] != "Does it work with Jira?" {
		t.Fatalf("topics: %v", out)
	}
	_, out = f.call("GET", "/v1/desk", nil)
	if out["spentToday"].(float64) != 0.0025 || len(out["keys"].([]any)) != 1 || strings.Contains(string(must(json.Marshal(out))), "sk-ant-test") {
		t.Fatalf("status: %v", out)
	}
	// Deleted when a visitor asks.
	if c, b := f.call("DELETE", "/v1/desk/chats/"+r["chat"].(string), nil); c >= 300 {
		t.Fatalf("delete: %d %v", c, b)
	}
	if _, out = f.call("GET", "/v1/desk/chats", nil); len(out["items"].([]any)) != 0 {
		t.Fatalf("still there: %v", out)
	}
}

// inbox is a fixture whose project has email, as every project on a box does.
func inbox(t *testing.T, from string) *fixture {
	f := setup(t)
	for _, x := range platform.Modules() {
		if rc, ok := x.(platform.Reconciler); ok && x.Name() == "email" {
			if err := rc.Reconcile(t.Context(), f.p, "crisp", "service/email", json.RawMessage(`{"from":"`+from+`"}`)); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"})
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": true, "site": "Crisp Hours"})
	return f
}

func TestInbox(t *testing.T) {
	f := inbox(t, "hello@crisphours.test")
	list := func(query string) (ids []string, next string) {
		t.Helper()
		c, out := f.call("GET", "/v1/desk/chats?"+query, nil)
		if c != 200 {
			t.Fatalf("%s: %d %v", query, c, out)
		}
		for _, x := range out["items"].([]any) {
			ids = append(ids, x.(map[string]any)["id"].(string))
		}
		next, _ = out["nextCursor"].(string)
		return
	}
	var ids []string
	for i := range 5 {
		_, r := f.visit("/chat", home, fmt.Sprintf("9.9.9.%d", i), map[string]any{"text": fmt.Sprintf("Question %d about 100%% refunds", i), "page": "/pricing"})
		ids = append([]string{r["chat"].(string)}, ids...)
	}
	// A page at a time, everything once.
	var seen []string
	for next := ""; ; {
		got, n := list("limit=2&cursor=" + next)
		seen = append(seen, got...)
		if next = n; next == "" {
			break
		}
	}
	slices.Sort(ids)
	if s := slices.Sorted(slices.Values(seen)); !slices.Equal(s, ids) {
		t.Fatalf("paged %v, want %v", seen, ids)
	}
	if c, _ := f.call("GET", "/v1/desk/chats?cursor=nonsense", nil); c != 422 {
		t.Fatalf("a made-up cursor: %d", c)
	}
	// Search: every word, anywhere in the conversation; % and _ are only characters.
	for q, want := range map[string]int{"question+refunds": 5, "refunds+3": 1, "100%25": 5, "0%25r": 0, "%2Fpricing": 5, "jira": 0} {
		if got, _ := list("search=" + q); len(got) != want {
			t.Errorf("search %q found %d, want %d", q, len(got), want)
		}
	}
	if got, _ := list("kind=problem"); len(got) != 0 {
		t.Errorf("problems: %v", got)
	}

	// A visitor waits from leaving an address until someone writes back.
	id := seen[0]
	if c, b := f.call("POST", "/v1/desk/chats/"+id+"/replies", map[string]any{"text": "Hi"}); c != 409 {
		t.Fatalf("a reply to nobody: %d %v", c, b)
	}
	f.visit("/contact", home, "8.8.8.8", map[string]any{"chat": id, "email": "jane@example.com"})
	if got, _ := list("show=waiting&search=JANE"); !slices.Equal(got, []string{id}) {
		t.Fatalf("waiting: %v", got)
	}
	if _, d := f.call("GET", "/v1/projects/crisp/desk", nil); d["waiting"] != 1.0 {
		t.Fatalf("desk: %v", d["waiting"])
	}
	c, b := f.call("POST", "/v1/desk/chats/"+id+"/replies", map[string]any{"text": "Yes, in full.\n"})
	if c != 200 || b["waiting"] != false || b["answersTo"] != "hello@crisphours.test" {
		t.Fatalf("reply: %d %v", c, b)
	}
	r := b["replies"].([]any)[0].(map[string]any)
	if r["text"] != "Yes, in full." || r["to"] != "jane@example.com" || r["subject"] != "Re: your question to Crisp Hours" || r["status"] != "captured" {
		t.Fatalf("kept: %v", r)
	}
	_, mail := f.call("GET", "/v1/projects/crisp/email/messages/"+r["message"].(string), nil)
	if text := mail["text"].(string); !strings.Contains(text, "Yes, in full.") || !strings.Contains(text, "You wrote on crisphours.test") || !strings.Contains(text, "> Question ") {
		t.Fatalf("mail: %q", text)
	}
	if got, _ := list("show=waiting"); len(got) != 0 {
		t.Fatalf("still waiting: %v", got)
	}
	if got, _ := list("show=replied&search=in+full"); !slices.Equal(got, []string{id}) {
		t.Fatalf("replied: %v", got)
	}
	// The next one lands below it in the visitor's mail program.
	_, b = f.call("POST", "/v1/desk/chats/"+id+"/replies", map[string]any{"text": "One more thing"})
	second := b["replies"].([]any)[1].(map[string]any)["message"].(string)
	_, mail = f.call("GET", "/v1/projects/crisp/email/messages/"+second, nil)
	if !strings.Contains(fmt.Sprint(mail["headers"]), "<"+r["message"].(string)+"@box.test>") {
		t.Fatalf("not threaded: %v", mail["headers"])
	}
	// They come back with something the assistant can't answer: waiting again.
	f.says = answer{Reply: "I don't know.", Kind: "question", Topic: "Refunds", micros: 1}
	f.visit("/chat", home, "8.8.8.8", map[string]any{"chat": id, "text": "And abroad?"})
	if got, _ := list("show=waiting"); !slices.Equal(got, []string{id}) {
		t.Fatalf("back again: %v", got)
	}
	if c, b := f.call("PATCH", "/v1/desk/chats/"+id, map[string]any{"waiting": false}); c != 200 || b["waiting"] != false {
		t.Fatalf("done: %d %v", c, b)
	}
	f.call("DELETE", "/v1/desk/chats/"+id, nil)
	var n int
	if err := f.m.store.db.Every(t.Context(), func(tx platdb.Tx) error {
		return tx.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM support.messages WHERE conversation = $1) + (SELECT count(*) FROM support.replies WHERE conversation = $1)`, id).Scan(&n)
	}); err != nil || n != 0 {
		t.Fatalf("replies left after deleting: %d %v", n, err)
	}
}

func TestReplyNeedsAMailbox(t *testing.T) {
	f := inbox(t, "crisp@box.test")
	_, r := f.visit("/contact", home, "1.2.3.4", map[string]any{"email": "jane@example.com", "text": "Call me"})
	path := "/v1/desk/chats/" + r["chat"].(string) + "/replies"
	if c, b := f.call("POST", path, map[string]any{"text": "Hi"}); c != 409 || !strings.Contains(b["detail"].(string), "mailbox") {
		t.Fatalf("answers would reach nobody: %d %v", c, b)
	}
	if c, _ := f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"replyTo": "nope"}); c != 422 {
		t.Fatalf("not an address: %d", c)
	}
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"replyTo": "hello@crisphours.test"})
	if c, b := f.call("POST", path, map[string]any{"text": "Hi"}); c != 200 || b["answersTo"] != "hello@crisphours.test" {
		t.Fatalf("with one: %d %v", c, b)
	}
}

func must[T any](v T, _ error) T { return v }

func TestLimitsAndFailures(t *testing.T) {
	f := setup(t)
	f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"})
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": true})
	ask := func(ip string) (int, map[string]any) {
		return f.visit("/chat", home, ip, map[string]any{"text": "How much is it?"})
	}
	if c, _ := f.visit("/chat", "https://elsewhere.test", "2.2.2.2", map[string]any{"text": "How much is it?"}); c != 403 {
		t.Fatalf("another site's page: %d", c)
	}
	for i := range visitorPerMinute {
		if c, _ := ask("3.3.3.3"); c != 200 {
			t.Fatalf("message %d: %d", i, c)
		}
	}
	if c, _ := ask("3.3.3.3"); c != 429 {
		t.Fatalf("one too many: %d", c)
	}
	if c, _ := ask("4.4.4.4"); c != 200 {
		t.Fatalf("someone else: %d", c)
	}
	// Claude is down: the visitor can leave a message, and what they asked is kept.
	f.fails = errors.New("Claude answered 529 overloaded_error")
	if c, r := ask("5.5.5.5"); c != 200 || r["offer"] != true || strings.Contains(r["reply"].(string), "529") {
		t.Fatalf("down: %d %v", c, r)
	}
	f.fails = nil
	// The day's money is spent: nothing more is asked.
	f.call("PUT", "/v1/desk/limits", map[string]any{"dailyDollars": 0.001})
	n := len(f.asked)
	if c, r := ask("6.6.6.6"); c != 200 || r["offer"] != true || len(f.asked) != n {
		t.Fatalf("over the cap: %d %v, asked %d", c, r, len(f.asked)-n)
	}
	// Off means off.
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": false})
	if c, _ := ask("7.7.7.7"); c != 404 || len(f.m.scriptHosts()) != 0 {
		t.Fatalf("off: %d", c)
	}
}

// A script that posts messages without having opened the page gets nothing: no
// answer, no conversation, no email to the owner.
func TestNeedsAPageThatDidTheWork(t *testing.T) {
	f := setup(t)
	f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"})
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": true})
	w := httptest.NewRecorder()
	f.m.handler().ServeHTTP(w, httptest.NewRequest("GET", home+basePath+"/pass", nil))
	var got struct {
		Pass string
		Bits int
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Bits != 8 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("pass: %s %v", w.Body, err)
	}
	good := got.Pass + ":" + edge.SolveChallenge(got.Pass, got.Bits)
	lazy := ""
	for n := 0; lazy == ""; n++ {
		if s := strconv.Itoa(n); edge.LeadingZeroBits(got.Pass, s) < got.Bits {
			lazy = got.Pass + ":" + s
		}
	}
	other := f.m.proofs.pass("elsewhere.test")
	old := f.m.proofs.pass("crisphours.test")
	for name, p := range map[string]any{"none": nil, "made up": "abc.1.def:1", "no work": lazy, "another site's": other + ":" + edge.SolveChallenge(other, 8)} {
		for _, path := range []string{"/chat", "/contact"} {
			if c, _ := f.post(path, home, "1.1.1.1", map[string]any{"text": "How much is it?", "email": "a@example.com", "proof": p}); c != 428 {
				t.Errorf("%s, %s: %d", path, name, c)
			}
		}
	}
	if _, out := f.call("GET", "/v1/desk/chats", nil); len(f.asked) != 0 || len(out["items"].([]any)) != 0 {
		t.Fatalf("asked %d, kept %v", len(f.asked), out)
	}
	q := func(p string) int {
		c, _ := f.post("/chat", home, "1.1.1.1", map[string]any{"text": "How much is it?", "proof": p})
		return c
	}
	if c := q(good); c != 200 {
		t.Fatalf("with the work done: %d", c)
	}
	if c := q(good); c != 428 {
		t.Fatalf("the same proof twice: %d", c)
	}
	f.m.proofs.now = func() time.Time { return time.Now().Add(proofTTL + time.Second) }
	if c := q(old + ":" + edge.SolveChallenge(old, 8)); c != 428 {
		t.Fatalf("an old pass: %d", c)
	}
	if c := q(f.proof()); c != 200 || len(f.m.proofs.used) != 1 {
		t.Fatalf("a new one: %d, %d remembered", c, len(f.m.proofs.used))
	}
}

func TestSmallTalkNeedsNoModel(t *testing.T) {
	for _, s := range []string{"hi", "Hi!", "hello there", "HEY", "heyyy", "Good morning.", "thanks", "Thank you so much!"} {
		if smallTalk(s) == "" {
			t.Errorf("%q went to the model", s)
		}
	}
	for _, s := range []string{"What is free?", "What's the product", "pricing", "ok", "yes", "hi, is it free?", "Hello, what is Saylark?", "thanks but it still fails", "test"} {
		if r := smallTalk(s); r != "" {
			t.Errorf("%q got %q", s, r)
		}
	}
	f := setup(t)
	f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"})
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": true})
	if c, r := f.visit("/chat", home, "1.1.1.1", map[string]any{"text": "hi"}); c != 200 || r["offer"] != false || len(f.asked) != 0 {
		t.Fatalf("hi: %d %v, asked %d", c, r, len(f.asked))
	}
}

// One site under a flood can't use up what the others answer with.
func TestOneSiteGetsAShare(t *testing.T) {
	for n, want := range map[int]float64{0: 2, 1: 2, 2: 1, 4: .5, 40: .5} {
		if got := share(2, n); got != want {
			t.Errorf("share of %d: %v", n, got)
		}
	}
	f := setup(t)
	f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"})
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": true})
	f.call("PUT", "/v1/desk/limits", map[string]any{"dailyDollars": 0.008}) // an answer is $0.002
	ask := func() bool {
		_, r := f.visit("/chat", home, fmt.Sprintf("9.9.9.%d", len(f.asked)), map[string]any{"text": "How much is it?"})
		return r["offer"] == false
	}
	for range 2 {
		if !ask() {
			t.Fatal("alone, a site may use it all")
		}
	}
	man, err := manifest.Parse([]byte(`{"project":"other","apps":{"web":{"routes":["other.test"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.p.Engine.Plan(t.Context(), man.Project, must(change.Resources(man)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Engine.Apply(t.Context(), change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "test"}, Authorize: func(*change.Plan) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if err := f.p.DB.KVPut(t.Context(), kvNS, "site/other", []byte(`{"enabled":true}`)); err != nil {
		t.Fatal(err)
	}
	if ask() {
		t.Fatal("with two sites, one went past its half")
	}
	// The other one still has its own.
	if m := f.m.respond(t.Context(), &Chat{ID: "o", Project: "other"}, "/", "How much is it?"); !m.Answered {
		t.Fatalf("the other site: %+v", m)
	}
}

// Visitors are told that an AI answers, not whose model it is.
func namesModel(js string) bool {
	js = strings.ToLower(js)
	return !strings.Contains(js, "your ai assistant") || slices.ContainsFunc([]string{"claude", "anthropic", "haiku", "openai", "gpt"}, func(s string) bool { return strings.Contains(js, s) })
}

func TestChoosingAModel(t *testing.T) {
	f := setup(t)
	f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-ant-test"})
	f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"enabled": true})
	script := func() string {
		w := httptest.NewRecorder()
		f.m.handler().ServeHTTP(w, httptest.NewRequest("GET", home+scriptPath, nil))
		return w.Body.String()
	}
	ask := func() string {
		if c, r := f.visit("/chat", home, "1.1.1.1", map[string]any{"text": "How much is it?"}); c != 200 || r["offer"] != false {
			t.Fatalf("chat: %d %v", c, r)
		}
		return f.asked[len(f.asked)-1].model.ID
	}
	if got := ask(); got != "claude-haiku-5-5" || namesModel(script()) {
		t.Fatalf("by default %s answers", got)
	}
	if c, _ := f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"model": "claude-opus-5-6"}); c != 200 || ask() != "claude-opus-5-6" {
		t.Fatalf("Opus: %d", c)
	}
	if c, _ := f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"model": "gpt-2"}); c != 422 {
		t.Fatalf("a model nobody offers: %d", c)
	}
	// Without OpenAI's key the button would vanish, so it is refused.
	if c, b := f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"model": "gpt-6-luna"}); c != 409 || !strings.Contains(b["detail"].(string), "OpenAI") {
		t.Fatalf("no key: %d %v", c, b)
	}
	if ask() != "claude-opus-5-6" {
		t.Fatal("a refused change changed something")
	}
	if c, _ := f.call("PUT", "/v1/desk/key", map[string]any{"key": "nonsense"}); c != 422 {
		t.Fatalf("not a key: %d", c)
	}
	if c, b := f.call("PUT", "/v1/desk/key", map[string]any{"key": "sk-proj-test"}); c >= 300 {
		t.Fatalf("OpenAI key: %d %v", c, b)
	}
	if c, _ := f.call("PATCH", "/v1/projects/crisp/desk", map[string]any{"model": "gpt-6-luna"}); c != 200 || ask() != "gpt-6-luna" || namesModel(script()) {
		t.Fatalf("Luna: %d", c)
	}
	_, out := f.call("GET", "/v1/desk/models?project=crisp", nil)
	if ms := out["models"].([]any); len(ms) != len(llm.Models) || ms[0].(map[string]any)["default"] != true || ms[0].(map[string]any)["keySet"] != true || ms[0].(map[string]any)["estimate"].(float64) <= 0 {
		t.Fatalf("models: %v", out)
	}
	// A model that is no longer offered gives way to the default.
	if got := (Settings{Model: "claude-gone"}).model().ID; got != llm.Default {
		t.Fatalf("gone: %s", got)
	}
}

// The assistant speaks for the company, not about its website.
func TestSpeaksAsUs(t *testing.T) {
	p := systemPrompt(question{name: "Shop help", site: "Shop", host: "shop.test", notes: "NOTES", knowledge: "PAGES"})
	for _, want := range []string{"You are Shop help, the automated assistant on shop.test, the website of Shop.", "Speak as part of Shop:", "AI assistant of Shop.", "only help with Shop.", "<notes>\nNOTES\n</notes>", "<our_pages>\nPAGES\n</our_pages>"} {
		if !strings.Contains(p, want) {
			t.Errorf("no %q in the prompt", want)
		}
	}
	if strings.Contains(p, "%!") {
		t.Error("the prompt's values don't match its verbs")
	}
	if strings.Contains(cantAnswer, "the team") {
		t.Error(cantAnswer)
	}
}

func TestLinksOnlyToRealPages(t *testing.T) {
	known := "## /: Home\n## /guides/: Guides\n## /pricing: Pricing\nSee /practice-test/ too.\n/guides/refunds/\n"
	for in, want := range map[string]string{
		"Our guides at /guides/ help.":           "Our guides at /guides/ help.",
		"See /guides/refunds/.":                  "See /guides/refunds/.",
		"See /guides/how-to-pass/, or /pricing.": "See /guides/, or /pricing.",
		"Prices are on /pricing/.":               "Prices are on /pricing.",
		"It costs $5 and/or nothing, 24/7.":      "It costs $5 and/or nothing, 24/7.",
		"Try /practice/ (/practice-test/).":      "Try /practice/ (/practice-test/).",
		"https://shop.test/nowhere/ is ours.":    "https://shop.test/nowhere/ is ours.",
	} {
		if got := realPaths(in, known); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestReadingAnAnswer(t *testing.T) {
	a, err := readAnswer(`{"reply":"It is free.","answered":true,"kind":"Question","topic":"price"}`)
	if err != nil || a.Reply != "It is free." || !a.Answered || a.Kind != "question" {
		t.Errorf("%+v %v", a, err)
	}
	for text, want := range map[string]string{
		`{"reply":"","answered":false,"kind":"question","topic":"price"}`:       "an empty reply, answered false",
		`{"reply":{"text":"secret"},"answered":true,"kind":"other","topic":""}`: "reply is a object",
		`["secret"]`: "the answer is a array",
		`secret`:     "not the JSON asked for",
	} {
		if _, err := readAnswer(text); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", text, err)
		}
	}
}
