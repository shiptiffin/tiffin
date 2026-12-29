// Package letter lays out an email from plain words: a site's name and color,
// one column of text, and a button where a link stands alone. The same words
// make the plain-text part, so the two never say different things.
//
// The words are paragraphs with a blank line between them:
//
//	# A heading
//	Text with **bold**, *slanted* and [a link](/path).
//	- a list, or 1. a numbered one
//	> a line set apart: a score, a date
//	![what it shows](/picture.png)
//	[A button](/path)        a link alone in its paragraph
//	---                      a rule
//
// {name} is filled in, and {name|there} says what stands there without one.
// The words are read first and filled in after, so what a person typed can't
// become a link or a button.
package letter

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Brand is how the site looks.
type Brand struct {
	Name  string
	Icon  string // a square picture's full address
	Color string // #rrggbb, of buttons and links
	Home  string // https://shop.example: where the logo and /paths go
}

// Letter is an email to lay out.
type Letter struct {
	Brand  Brand
	Words  string
	Values map[string]string
	// Preview is what an inbox shows after the subject. Default: the first paragraph.
	Preview string
	// Foot are small lines under the letter, in words too.
	Foot []string
}

// MissingError: the words name values that aren't there and have no fallback.
type MissingError struct{ Names []string }

func (e *MissingError) Error() string {
	return "nothing to put in {" + strings.Join(e.Names, "}, {") + "}"
}

var (
	valueRe = regexp.MustCompile(`\{([A-Za-z][A-Za-z0-9_.-]{0,39})(?:\|([^{}\n]{0,200}))?\}`)
	soloRe  = regexp.MustCompile(`^\[([^\[\]\n]+)\]\(([^()\s]+)\)$`)
	imageRe = regexp.MustCompile(`^!\[([^\[\]\n]*)\]\(([^()\s]+)\)$`)
	itemRe  = regexp.MustCompile(`^(?:[-*] |(\d{1,3})[.)] )(.*)$`)
	spanRe  = regexp.MustCompile(`\*\*([^*\n]+)\*\*|\*([^*\s][^*\n]*)\*|\[([^\[\]\n]+)\]\(([^()\s]+)\)|https?://[^\s<>()"']+[^\s<>()"'.,;:!?]`)
	colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// Names are the values the words ask for, and whether each has a fallback.
func Names(words ...string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words {
		for _, m := range valueRe.FindAllStringSubmatchIndex(w, -1) {
			name := w[m[2]:m[3]]
			had, seen := out[name]
			out[name] = m[4] >= 0 && (had || !seen)
		}
	}
	return out
}

// Fill puts the values in one line of plain text, such as a subject.
func Fill(s string, values map[string]string) (string, error) {
	f := &filler{values: values}
	out := f.plain(s)
	return strings.Join(strings.Fields(out), " "), f.err()
}

type filler struct {
	values  map[string]string
	missing []string
}

func (f *filler) err() error {
	if len(f.missing) == 0 {
		return nil
	}
	slices.Sort(f.missing)
	return &MissingError{slices.Compact(f.missing)}
}

func (f *filler) with(s string, as func(string) string) string {
	return valueRe.ReplaceAllStringFunc(s, func(t string) string {
		m := valueRe.FindStringSubmatchIndex(t)
		if v := strings.TrimSpace(f.values[t[m[2]:m[3]]]); v != "" {
			return as(v)
		}
		if m[4] < 0 {
			f.missing = append(f.missing, t[m[2]:m[3]])
			return ""
		}
		return as(t[m[4]:m[5]])
	})
}

func (f *filler) plain(s string) string {
	return f.with(s, func(v string) string { return v })
}

// Check reads words without values, for whoever writes them: a link that goes
// nowhere is said here, not in somebody's inbox.
func Check(words string) error {
	if strings.TrimSpace(words) == "" {
		return errors.New("write something")
	}
	r := &render{fill: &filler{values: map[string]string{}}, home: "https://example.com"}
	r.blocks(words)
	return r.bad
}

type render struct {
	fill  *filler
	home  string
	color string
	on    string
	bad   error

	html, text strings.Builder
	first      string // the first paragraph, as text
}

// link is a link's address: a web page, a mailbox, or a path on the site.
func (r *render) link(s string) string {
	s = r.fill.with(s, url.QueryEscape)
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return r.home + s
	}
	u, err := url.Parse(s)
	if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" || err == nil && u.Scheme == "mailto" && strings.Contains(u.Opaque, "@") {
		return s
	}
	if r.bad == nil {
		r.bad = fmt.Errorf("%q is not a link: start it with https://, mailto: or /", s)
	}
	return r.home
}

const font = `-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif`

// spans writes a line's text with its bold, slanted and linked parts.
func (r *render) spans(s string) (h, t string) {
	var hb, tb strings.Builder
	put := func(s string) {
		s = r.fill.plain(s)
		hb.WriteString(html.EscapeString(s))
		tb.WriteString(s)
	}
	a := func(to, label string) string {
		return `<a href="` + html.EscapeString(to) + `" class="l" style="color:` + r.color + `;text-decoration:underline">` + label + `</a>`
	}
	at := 0
	for _, m := range spanRe.FindAllStringSubmatchIndex(s, -1) {
		put(s[at:m[0]])
		at = m[1]
		switch {
		case m[2] >= 0:
			h, t := r.inner(s[m[2]:m[3]])
			hb.WriteString(`<strong>` + h + `</strong>`)
			tb.WriteString(t)
		case m[4] >= 0:
			h, t := r.inner(s[m[4]:m[5]])
			hb.WriteString(`<em>` + h + `</em>`)
			tb.WriteString(t)
		case m[6] >= 0:
			label, to := r.fill.plain(s[m[6]:m[7]]), r.link(s[m[8]:m[9]])
			hb.WriteString(a(to, html.EscapeString(label)))
			tb.WriteString(label + " (" + strings.TrimPrefix(to, "mailto:") + ")")
		default:
			to := r.link(s[m[0]:m[1]])
			hb.WriteString(a(to, html.EscapeString(to)))
			tb.WriteString(to)
		}
	}
	put(s[at:])
	return hb.String(), tb.String()
}

func (r *render) inner(s string) (h, t string) {
	t = r.fill.plain(s)
	return html.EscapeString(t), t
}

func (r *render) lines(ls []string) (h, t string) {
	hs, ts := make([]string, len(ls)), make([]string, len(ls))
	for i, l := range ls {
		hs[i], ts[i] = r.spans(strings.TrimSpace(l))
	}
	return strings.Join(hs, "<br>"), strings.Join(ts, "\n")
}

func (r *render) add(h, t string) {
	r.html.WriteString(h)
	if t != "" {
		if r.text.Len() > 0 {
			r.text.WriteString("\n\n")
		}
		r.text.WriteString(t)
	}
}

func (r *render) blocks(words string) {
	words = strings.ReplaceAll(strings.ReplaceAll(words, "\r\n", "\n"), "\r", "\n")
	var para []string
	flush := func() {
		if len(para) > 0 {
			r.block(para)
		}
		para = nil
	}
	kind := func(l string) string {
		switch {
		case itemRe.MatchString(l):
			return "item"
		case strings.HasPrefix(l, ">"):
			return "quote"
		}
		return ""
	}
	for _, l := range strings.Split(words, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			flush()
			continue
		}
		// A list or a quote right under a line of text is its own block.
		if len(para) > 0 && kind(l) != kind(para[0]) {
			flush()
		}
		para = append(para, l)
	}
	flush()
}

func (r *render) block(ls []string) {
	one := ""
	if len(ls) == 1 {
		one = ls[0]
	}
	switch {
	case one == "---":
		r.add(`<hr class="r" style="border:0;border-top:1px solid #e3e3df;margin:28px 0">`, "---")
		return
	case strings.HasPrefix(one, "# "):
		h, t := r.spans(strings.TrimSpace(one[2:]))
		r.add(`<h1 style="margin:0 0 14px;font-size:24px;line-height:1.25;font-weight:650;letter-spacing:-0.01em">`+h+`</h1>`, t)
		return
	}
	if m := imageRe.FindStringSubmatch(one); m != nil {
		alt, src := r.fill.plain(m[1]), r.link(m[2])
		r.add(`<p style="margin:0 0 20px"><img src="`+html.EscapeString(src)+`" alt="`+html.EscapeString(alt)+`" width="560" style="display:block;width:100%;max-width:560px;height:auto;border:0;border-radius:10px"></p>`, "")
		return
	}
	if m := soloRe.FindStringSubmatch(one); m != nil {
		label, to := r.fill.plain(m[1]), r.link(m[2])
		// The cell carries the color, for Outlook, which draws no padding on a link.
		r.add(`<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:26px 0"><tr><td bgcolor="`+r.color+`" class="b" style="border-radius:10px;background:`+r.color+`"><a href="`+html.EscapeString(to)+
			`" class="bt" style="display:inline-block;padding:13px 22px;font-family:`+font+`;font-size:16px;line-height:20px;font-weight:600;color:`+r.on+`;text-decoration:none;border-radius:10px">`+html.EscapeString(label)+`</a></td></tr></table>`,
			label+":\n"+to)
		return
	}
	if itemRe.MatchString(ls[0]) {
		tag := "ul"
		var hb, tb []string
		for i, l := range ls {
			m := itemRe.FindStringSubmatch(l)
			h, t := r.spans(m[2])
			mark := "- "
			if m[1] != "" {
				if i == 0 {
					tag = "ol"
				}
				mark = m[1] + ". "
			}
			hb = append(hb, `<li style="margin:0 0 8px;padding-left:4px">`+h+`</li>`)
			tb = append(tb, mark+t)
		}
		start := ""
		if m := itemRe.FindStringSubmatch(ls[0]); tag == "ol" && m[1] != "1" {
			start = ` start="` + m[1] + `"`
		}
		r.add(`<`+tag+start+` style="margin:0 0 18px;padding:0 0 0 22px">`+strings.Join(hb, "")+`</`+tag+`>`, strings.Join(tb, "\n"))
		return
	}
	if strings.HasPrefix(ls[0], ">") {
		in := make([]string, len(ls))
		for i, l := range ls {
			in[i] = strings.TrimPrefix(l, ">")
		}
		h, t := r.lines(in)
		r.add(`<table role="presentation" cellpadding="0" cellspacing="0" border="0" width="100%" style="margin:4px 0 22px"><tr><td class="q" bgcolor="#f5f5f2" style="background:#f5f5f2;border-radius:10px;padding:16px 18px">`+h+`</td></tr></table>`, t)
		if r.first == "" {
			r.first = t
		}
		return
	}
	h, t := r.lines(ls)
	r.add(`<p style="margin:0 0 18px">`+h+`</p>`, t)
	if r.first == "" {
		r.first = t
	}
}

// OnColor is the text color that reads best on a color, #rrggbb.
func OnColor(hex string) string {
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err == nil && 299*(n>>16&255)+587*(n>>8&255)+114*(n&255) > 160_000 {
		return "#111111"
	}
	return "#ffffff"
}

// pale: a color too light to be read as a link on white.
func pale(hex string) bool { return OnColor(hex) != "#ffffff" }

// Render lays the letter out. A MissingError names the values it lacked.
func (l Letter) Render() (htm, text string, err error) {
	color := l.Brand.Color
	if !colorRe.MatchString(color) {
		color = "#1a1a1a"
	}
	f := &filler{values: l.Values}
	link := color
	if pale(color) {
		link = "#1a1a1a"
	}
	r := &render{fill: f, home: strings.TrimSuffix(l.Brand.Home, "/"), color: color, on: OnColor(color)}
	r.color = color
	r.blocks(l.Words)
	body := r.html.String()
	if link != color { // links in the text, not the buttons
		body = strings.ReplaceAll(body, `class="l" style="color:`+color, `class="l" style="color:`+link)
	}
	preview := f.plain(l.Preview)
	if preview == "" {
		preview = r.first
	}
	foot := &render{fill: f, home: r.home, color: "#6b6b64", on: r.on}
	for _, line := range l.Foot {
		h, t := foot.lines(strings.Split(line, "\n"))
		foot.add(`<p style="margin:0 0 8px">`+h+`</p>`, t)
	}
	if err := f.err(); err != nil {
		return "", "", err
	}
	if r.bad != nil {
		return "", "", r.bad
	}
	if foot.bad != nil {
		return "", "", foot.bad
	}

	esc := html.EscapeString
	head := esc(l.Brand.Name)
	if l.Brand.Icon != "" {
		head = `<img src="` + esc(l.Brand.Icon) + `" width="28" height="28" alt="" style="width:28px;height:28px;border-radius:7px;border:0;vertical-align:middle;margin-right:10px"><span style="vertical-align:middle">` + head + `</span>`
	}
	if l.Brand.Home != "" {
		head = `<a href="` + esc(l.Brand.Home) + `/" class="h" style="color:#1a1a1a;text-decoration:none">` + head + `</a>`
	}
	dark := "#e8e8e3" // what links are in the dark, unless the brand's own color can be read there
	if pale(color) {
		dark = color
	}
	if l.Brand.Name != "" {
		head = `<p style="margin:0 0 30px;font-size:16px;line-height:28px;font-weight:600">` + head + `</p>`
	}
	footer := ""
	if foot.html.Len() > 0 {
		footer = `<div class="f" style="margin-top:36px;padding-top:18px;border-top:1px solid #e3e3df;font-size:13px;line-height:1.5;color:#6b6b64">` + foot.html.String() + `</div>`
	}
	htm = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark">
<style>:root{color-scheme:light dark}@media (prefers-color-scheme:dark){body,.p{background:#1b1b19!important}.t{color:#e8e8e3!important}.h{color:#e8e8e3!important}.l{color:` + dark + `!important}.q{background:#2a2a27!important}.r,.f{border-color:#3a3a36!important}.f,.f .l{color:#a3a39b!important}}
@media (max-width:480px){.t{padding:24px 20px 32px!important}}</style></head>
<body style="margin:0;padding:0;background:#ffffff;-webkit-text-size-adjust:100%"><div style="display:none;max-height:0;overflow:hidden;mso-hide:all">` + esc(short(preview, 140)) + strings.Repeat("&#847;&zwnj;&nbsp;", 40) + `</div>
<table role="presentation" class="p" cellpadding="0" cellspacing="0" border="0" width="100%" bgcolor="#ffffff" style="background:#ffffff"><tr><td align="center">
<!--[if mso]><table role="presentation" width="600" cellpadding="0" cellspacing="0" border="0"><tr><td><![endif]-->
<table role="presentation" cellpadding="0" cellspacing="0" border="0" width="100%" style="max-width:600px"><tr><td class="t" align="left" style="padding:36px 20px 44px;font-family:` + font + `;font-size:17px;line-height:1.6;color:#1a1a1a">
` + head + body + footer + `
</td></tr></table>
<!--[if mso]></td></tr></table><![endif]--></td></tr></table></body></html>`
	text = r.text.String()
	if foot.text.Len() > 0 {
		text += "\n\n--\n" + foot.text.String()
	}
	return htm, text + "\n", nil
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// Append puts small lines under an email that is laid out already.
func Append(htm, text string, foot []string, home string) (string, string) {
	r := &render{fill: &filler{}, home: strings.TrimSuffix(home, "/"), color: "#6b6b64"}
	for _, line := range foot {
		h, t := r.lines(strings.Split(line, "\n"))
		r.add(`<p style="margin:0 0 8px">`+h+`</p>`, t)
	}
	if htm != "" {
		block := `<table role="presentation" cellpadding="0" cellspacing="0" border="0" width="100%"><tr><td align="center" style="padding:20px 20px 32px;font-family:` + font + `;font-size:13px;line-height:1.5;color:#6b6b64">` + r.html.String() + `</td></tr></table>`
		if i := strings.LastIndex(strings.ToLower(htm), "</body>"); i >= 0 {
			htm = htm[:i] + block + htm[i:]
		} else {
			htm += block
		}
	}
	if text != "" {
		text = strings.TrimRight(text, "\n") + "\n\n--\n" + r.text.String() + "\n"
	}
	return htm, text
}

// Plain makes words of text that somebody typed: nothing in it is markup.
func Plain(s string) string {
	return strings.Join(strings.Fields(plainer.Replace(s)), " ")
}

var plainer = strings.NewReplacer("[", "(", "]", ")", "{", "(", "}", ")", "*", "", "|", "/")

// Button is a link on its own, drawn as a button.
func Button(label, to string) string {
	return "[" + Plain(label) + "](" + strings.NewReplacer("(", "%28", ")", "%29", " ", "%20", "{", "%7B", "}", "%7D").Replace(to) + ")"
}
