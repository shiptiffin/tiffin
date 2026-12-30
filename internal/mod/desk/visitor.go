package desk

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/llm"
	"github.com/shiptiffin/tiffin/internal/mod/analytics/enrich"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// What one visitor and one project may ask. The box's daily spending cap
// (Limits) holds over all of them.
const (
	visitorPerMinute = 6
	visitorPerDay    = 40
	projectPerDay    = 400
	maxQuestion      = 1000 // characters
	maxTurns         = 30   // in one conversation
	sentTurns        = 12   // of them, sent along as context
)

//go:embed desk.js
var widgetJS []byte

// limiter counts per visitor address in memory: nothing about who asked is
// written down. It starts over every UTC day.
type limiter struct {
	mu     sync.Mutex
	day    string
	minute int64
	perDay map[string]int
	perMin map[string]int
}

func (l *limiter) reset() {
	l.day, l.minute = today(), time.Now().Unix()/60
	l.perDay, l.perMin = map[string]int{}, map[string]int{}
}

func (l *limiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.day != today() {
		l.reset()
	}
	if m := time.Now().Unix() / 60; m != l.minute {
		l.minute, l.perMin = m, map[string]int{}
	}
	if l.perMin[ip] >= visitorPerMinute || l.perDay[ip] >= visitorPerDay {
		return false
	}
	l.perMin[ip]++
	l.perDay[ip]++
	return true
}

func (m *Module) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(scriptPath, m.script)
	mux.HandleFunc(facePath, m.face)
	mux.HandleFunc(basePath+"/pass", m.visitorPass)
	mux.HandleFunc(basePath+"/chat", m.visitorChat)
	mux.HandleFunc(basePath+"/contact", m.visitorContact)
	return mux
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type widgetConfig struct {
	Name        string   `json:"name"`
	Tagline     string   `json:"tagline"`
	Greeting    string   `json:"greeting"`
	Face        string   `json:"face,omitempty"`
	Suggestions []string `json:"suggestions,omitempty"`
	Bubble      string   `json:"bubble,omitempty"`
	BubbleTest  bool     `json:"bubbleTest,omitempty"`
	Color       string   `json:"color,omitempty"`
	Side        string   `json:"side,omitempty"`
	Hide        []string `json:"hide,omitempty"`
	Only        []string `json:"only,omitempty"`
}

// script is the chat button, with the settings of the site asking for it.
func (m *Module) script(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	site, ok := m.sites.Lookup(r.Context(), r.Host, "/")
	var s Settings
	if ok {
		s, _ = m.settings(r.Context(), site.Project)
	}
	if !s.Enabled {
		w.Header().Set("Cache-Control", "public, max-age=60")
		return
	}
	s = m.filled(r.Context(), site.Project, s)
	cfg, _ := json.Marshal(widgetConfig{s.Name, s.Tagline, s.Greeting, s.faceURL(), s.Suggestions, s.Bubble, s.BubbleTest, s.Color, s.Side, s.Hide, s.Only})
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = io.WriteString(w, "window.__tiffinDesk="+string(cfg)+";\n")
	_, _ = w.Write(widgetJS)
}

// filled gives the settings their defaults.
func (m *Module) filled(ctx context.Context, project string, s Settings) Settings {
	if s.Site == "" {
		if k, err := m.store.knowledge(ctx, project); err == nil && k.Title != "" {
			// "Crisp Hours: time tracking for teams" is Crisp Hours.
			s.Site = strings.TrimSpace(strings.FieldsFunc(strings.NewReplacer(" - ", "|", " – ", "|", " — ", "|", ": ", "|", " · ", "|").Replace(k.Title), func(r rune) bool { return r == '|' })[0])
		}
		if s.Site == "" {
			s.Site = m.mainHost(ctx, project)
		}
	}
	if s.Name == "" {
		s.Name = s.Site + " help"
	}
	if s.Tagline == "" {
		s.Tagline = "Your AI assistant"
	}
	if s.Greeting == "" {
		s.Greeting = "Hi there, thanks for stopping by " + s.Site + "! What can I help you with?"
	}
	return s
}

type visitorMessage struct {
	Chat  string `json:"chat"`
	Page  string `json:"page"`
	Text  string `json:"text"`
	Email string `json:"email"`
	Proof string `json:"proof"`
}

// visitor checks a request from a page: which project it is for, that it
// came from that project's own page, and that the visitor isn't over limit.
func (m *Module) visitor(w http.ResponseWriter, r *http.Request) (c *Chat, in visitorMessage, ok bool) {
	if r.Method != http.MethodPost {
		reply(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	o, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || !strings.EqualFold(o.Host, r.Host) {
		reply(w, http.StatusForbidden, map[string]string{"error": "ask from the site's own page"})
		return
	}
	site, found := m.sites.Lookup(r.Context(), r.Host, "/")
	if found {
		s, err := m.settings(r.Context(), site.Project)
		found = err == nil && s.Enabled
	}
	if !found {
		reply(w, http.StatusNotFound, map[string]string{"error": "no front desk here"})
		return
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "the body must be JSON"})
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if utf8.RuneCountInString(in.Text) > maxQuestion {
		reply(w, http.StatusBadRequest, map[string]string{"error": "That's a little long for me. Could you keep it under 1,000 characters?"})
		return
	}
	if !strings.HasPrefix(in.Page, "/") || len(in.Page) > 300 {
		in.Page = "/"
	}
	in.Page, _, _ = strings.Cut(in.Page, "?")
	in.Page = enrich.RedactPath(in.Page)
	// 428 has the chat work out a new proof and send the message once more.
	if !m.proofs.ok(r.Host, in.Proof) {
		reply(w, http.StatusPreconditionRequired, map[string]string{"error": "Sorry, that didn't go through. Please reload the page and try again."})
		return
	}
	if !m.limit.allow(clientIP(r)) {
		reply(w, http.StatusTooManyRequests, map[string]string{"error": "You've sent quite a few messages in a short time. Please try again in a little while."})
		return
	}
	if in.Chat != "" {
		if c, err = m.store.chat(r.Context(), site.Project, in.Chat); err != nil {
			m.failed(r.Context(), site.Project, "store", err)
			reply(w, http.StatusInternalServerError, map[string]string{"error": "Sorry, something went wrong on our side. Please try again."})
			return
		}
	}
	if c == nil {
		id := make([]byte, 16)
		_, _ = rand.Read(id)
		c = &Chat{ID: hex.EncodeToString(id), Project: site.Project, App: site.App, Host: strings.ToLower(r.Host), Page: in.Page}
		if v := m.p.Visits(); v != nil && !optedOut(r) {
			c.Visit = v.CurrentVisit(r.Context(), site.Project, clientIP(r), r.UserAgent())
		}
	}
	return c, in, true
}

type visitorReply struct {
	Chat  string `json:"chat"`
	Reply string `json:"reply"`
	// Offer: show the form to leave an email address.
	Offer bool `json:"offer"`
}

const cantAnswer = "Sorry, I can't answer that right now. Leave your email address below and we'll get back to you."

func (m *Module) visitorChat(w http.ResponseWriter, r *http.Request) {
	c, in, ok := m.visitor(w, r)
	if !ok {
		return
	}
	if in.Text == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "Type a question first."})
		return
	}
	// The answer is kept even when the visitor leaves before it is written.
	ctx := context.WithoutCancel(r.Context())
	msg := m.respond(ctx, c, in.Page, in.Text)
	if err := m.store.add(ctx, c, msg); err != nil {
		m.failed(ctx, c.Project, "store", err)
	}
	m.note(ctx, r, c, in.Page, msg.Topic)
	reply(w, http.StatusOK, visitorReply{c.ID, msg.Reply, msg.wantsPerson()})
}

// optedOut: the visitor's browser, or they themself, asked not to be tracked.
func optedOut(r *http.Request) bool {
	c, err := r.Cookie(edge.ConsentCookie)
	return r.Header.Get("Sec-GPC") == "1" || r.Header.Get("DNT") == "1" || err == nil && c.Value == "no"
}

// note puts the question in the visit it was asked in, so a journey shows
// what led to it and what came of the answer. What was asked stays in the
// conversation: the visit has only what it was about.
func (m *Module) note(ctx context.Context, r *http.Request, c *Chat, page, topic string) {
	v := m.p.Visits()
	if v == nil || optedOut(r) {
		return
	}
	v.NoteVisit(ctx, platform.VisitNote{Project: c.Project, App: c.App, URL: "https://" + c.Host + page, IP: clientIP(r), UA: r.UserAgent(),
		Event: "$ask", Props: map[string]any{"text": topic, "chat": c.ID}})
}

// respond answers a message, within the limits.
func (m *Module) respond(ctx context.Context, c *Chat, page, text string) Message {
	msg := Message{At: time.Now().UTC(), Page: page, Question: text, Reply: cantAnswer, Kind: "other", Topic: "not answered"}
	if len(c.Messages) >= maxTurns {
		msg.Reply = "Thanks for all your questions! This chat is full now, but we'd love to keep helping. Leave your email address below and we'll pick it up from there."
		return msg
	}
	if s := smallTalk(text); s != "" {
		msg.Reply, msg.Answered, msg.Topic = s, true, "greeting"
		return msg
	}
	all, err := m.store.spent(ctx, "", today())
	if err == nil {
		var own usage
		own, err = m.store.spent(ctx, c.Project, today())
		daily := m.limits(ctx).DailyDollars
		if err == nil && all.Dollars < daily && own.Dollars >= share(daily, m.desks(ctx)) {
			m.failed(ctx, c.Project, "limit", errors.New("this site has used its share of today's limit for the front desks: its visitors can only leave a message until midnight UTC (tiffin desk status shows the spending)"))
			return msg
		}
		if own.Calls >= projectPerDay || all.Dollars >= daily {
			m.failed(ctx, c.Project, "limit", errors.New("today's limit for the front desk is reached: visitors can only leave a message until midnight UTC (tiffin desk status shows the spending)"))
			return msg
		}
	}
	if err != nil {
		m.failed(ctx, c.Project, "store", err)
		return msg
	}
	s, err := m.settings(ctx, c.Project)
	if err != nil {
		m.failed(ctx, c.Project, "store", err)
		return msg
	}
	md := s.model()
	keys, err := m.keys(ctx)
	if err != nil || keys[md.Provider] == "" {
		pv, _ := llm.ProviderOf(md.Provider)
		m.failed(ctx, c.Project, "key", errors.New("no "+pv.Company+" API key is set for "+md.Name+" (tiffin desk key)"))
		return msg
	}
	k, err := m.store.knowledge(ctx, c.Project)
	if err != nil {
		m.failed(ctx, c.Project, "store", err)
		return msg
	}
	s = m.filled(ctx, c.Project, s)
	history := []Message{}
	for _, h := range c.Messages {
		if h.Reply != "" && h.Question != "" {
			history = append(history, h)
		}
	}
	history = history[max(0, len(history)-sentTurns):]
	a, err := m.ask(ctx, keys[md.Provider], question{model: md, site: s.Site, host: m.mainHost(ctx, c.Project), name: s.Name, notes: s.Notes, knowledge: k.body, history: history, page: page, text: text})
	if a.micros > 0 {
		if err := m.store.spend(ctx, c.Project, a.micros); err != nil {
			m.failed(ctx, c.Project, "store", err)
		}
	}
	switch {
	case errors.Is(err, llm.ErrDeclined):
		msg.Reply = "Sorry, I can't help with that one here. If it's about " + s.Site + ", leave your email address below and we'll get back to you."
		return msg
	case errors.Is(err, llm.ErrUnusable):
		// Its own problem, which a good answer to the next visitor doesn't close.
		m.failed(ctx, c.Project, "unusable", err)
		return msg
	case err != nil:
		m.failed(ctx, c.Project, "model", err)
		return msg
	}
	m.p.Solved(ctx, problem(c.Project, "model", "", ""))
	msg.Reply, msg.Answered, msg.Kind, msg.Topic = realPaths(strings.TrimSpace(a.Reply), s.Notes+"\n"+k.body), a.Answered, a.Kind, clip(strings.TrimSpace(a.Topic), 80)
	if msg.Kind == "problem" && !c.Test {
		pr := problem(c.Project, "visitor/"+strings.ToLower(msg.Topic), "A visitor reports a problem: "+msg.Topic, "Read it in their words: tiffin desk chat "+c.ID)
		pr.App, pr.Where, pr.Level = c.App, page, "warning"
		m.p.Report(ctx, pr)
	}
	return msg
}

// Greetings and thanks need no model. Only a message that is nothing else: "What
// is free?" is as short, and a "yes" or "ok" may answer the assistant's question.
var (
	hello  = regexp.MustCompile(`(?i)^(hi+|hey+|hello+|hiya|yo|howdy|greetings|good (morning|afternoon|evening|day))( (there|all|everyone|team))?[\s!.,?]*$`)
	thanks = regexp.MustCompile(`(?i)^(thanks|thank you|thankyou|thx|ty|cheers)( (so much|very much|a lot|again))?[\s!.,]*$`)
)

// smallTalk is the reply to a greeting or a thank you, "" for anything else.
func smallTalk(text string) string {
	switch {
	case hello.MatchString(text):
		return "Hey! What can I help you with?"
	case thanks.MatchString(text):
		return "You're very welcome! I'm here if anything else comes up."
	}
	return ""
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// failed files what keeps the front desk from answering, so it is never
// only the visitor who knows.
func (m *Module) failed(ctx context.Context, project, group string, err error) {
	m.p.Log.Warn("front desk", "project", project, "what", group, "err", err)
	m.p.Report(ctx, problem(project, group, "The front desk can't answer visitors", err.Error()))
}

// visitorContact takes an email address to reply to and tells the owner.
func (m *Module) visitorContact(w http.ResponseWriter, r *http.Request) {
	c, in, ok := m.visitor(w, r)
	if !ok {
		return
	}
	a, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	if err != nil || len(a.Address) > 254 || !strings.Contains(a.Address[strings.LastIndexByte(a.Address, '@'):], ".") {
		reply(w, http.StatusBadRequest, map[string]string{"error": "That email address doesn't look quite right. Could you check it?"})
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if in.Text != "" || len(c.Messages) == 0 {
		msg := Message{At: time.Now().UTC(), Page: in.Page, Question: in.Text, Kind: "other", Topic: "left a message"}
		if err := m.store.add(ctx, c, msg); err != nil {
			m.failed(ctx, c.Project, "store", err)
			reply(w, http.StatusInternalServerError, map[string]string{"error": "Sorry, something went wrong on our side. Please try again."})
			return
		}
		c.Messages = append(c.Messages, msg)
		m.note(ctx, r, c, in.Page, msg.Topic)
	}
	if err := m.store.setEmail(ctx, c, a.Address); err != nil {
		m.failed(ctx, c.Project, "store", err)
		reply(w, http.StatusInternalServerError, map[string]string{"error": "Sorry, something went wrong on our side. Please try again."})
		return
	}
	last := c.Messages[len(c.Messages)-1].Question
	go m.p.Notify(ctx, c.Project, "A visitor on "+c.Host+" wants a reply at "+a.Address+". They wrote: \""+clip(last, 400)+"\" Answer them at "+m.p.PublicURL+"/front-desk?chat="+c.ID)
	reply(w, http.StatusOK, visitorReply{Chat: c.ID, Reply: "Thank you! We have your message, and we'll reply to you at " + a.Address + "."})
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
