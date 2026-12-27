package enrich

import (
	"os"
	"testing"
)

func TestBots(t *testing.T) {
	b := NewBots()
	bots := []string{
		"Googlebot/2.1 (+http://www.google.com/bot.html)",
		"Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)",
		"curl/8.5.0",
		"python-requests/2.31.0",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/120.0.0.0 Safari/537.36",
		"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Safari/537.36 https://example.com/about",
		"",
	}
	humans := []string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Safari/537.36",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:131.0) Gecko/20100101 Firefox/131.0",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Mobile Safari/537.36",
	}
	for _, ua := range bots {
		if !b.IsBot(ua) {
			t.Errorf("want bot: %q", ua)
		}
	}
	for _, ua := range humans {
		if b.IsBot(ua) {
			t.Errorf("want human: %q", ua)
		}
	}
}

// Cloud and hosting addresses are servers; homes, phones, loopback and
// private networks are not.
func TestDatacenter(t *testing.T) {
	for ip, want := range map[string]bool{
		"3.5.0.1":        true, // AWS
		"5.9.0.1":        true, // Hetzner
		"2a01:4f8::1":    true, // Hetzner
		"::ffff:3.5.0.1": true,
		"81.2.69.142":    false,
		"127.0.0.1":      false,
		"::1":            false,
		"10.0.0.7":       false,
		"192.168.1.20":   false,
		"fd00::1":        false,
		"":               false,
		"nonsense":       false,
	} {
		if got := Datacenter(ip); got != want {
			t.Errorf("Datacenter(%q) = %v, want %v", ip, got, want)
		}
	}
}

func TestSpamReferrer(t *testing.T) {
	for ref, want := range map[string]bool{
		"https://0-0.fr/":                        true,
		"http://www.0-0.fr/page":                 true, // under a listed domain
		"https://research.ifmo.ru:8080/":         true,
		"https://ifmo.ru/":                       false, // only research.ifmo.ru is listed
		"https://news.ycombinator.com/item?id=1": false,
		"":                                       false,
	} {
		if got := SpamReferrer(ref); got != want {
			t.Errorf("SpamReferrer(%q) = %v, want %v", ref, got, want)
		}
	}
}

func TestAgents(t *testing.T) {
	a := NewAgents()
	got := a.Parse("Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1")
	if got.Browser != "Mobile Safari" || got.OS != "iOS" || got.Device != "mobile" {
		t.Fatalf("%+v", got)
	}
	got = a.Parse("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Safari/537.36")
	if got.Browser != "Chrome" || got.OS != "Mac OS X" || got.Device != "desktop" {
		t.Fatalf("%+v", got)
	}
}

func TestPageAndReferrer(t *testing.T) {
	p := ParsePage("https://Shop.Example.com:8443/pricing?utm_source=newsletter&utm_medium=email&token=secret#x", "")
	if p.Host != "shop.example.com" || p.Path != "/pricing" || p.UTM["utm_source"] != "newsletter" || p.RawQuery != "utm_medium=email&utm_source=newsletter" {
		t.Fatalf("%+v", p)
	}
	if s, h := Referrer("https://www.google.co.uk/search?q=x", "shop.example.com", nil); s != "Google" || h != "google.co.uk" {
		t.Fatal(s, h)
	}
	if s, h := Referrer("https://shop.example.com/other", "shop.example.com", nil); s != "" || h != "" {
		t.Fatal("internal referrer must be direct", s, h)
	}
	if s, _ := Referrer("https://t.co/abc", "a.com", nil); s != "X (Twitter)" {
		t.Fatal(s)
	}
	// Only Google's and Yandex's search hosts are "Google" and "Yandex".
	for ref, want := range map[string]string{
		"https://www.google.com/":                                "Google",
		"https://google.de/":                                     "Google",
		"https://www.google.com.au/search":                       "Google",
		"https://yandex.ru/search":                               "Yandex",
		"android-app://com.google.android.googlequicksearchbox/": "Google",
		"https://mail.google.com/mail/u/0/":                      "mail.google.com",
		"https://docs.google.com/document/d/x":                   "docs.google.com",
		"https://google.example.com/":                            "google.example.com",
		"https://gemini.google.com/app":                          "Gemini",
		"android-app://com.google.android.gm/":                   "com.google.android.gm",
	} {
		if s, _ := Referrer(ref, "a.com", nil); s != want {
			t.Errorf("%s → %q, want %q", ref, s, want)
		}
	}
	// A tagged link has the name its referrer would have; other tags stay.
	for tag, want := range map[string]string{"launch": "launch", "Spring-Mail": "Spring-Mail", "google": "Google", "GOOGLE": "Google", "reddit": "Reddit",
		"chatgpt.com": "ChatGPT", "www.google.com": "Google", "twitter": "X (Twitter)", "partner.example": "partner.example"} {
		if s, _ := Referrer("", "a.com", map[string]string{"utm_source": tag}); s != want {
			t.Errorf("utm_source=%s → %q, want %q", tag, s, want)
		}
	}
	for in, want := range map[string]string{
		"/confirm/ada@example.com":        "/confirm/[email]",
		"/u/ada%40example.co.uk/settings": "/u/[email]/settings",
		"/@ada":                           "/@ada",
		"/@ada.dev":                       "/@ada.dev",
	} {
		if p := ParsePage("https://a.com"+in, ""); p.Path != want {
			t.Errorf("%s → %s, want %s", in, p.Path, want)
		}
	}
	if s := StripQuery("https://user:pw@partner.example/x?invite=1#t"); s != "https://partner.example/x" {
		t.Fatal(s)
	}
}

func TestPaymentHostsAreNotReferrers(t *testing.T) {
	for _, ref := range []string{"https://checkout.stripe.com/c/pay/cs_test_1", "https://billing.stripe.com/p/session/x",
		"https://shop.lemonsqueezy.com/checkout/buy/1", "https://buy.polar.sh/polar_cl_1", "https://www.paypal.com/checkoutnow"} {
		if s, h := Referrer(ref, "shop.example.com", nil); s != "" || h != "" {
			t.Errorf("Referrer(%q) = %q, %q; want a visit with no source", ref, s, h)
		}
	}
	if s, _ := Referrer("https://checkout.stripe.com/c/pay/x", "shop.example.com", map[string]string{"utm_source": "mail"}); s != "mail" {
		t.Errorf("a utm_source still names the source, got %q", s)
	}
	if s, _ := Referrer("https://stripe.com/blog", "shop.example.com", nil); s != "stripe.com" {
		t.Errorf("stripe.com itself is a referral, got %q", s)
	}
}

func TestGeo(t *testing.T) {
	path := os.Getenv("TIFFIN_TEST_MMDB")
	if path == "" {
		t.Skip("set TIFFIN_TEST_MMDB to a DB-IP country mmdb")
	}
	g, err := OpenGeo(path)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if c := g.Country("8.8.8.8"); c != "US" {
		t.Fatalf("8.8.8.8 → %q", c)
	}
	if c := g.Country("2a00:1450:4001:80b::200e"); c == "" {
		t.Fatal("ipv6 lookup failed")
	}
	if c := g.Country("127.0.0.1"); c != "" && c != "ZZ" {
		t.Fatalf("loopback → %q", c)
	}
}

func TestCountryName(t *testing.T) {
	for code, want := range map[string]string{"US": "United States", "GB": "United Kingdom", "HK": "Hong Kong", "XK": "Kosovo",
		"BA": "Bosnia and Herzegovina", "": "", "ZZ": "", "us": ""} {
		if got := CountryName(code); got != want {
			t.Errorf("CountryName(%q) = %q, want %q", code, got, want)
		}
	}
	if n := len(countryNames); n != 250 {
		t.Errorf("%d countries, want 249 ISO 3166-1 codes and XK", n)
	}
}
