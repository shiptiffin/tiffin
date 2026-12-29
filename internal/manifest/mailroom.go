package manifest

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/letter"
)

// Mailroom keeps the people who gave the project's site their address and
// sends the emails they can say no to. What a person must get (sign-in links,
// receipts) goes through email instead.
type Mailroom struct {
	// Name, Icon and Color are how the emails look. Default: what payments
	// says, then the project's title.
	Name  string `json:"name,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
	// Address is the postal address at the end of every email. Default: the box's.
	Address string `json:"address,omitempty"`
	// Write is the path on the site that writes the emails without words of
	// their own here.
	Write string `json:"write,omitempty"`
	// Topics are what people sign up for, keyed by the name in the form.
	Topics map[string]MailTopic `json:"topics,omitempty"`
	// Emails go out by themselves, keyed by the name used in the code.
	Emails map[string]MailEmail `json:"emails,omitempty"`
}

// MailTopic is something people sign up for.
type MailTopic struct {
	// Name is what people see, in "Get Study tips from The Shop".
	Name string `json:"name"`
	// About is a line that says what they will get and how often.
	About string `json:"about,omitempty"`
	// Asks are the form's other fields and their kind: text, date or number.
	Asks map[string]string `json:"asks,omitempty"`
}

// MailEmail is one email and when it goes out. It has one start: Joins, Buys,
// Abandons, Ends, Date or App.
type MailEmail struct {
	// Joins a topic.
	Joins string `json:"joins,omitempty"`
	// Buys an offer of payments ("any": whichever).
	Buys string `json:"buys,omitempty"`
	// Abandons an offer's checkout, having asked to be reminded.
	Abandons string `json:"abandons,omitempty"`
	// Ends: what an offer opened closes.
	Ends string `json:"ends,omitempty"`
	// Date a person gave: the name of a topic's field.
	Date string `json:"date,omitempty"`
	// App: only when the site's code schedules it.
	App bool `json:"app,omitempty"`
	// After the start: "30 minutes", "2 days". Default: at once.
	After string `json:"after,omitempty"`
	// Before a date or an end: "7 days".
	Before string `json:"before,omitempty"`
	// Unless they have bought this offer, or something that gives it.
	Unless string `json:"unless,omitempty"`
	// Subject, Preview (the line after it in an inbox) and Words. Without
	// words the site's write path writes the email.
	Subject string `json:"subject,omitempty"`
	Preview string `json:"preview,omitempty"`
	Words   string `json:"words,omitempty"`
}

// AnyOffer stands for every offer in MailEmail.Buys.
const AnyOffer = "any"

// Start is what sets an email off, and of what.
func (e MailEmail) Start() (kind, of string) {
	switch {
	case e.Joins != "":
		return "joins", e.Joins
	case e.Buys != "":
		return "buys", e.Buys
	case e.Abandons != "":
		return "abandons", e.Abandons
	case e.Ends != "":
		return "ends", e.Ends
	case e.Date != "":
		return "date", e.Date
	}
	return "app", ""
}

// Wait is a time between a start and an email.
type Wait struct {
	N    int
	Unit string // minute, hour, day, week, month
}

var waitRe = regexp.MustCompile(`^(\d{1,3}) (minute|hour|day|week|month)s?$`)

// ParseWait reads "30 minutes", "2 days", "1 month"; "" is none.
func ParseWait(s string) (Wait, error) {
	if s = strings.TrimSpace(s); s == "" {
		return Wait{}, nil
	}
	m := waitRe.FindStringSubmatch(s)
	if m == nil {
		return Wait{}, errors.New(`write it as "30 minutes", "3 hours", "2 days", "1 week" or "1 month"`)
	}
	n, _ := strconv.Atoi(m[1])
	if n == 0 {
		return Wait{}, errors.New("leave it out for none")
	}
	w := Wait{n, m[2]}
	if w.From(time.Unix(0, 0)).Sub(time.Unix(0, 0)) > 366*24*time.Hour {
		return Wait{}, errors.New("at most a year")
	}
	return w, nil
}

// From is t and the wait.
func (w Wait) From(t time.Time) time.Time { return w.add(t, 1) }

// Until is the wait before t.
func (w Wait) Until(t time.Time) time.Time { return w.add(t, -1) }

func (w Wait) add(t time.Time, sign int) time.Time {
	switch w.Unit {
	case "minute":
		return t.Add(time.Duration(sign*w.N) * time.Minute)
	case "hour":
		return t.Add(time.Duration(sign*w.N) * time.Hour)
	case "week":
		return t.AddDate(0, 0, sign*7*w.N)
	case "month":
		return t.AddDate(0, 0, sign*30*w.N)
	}
	return t.AddDate(0, 0, sign*w.N)
}

var (
	factRe = regexp.MustCompile(`^[a-z][A-Za-z0-9]{0,39}$`)
	// reservedTopics are the paths beside /_tiffin/mail/<topic>.
	reservedTopics = []string{"confirm", "stop"}
	// reservedFacts are fields of every form, or filled in by the box.
	reservedFacts = []string{"name", "email", "back", "website", "site", "offer", "until", "k"}
	factKinds     = []string{"text", "date", "number"}
)

func normalizeMailroom(r *Mailroom) {
	r.Name, r.Address = strings.TrimSpace(r.Name), strings.TrimSpace(r.Address)
	for k, t := range r.Topics {
		t.Name, t.About = strings.TrimSpace(t.Name), strings.TrimSpace(t.About)
		r.Topics[k] = t
	}
	for k, e := range r.Emails {
		e.After, e.Before = strings.TrimSpace(e.After), strings.TrimSpace(e.Before)
		e.Subject, e.Preview = strings.TrimSpace(e.Subject), strings.TrimSpace(e.Preview)
		e.Words = strings.TrimSpace(dedent(e.Words))
		r.Emails[k] = e
	}
}

// dedent takes off the indentation a template string has in a config file.
func dedent(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.Join(lines, "\n")
}

// TopicOf is the topic an email belongs to: the one it is about, or the one
// whose form asks for its date. "" for buyers' and the app's own.
func (r *Mailroom) TopicOf(e MailEmail) string {
	if e.Joins != "" {
		return e.Joins
	}
	if e.Date != "" {
		for _, k := range sortedKeys(r.Topics) {
			if r.Topics[k].Asks[e.Date] == "date" {
				return k
			}
		}
	}
	return ""
}

func mailroomErrors(r *Mailroom, pay *Payments) (errs []FieldError) {
	const base = "/services/mailroom"
	bad := func(path, format string, a ...any) {
		errs = append(errs, FieldError{Path: base + path, Message: fmt.Sprintf(format, a...)})
	}
	path := func(at, v, example string) {
		if v != "" && (!strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//")) {
			bad(at, "a path on the site, such as %q", example)
		}
	}
	if r.Color != "" && !colorRe.MatchString(r.Color) {
		bad("/color", `a color such as "#174ecb"`)
	}
	path("/icon", r.Icon, "/icon.png")
	path("/write", r.Write, "/api/mail")
	dates := map[string][]string{}
	for _, key := range sortedKeys(r.Topics) {
		t, at := r.Topics[key], "/topics/"+escapePointer(key)
		if !offerRe.MatchString(key) {
			bad(at, "name it with lower-case letters, digits and dashes")
		} else if slices.Contains(reservedTopics, key) {
			bad(at, "%q is a path of the box's own under /_tiffin/mail; pick another name", key)
		}
		if t.Name == "" {
			bad(at+"/name", `say what people get, e.g. "Study tips"`)
		}
		for _, f := range sortedKeys(t.Asks) {
			switch {
			case !factRe.MatchString(f):
				bad(at+"/asks/"+escapePointer(f), "name a field like a variable: examDate")
			case slices.Contains(reservedFacts, f):
				bad(at+"/asks/"+f, "%q is a field of every form already; pick another name", f)
			case !slices.Contains(factKinds, t.Asks[f]):
				bad(at+"/asks/"+f, "text, date or number")
			case t.Asks[f] == "date":
				dates[f] = append(dates[f], key)
			}
		}
	}
	offers, given := []string{}, map[string]bool{}
	if pay != nil {
		for k, o := range pay.Offers {
			offers, given[k] = append(offers, k), true
			for _, g := range o.Gives {
				given[g] = true
			}
		}
	}
	offer := func(at, v string) {
		if !slices.Contains(offers, v) {
			bad(at, "%q is not one of services.payments.offers", v)
		}
	}
	left := map[string]bool{} // offers with an email about an unfinished checkout
	for _, key := range sortedKeys(r.Emails) {
		e, at := r.Emails[key], "/emails/"+escapePointer(key)
		if !offerRe.MatchString(key) {
			bad(at, "name it with lower-case letters, digits and dashes")
		}
		starts := 0
		for _, on := range []bool{e.Joins != "", e.Buys != "", e.Abandons != "", e.Ends != "", e.Date != "", e.App} {
			if on {
				starts++
			}
		}
		if starts != 1 {
			bad(at, "say when it goes out with one of: joins (a topic), buys, abandons or ends (an offer), date (a field), or app: true")
			continue
		}
		known := map[string]bool{"name": true, "email": true, "site": true}
		kind, of := e.Start()
		switch kind {
		case "joins":
			if _, ok := r.Topics[of]; !ok {
				bad(at+"/joins", "%q is not one of the topics", of)
			}
		case "buys":
			if of != AnyOffer {
				offer(at+"/buys", of)
			} else if len(offers) == 0 {
				bad(at+"/buys", "the project sells nothing: add services.payments")
			}
			known["offer"], known["until"] = true, true
		case "abandons":
			offer(at+"/abandons", of)
			if o := (Offer{}); pay != nil {
				if o = pay.Offers[of]; o.Server || o.Price == PriceAny {
					bad(at+"/abandons", "only an offer the plain form sells can be offered again by email")
				}
			}
			if left[of] {
				bad(at+"/abandons", "another email is about %q already: whoever leaves a checkout is reminded once", of)
			}
			left[of] = true
			known["offer"] = true
		case "ends":
			offer(at+"/ends", of)
			known["offer"], known["until"] = true, true
		case "date":
			if len(dates[of]) == 0 {
				bad(at+"/date", `%q is not a date any topic asks for: add asks: { %s: "date" } to one`, of, of)
			} else if len(dates[of]) > 1 {
				bad(at+"/date", "%q is asked by several topics (%s); give each its own name", of, strings.Join(dates[of], ", "))
			}
		}
		if t, ok := r.Topics[r.TopicOf(e)]; ok {
			for f := range t.Asks {
				known[f] = true
			}
		}
		wait := func(at, v string) Wait {
			w, err := ParseWait(v)
			if err != nil {
				bad(at, "%s", err)
			}
			return w
		}
		wait(at+"/after", e.After)
		before := wait(at+"/before", e.Before)
		switch {
		case e.App && (e.After != "" || e.Before != ""):
			bad(at, "the code that schedules it says when; leave after and before out")
		case e.After != "" && e.Before != "":
			bad(at, "after or before, not both")
		case e.Before != "" && kind != "date" && kind != "ends":
			bad(at+"/before", "only a date or an end can be known before it comes; use after")
		case (kind == "date" || kind == "ends") && (before.Unit == "minute" || before.Unit == "hour"):
			bad(at+"/before", "in whole days")
		}
		if e.Unless != "" && !given[e.Unless] {
			bad(at+"/unless", "%q is not an offer, nor what one gives", e.Unless)
		}
		if e.Words == "" {
			if r.Write == "" {
				bad(at, "say what it says (subject and words), or set mailroom.write to the path on your site that writes it")
			}
			if e.Subject != "" || e.Preview != "" {
				bad(at, "a subject without words: add words, or let the site write all of it")
			}
			continue
		}
		if e.Subject == "" {
			bad(at+"/subject", "the words need a subject")
		}
		if err := letter.Check(e.Words); err != nil {
			bad(at+"/words", "%s", err)
		}
		if !e.App { // what the app hands over is only known then
			names := letter.Names(e.Subject, e.Preview, e.Words)
			for _, n := range sortedKeys(names) {
				if !known[n] {
					bad(at+"/words", "nothing is known as {%s}; there is {%s}", n, strings.Join(sortedKeys(known), "}, {"))
				}
			}
		}
	}
	return errs
}

func mailroomNode(r *Mailroom) *node {
	n := obj()
	set := func(n *node, key, v string) {
		if v != "" {
			n.set(key, str(v))
		}
	}
	set(n, "name", r.Name)
	set(n, "icon", r.Icon)
	set(n, "color", r.Color)
	set(n, "address", r.Address)
	set(n, "write", r.Write)
	if len(r.Topics) > 0 {
		topics := obj()
		for _, key := range sortedKeys(r.Topics) {
			t, q := r.Topics[key], obj()
			set(q, "name", t.Name)
			set(q, "about", t.About)
			if len(t.Asks) > 0 {
				asks := obj()
				for _, f := range sortedKeys(t.Asks) {
					asks.set(f, str(t.Asks[f]))
				}
				q.set("asks", asks)
			}
			topics.set(key, q)
		}
		n.set("topics", topics)
	}
	if len(r.Emails) > 0 {
		emails := obj()
		for _, key := range sortedKeys(r.Emails) {
			e, q := r.Emails[key], obj()
			set(q, "joins", e.Joins)
			set(q, "buys", e.Buys)
			set(q, "abandons", e.Abandons)
			set(q, "ends", e.Ends)
			set(q, "date", e.Date)
			if e.App {
				q.set("app", boolean(true))
			}
			set(q, "after", e.After)
			set(q, "before", e.Before)
			set(q, "unless", e.Unless)
			set(q, "subject", e.Subject)
			set(q, "preview", e.Preview)
			set(q, "words", e.Words)
			emails.set(key, q)
		}
		n.set("emails", emails)
	}
	return n
}
