package manifest

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParsePrice(t *testing.T) {
	for in, want := range map[string]Price{
		"29 USD":             {Amount: 2900, Currency: "usd"},
		"19.50 eur":          {Amount: 1950, Currency: "eur"},
		"500 JPY":            {Amount: 500, Currency: "jpy"},
		"19 USD / month":     {Amount: 1900, Currency: "usd", Every: "month", Count: 1},
		"49 USD/3 months":    {Amount: 4900, Currency: "usd", Every: "month", Count: 3},
		"any":                {Any: true},
		"price_1Un5nhBbj7zj": {Stripe: "price_1Un5nhBbj7zj"},
	} {
		if got, err := ParsePrice(in); err != nil || got != want {
			t.Errorf("%q: %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "29", "0 USD", "29.5 USD", "1.50 JPY", "-3 USD", "9 USD / fortnight", "9 USD / 9 years", "$29"} {
		if got, err := ParsePrice(in); err == nil {
			t.Errorf("%q was taken: %+v", in, got)
		}
	}
}

func TestSpan(t *testing.T) {
	at := time.Date(2027, 1, 31, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{"90 days": "2027-05-01", "1 month": "2027-02-28", "6 months": "2027-07-31", "1 year": "2028-01-31", "2 weeks": "2027-02-14"} {
		s, err := ParseSpan(in)
		if err != nil || s.After(at).Format(time.DateOnly) != want {
			t.Errorf("%s: %v %v", in, s.After(at), err)
		}
	}
	if _, err := ParseSpan("0 days"); err == nil {
		t.Error("0 days was taken")
	}
}

func TestPayments(t *testing.T) {
	src := `{"project":"shop","apps":{"web":{}},"services":{"payments":{"grace":true,"offers":{"pack":{"price":"29 USD","lasts":"90 days","gives":"pack"},
		"monthly":{"price":"19 USD / month","gives":"pro"},"all":{"price":"39 USD","gives":["b","a","a"]}}}}}`
	m, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	p := m.Services.Payments
	if p.Grace != nil || p.Offers["pack"].Gives != nil || !reflect.DeepEqual(p.Offers["all"].Gives, Names{"a", "b"}) || !reflect.DeepEqual(p.Offers["monthly"].Gives, Names{"pro"}) {
		t.Fatalf("%+v", p)
	}
	for in, says := range map[string]string{
		`{"offers":{}}`:                       "what is for sale",
		`{"offers":{"go":{"price":"1 USD"}}}`: "path of the box's own",
		`{"offers":{"a":{"price":"1 USD / month","lasts":"3 days"}}}`:         "leave lasts out",
		`{"offers":{"a":{"price":"1 USD","trial":"3 days"}}}`:                 "only a price that repeats",
		`{"offers":{"a":{"price":"1 USD"}},"icon":"https://x.example/a.png"}`: "a path on the site",
		`{"offers":{"a":{"price":"1 USD"}},"statement":"123"}`:                "with a letter",
	} {
		_, err := Parse([]byte(`{"project":"shop","apps":{"web":{}},"services":{"payments":` + in + `}}`))
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", in, err)
		}
	}
}
