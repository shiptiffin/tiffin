package switchboard

import (
	_ "embed"
	"html"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
)

// The page a visitor gets when an app has all it can take. It is one small
// file with nothing to load, names no product, and never reloads by itself:
// a crowd's browsers all trying again would keep the app busy.
//
//go:embed busy.html
var busyHTML string

var (
	busyPage = strings.Replace(busyHTML, "{{SAY}}", `<p>A lot of people are here at once. Wait a few seconds, then try again.</p><a class="go" href="">Try again</a>`, 1)
	// A form's answer has no button: trying again there would only open the
	// address, without what the visitor filled in.
	busyFormPage = strings.Replace(busyHTML, "{{SAY}}", `<p>What you just sent didn’t go through. Wait a few seconds, press your browser’s Back button and send it again.</p>`, 1)
)

const busyJSON = `{"code":"busy","detail":"This app has more requests than it can take right now. Nothing was done with this one. Try again in a few seconds."}` + "\n"

// overloaded is the box error of these answers (see boxError).
const overloaded = "overloaded"

// serveBusy turns a request away: a page for someone looking at one, JSON
// for a program.
func serveBusy(w http.ResponseWriter, req *http.Request, host string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Retry-After", strconv.Itoa(2+rand.IntN(4)))
	h.Set("Vary", "Accept, Sec-Fetch-Mode")
	h.Set("X-Tiffin-Scripts", "off")
	h.Set(boxError, overloaded)
	body := busyJSON
	if wantsPage(req) {
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("Content-Type", "text/html; charset=utf-8")
		body = busyPage
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			body = busyFormPage
		}
		body = strings.Replace(body, "{{HOST}}", html.EscapeString(host), 1)
	} else {
		h.Set("Content-Type", "application/json")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusServiceUnavailable)
	if req.Method != http.MethodHead {
		_, _ = w.Write([]byte(body))
	}
}

// wantsPage reports whether a person will read the answer. Browsers say so
// themselves; for the rest the Accept header decides.
func wantsPage(req *http.Request) bool {
	if m := req.Header.Get("Sec-Fetch-Mode"); m != "" {
		return m == "navigate"
	}
	return strings.Contains(req.Header.Get("Accept"), "text/html")
}
