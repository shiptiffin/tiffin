package letter

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const words = `# Your exam is in 7 days

Hi {name|there}, you asked us to remind you.
It is on **{examDate}**.

> Best score so far: {score|not yet}

This week:
- one full test, on time
- the [formula sheet](/formulas?grade={grade})
- sleep

[Open your plan](/plan)

---

Questions? Write to mailto:x or see https://shop.test/help.`

func TestRender(t *testing.T) {
	l := Letter{Brand: Brand{Name: "The <Shop>", Icon: "https://shop.test/icon.png", Color: "#174ecb", Home: "https://shop.test"}, Words: words,
		Values: map[string]string{"name": "Ada [x](https://evil.test) <b>", "examDate": "January 20", "grade": "3 & up"}, Foot: []string{"Sent because you asked. [Unsubscribe](/_tiffin/mail/stop?k=1)"}}
	h, text, err := l.Render()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"The &lt;Shop&gt;", "Hi Ada [x](https://evil.test) &lt;b&gt;, you asked", "<strong>January 20</strong>", "not yet", `href="https://shop.test/formulas?grade=3+%26+up"`,
		`bgcolor="#174ecb"`, ">Open your plan</a></td>", "Unsubscribe</a>", `<a href="https://shop.test/help"`} {
		if !strings.Contains(h, want) {
			t.Errorf("the HTML lacks %s", want)
		}
	}
	if strings.Contains(h, `href="https://evil.test"`) {
		t.Error("what a person typed became a link")
	}
	for _, want := range []string{"Your exam is in 7 days\n\nHi Ada", "- one full test, on time\n- the formula sheet (https://shop.test/formulas", "Open your plan:\nhttps://shop.test/plan", "--\nSent because you asked. Unsubscribe (https://shop.test/_tiffin/mail/stop?k=1)"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text lacks %q in\n%s", want, text)
		}
	}
	if len(h) > 20_000 {
		t.Errorf("%d bytes for a short letter", len(h))
	}
	if to := os.Getenv("LETTER_OUT"); to != "" {
		_ = os.WriteFile(to, []byte(h), 0o600)
	}
}

func TestMissing(t *testing.T) {
	_, _, err := Letter{Words: "On {examDate}, {name|you} and {city}."}.Render()
	var m *MissingError
	if !errors.As(err, &m) || strings.Join(m.Names, ",") != "city,examDate" {
		t.Fatalf("got %v", err)
	}
	if s, err := Fill("Hi {name|there},\n you", nil); err != nil || s != "Hi there, you" {
		t.Fatalf("%q %v", s, err)
	}
	n := Names("{a|x} {b}", "{a} {c|}")
	if n["a"] || n["b"] || !n["c"] || len(n) != 3 {
		t.Fatalf("%v", n)
	}
}

func TestCheck(t *testing.T) {
	for w, ok := range map[string]bool{"": false, "Hi {name}": true, "[Go](javascript:alert)": false, "[Go](//evil.test)": false, "[Go](/a?b={c})": true, "[Mail us](mailto:a@b.test)": true, "![x](data:abc)": false} {
		if err := Check(w); (err == nil) != ok {
			t.Errorf("%q: %v", w, err)
		}
	}
}

func TestAppend(t *testing.T) {
	h, text := Append("<html><body><p>Hi</p></BODY></html>", "Hi", []string{"[Unsubscribe](https://a.test/x)"}, "https://a.test")
	if !strings.HasSuffix(h, "</table></BODY></html>") || !strings.Contains(h, "https://a.test/x") || text != "Hi\n\n--\nUnsubscribe (https://a.test/x)\n" {
		t.Fatalf("%s\n%q", h, text)
	}
}
