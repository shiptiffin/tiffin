package manifest

import (
	"strings"
	"testing"
	"time"
)

func TestMailroom(t *testing.T) {
	const pay = `"payments":{"offers":{"pack":{"price":"29 USD"},"quote":{"price":"any"},"all":{"price":"39 USD","gives":["pack","book"]}}}`
	parse := func(in string) (*Manifest, error) {
		return Parse([]byte(`{"project":"shop","apps":{"web":{}},"services":{` + pay + `,"mailroom":` + in + `}}`))
	}
	topic := `"topics":{"tips":{"name":"Study tips","asks":{"examDate":"date","grade":"text"}}}`
	m, err := parse(`{` + topic + `,"write":"/api/mail","emails":{
		"welcome":{"joins":"tips","subject":"Hi","words":"\n      Hi {name|there}\n\n      [Go](/x)\n    "},
		"near":{"date":"examDate","before":"7 days","subject":"Soon: {examDate}","words":"{grade}"},
		"late":{"abandons":"pack","after":"1 day"},"end":{"ends":"pack","before":"3 days"},"help":{"buys":"any","after":"2 days","unless":"book"},"own":{"app":true,"subject":"x","words":"{room}"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	r := m.Services.Mailroom
	if w := r.Emails["welcome"].Words; w != "Hi {name|there}\n\n[Go](/x)" {
		t.Errorf("words %q", w)
	}
	if r.TopicOf(r.Emails["near"]) != "tips" || r.TopicOf(r.Emails["help"]) != "" {
		t.Error("topics of emails")
	}
	for in, want := range map[string]string{
		`"emails":{"a":{"subject":"x","words":"y"}}`:                                                                                      "say when it goes out",
		`"emails":{"a":{"joins":"tips","buys":"pack","subject":"x","words":"y"}}`:                                                         "say when it goes out",
		`"emails":{"a":{"joins":"news","subject":"x","words":"y"}}`:                                                                       "not one of the topics",
		`"emails":{"a":{"joins":"tips"}}`:                                                                                                 "mailroom.write",
		`"emails":{"a":{"joins":"tips","words":"y"}}`:                                                                                     "need a subject",
		`"emails":{"a":{"joins":"tips","subject":"x","words":"{color}"}}`:                                                                 "nothing is known as {color}",
		`"emails":{"a":{"joins":"tips","before":"1 day","subject":"x","words":"y"}}`:                                                      "use after",
		`"emails":{"a":{"joins":"tips","after":"soon","subject":"x","words":"y"}}`:                                                        "30 minutes",
		`"emails":{"a":{"date":"grade","subject":"x","words":"y"}}`:                                                                       "not a date any topic asks for",
		`"emails":{"a":{"buys":"hat","subject":"x","words":"y"}}`:                                                                         "services.payments.offers",
		`"emails":{"a":{"abandons":"quote","subject":"x","words":"y"}}`:                                                                   "only an offer the plain form sells",
		`"emails":{"a":{"abandons":"pack","subject":"x","words":"y"},"b":{"abandons":"pack","after":"3 days","subject":"x","words":"y"}}`: "is reminded once",
		`"emails":{"a":{"joins":"tips","unless":"hat","subject":"x","words":"y"}}`:                                                        "nor what one gives",
		`"emails":{"a":{"joins":"tips","subject":"x","words":"[Go](javascript:alert1)"}}`:                                                 "is not a link",
		`"emails":{"a":{"app":true,"after":"1 day","subject":"x","words":"y"}}`:                                                           "says when",
	} {
		if _, err := parse(`{` + topic + `,` + in + `}`); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\n got %v\nwant %s", in, err, want)
		}
	}
	for in, want := range map[string]string{`"stop":{"name":"x"}`: "box's own", `"a":{"name":"x","asks":{"email":"text"}}`: "every form", `"a":{"name":"x","asks":{"b":"json"}}`: ""} {
		if _, err := parse(`{"topics":{` + in + `}}`); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", in, err)
		}
	}
	at := time.Date(2027, 1, 20, 15, 0, 0, 0, time.UTC)
	if w, _ := ParseWait("1 week"); w.Until(at).Format("01-02 15") != "01-13 15" || w.From(at).Format("01-02 15") != "01-27 15" {
		t.Error("waits")
	}
}
