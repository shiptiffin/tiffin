package edge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	pca "github.com/letsencrypt/pebble/v2/ca"
	pdb "github.com/letsencrypt/pebble/v2/db"
	pva "github.com/letsencrypt/pebble/v2/va"
	pwfe "github.com/letsencrypt/pebble/v2/wfe"
	"github.com/libdns/libdns"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/shiptiffin/tiffin/internal/dnskit/dnstest"
)

// pebble is Let's Encrypt's test CA, in process. Its validation authority
// resolves names through dnsAddr and connects to the edge's ports.
type pebble struct {
	dir   string         // ACME directory URL
	roots string         // PEM file: the ACME server's own TLS certificate
	pool  *x509.CertPool // the issuing root, for clients
}

func startPebble(t *testing.T, dnsAddr string, httpPort, tlsPort int, validity uint64) *pebble {
	t.Helper()
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	t.Setenv("PEBBLE_WFE_NONCEREJECT", "0")
	logger := log.New(io.Discard, "pebble ", 0)
	if os.Getenv("PEBBLE_DEBUG") != "" {
		logger = log.New(os.Stderr, "pebble ", log.Ltime)
	}
	db := pdb.NewMemoryStore()
	ca := pca.New(logger, db, "", "ecdsa", 0, 1, map[string]pca.Profile{"default": {Description: "test", ValidityPeriod: validity}})
	va := pva.New(logger, httpPort, tlsPort, false, dnsAddr, db)
	wfe := pwfe.New(logger, db, va, ca, []string{"pebble.letsencrypt.org"}, false, false, 1, 1)
	srv := httptest.NewTLSServer(wfe.Handler())
	t.Cleanup(srv.Close)
	roots := filepath.Join(t.TempDir(), "acme-server.pem")
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.GetRootCert(0).Cert)
	return &pebble{dir: srv.URL + "/dir", roots: roots, pool: pool}
}

// acmeClient dials the edge for any host and trusts only Pebble's root.
func acmeClient(t *testing.T, pool *x509.CertPool, httpsPort, httpPort int) *http.Client {
	t.Helper()
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, _ := net.SplitHostPort(addr)
			p := httpsPort
			if port == strconv.Itoa(httpPort) {
				p = httpPort
			}
			var d net.Dialer
			return d.DialContext(ctx, network, "127.0.0.1:"+strconv.Itoa(p))
		},
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func waitCert(t *testing.T, host, state string, d time.Duration) CertInfo {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		ci := CertStatus(host)
		if ci.State == state {
			return ci
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: state %q, want %q (%+v)", host, ci.State, state, ci)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// handshake tries TLS for host and returns the leaf (nil on failure).
func handshake(pool *x509.CertPool, port int, host string) (*x509.Certificate, error) {
	d := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := tls.DialWithDialer(d, "tcp", "127.0.0.1:"+strconv.Itoa(port), &tls.Config{ServerName: host, RootCAs: pool})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0], nil
}

// checkTLS: the certificate's key is P-384, and each kind of client gets the
// best key exchange it has.
func checkTLS(t *testing.T, pool *x509.CertPool, port int, host string) {
	t.Helper()
	leaf, err := handshake(pool, port, host)
	if err != nil {
		t.Fatal(err)
	}
	if k, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok || k.Curve != elliptic.P384() {
		t.Errorf("%s: certificate key %T, want P-384", host, leaf.PublicKey)
	}
	for _, tc := range []struct {
		name   string
		max    uint16
		client []tls.CurveID
		want   tls.CurveID
	}{
		{"post-quantum", 0, []tls.CurveID{tls.X25519MLKEM768, tls.X25519, tls.CurveP256, tls.CurveP384}, tls.X25519MLKEM768},
		{"no post-quantum", 0, []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384}, tls.CurveP384},
		{"P-384 alone", 0, []tls.CurveID{tls.CurveP384}, tls.CurveP384},
		{"no P-384", 0, []tls.CurveID{tls.X25519, tls.CurveP256}, tls.X25519},
		{"P-256 alone", 0, []tls.CurveID{tls.CurveP256}, tls.CurveP256},
		{"TLS 1.2", tls.VersionTLS12, []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384}, tls.CurveP384},
	} {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", "127.0.0.1:"+strconv.Itoa(port),
			&tls.Config{ServerName: host, RootCAs: pool, MaxVersion: tc.max, CurvePreferences: tc.client, NextProtos: []string{"h2", "http/1.1"}})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		st := conn.ConnectionState()
		conn.Close()
		if st.CurveID != tc.want || st.NegotiatedProtocol != "h2" {
			t.Errorf("%s: %v over %q, want %v over h2", tc.name, st.CurveID, st.NegotiatedProtocol, tc.want)
		}
	}
}

func TestACMEIssuanceAndAskGate(t *testing.T) {
	isolate(t)
	dns := dnstest.Start(t)
	dns.AddZone("box.test")
	dns.AddZone("example.test")
	dns.Set("*.box.test", "A", "127.0.0.1")
	dns.Set("box.test", "A", "127.0.0.1")
	dns.Set("example.test", "A", "127.0.0.1")
	dns.Set("www.example.test", "A", "127.0.0.1")
	dns.Set("waiting.example.test", "A", "127.0.0.1") // points here, but the box was not told yet
	ports := freePorts(t, 2)
	pb := startPebble(t, dns.Addr(), ports[0], ports[1], 0)

	var events []CertEvent
	evc := make(chan CertEvent, 64)
	defer OnCertEvent(func(e CertEvent) { evc <- e })()

	platform := upstreamServer(t, "platform")
	app := upstreamServer(t, "app")
	cfg := Config{
		Domain: "box.test", Upstream: addr(platform), DataDir: filepath.Join(t.TempDir(), "caddy"),
		HTTPPort: ports[0], HTTPSPort: ports[1], HSTS: time.Hour,
		ACME: &ACME{CA: pb.dir, TrustedRoots: pb.roots, Ready: []string{"example.test", "www.example.test"}},
		Routes: []Route{
			{Host: "app.box.test", Upstream: addr(app)},
			{Host: "example.test", Upstream: addr(app)},
			{Host: "www.example.test", RedirectTo: "example.test"},
			{Host: "waiting.example.test", Upstream: addr(app)},
		},
	}
	e, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()

	// Proactive: the dashboard and the ready custom domains.
	dash := waitCert(t, "dashboard.box.test", "live", 30*time.Second)
	if !strings.Contains(dash.Issuer, "Pebble") {
		t.Errorf("dashboard issuer = %q", dash.Issuer)
	}
	waitCert(t, "example.test", "live", 30*time.Second)
	waitCert(t, "www.example.test", "live", 30*time.Second)
	if st := CertStatus("app.box.test").State; st != "none" {
		t.Errorf("app.box.test before its first visit: %s, want none (on demand)", st)
	}

	c := acmeClient(t, pb.pool, ports[1], ports[0])
	res, body := get(t, c, "https://dashboard.box.test/")
	if res.StatusCode != 200 || !strings.Contains(body, "hello from platform") {
		t.Fatalf("dashboard: %d %s", res.StatusCode, body)
	}
	if h := res.Header.Get("Strict-Transport-Security"); h != "max-age=3600" {
		t.Errorf("HSTS = %q", h)
	}
	// HTTP/3: advertised, and served over QUIC on the HTTPS port.
	if h := res.Header.Get("Alt-Svc"); !strings.Contains(h, `h3=":`+strconv.Itoa(ports[1])+`"`) {
		t.Errorf("Alt-Svc = %q", h)
	}
	h3 := &http3.Transport{TLSClientConfig: &tls.Config{RootCAs: pb.pool},
		Dial: func(ctx context.Context, _ string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			return quic.DialAddrEarly(ctx, "127.0.0.1:"+strconv.Itoa(ports[1]), tc, qc)
		}}
	defer h3.Close()
	res, body = get(t, &http.Client{Transport: h3, Timeout: 10 * time.Second}, "https://dashboard.box.test/h3")
	if res.StatusCode != 200 || res.ProtoMajor != 3 || body != "hello from platform /h3" {
		t.Errorf("HTTP/3: %d %s %q", res.StatusCode, res.Proto, body)
	}
	checkTLS(t, pb.pool, ports[1], "dashboard.box.test")
	// On demand: the first visit gets the certificate (the gate allows it).
	res, body = get(t, c, "https://app.box.test/hi")
	if res.StatusCode != 200 || body != "hello from app /hi" {
		t.Fatalf("app: %d %s", res.StatusCode, body)
	}
	waitCert(t, "app.box.test", "live", 5*time.Second)
	// The bare box domain, served by no app: on demand too, a redirect to
	// the dashboard.
	res, _ = get(t, c, "https://box.test/some/path")
	if want := "https://dashboard.box.test:" + strconv.Itoa(ports[1]) + "/"; res.StatusCode != 302 || res.Header.Get("Location") != want {
		t.Errorf("bare domain: %d %q, want 302 %q", res.StatusCode, res.Header.Get("Location"), want)
	}
	waitCert(t, "box.test", "live", 5*time.Second)
	res, body = get(t, c, "https://example.test/")
	if res.StatusCode != 200 || !strings.Contains(body, "hello from app") {
		t.Fatalf("custom domain: %d %s", res.StatusCode, body)
	}
	res, _ = get(t, c, "https://www.example.test/a/b?c=1")
	if want := "https://example.test:" + strconv.Itoa(ports[1]) + "/a/b?c=1"; res.StatusCode != 308 || res.Header.Get("Location") != want {
		t.Errorf("www redirect: %d %q, want 308 %q", res.StatusCode, res.Header.Get("Location"), want)
	}
	// Plain HTTP goes to HTTPS (challenges aside).
	res, _ = get(t, c, "http://app.box.test:"+strconv.Itoa(ports[0])+"/x")
	if res.StatusCode != 308 || !strings.HasPrefix(res.Header.Get("Location"), "https://app.box.test") {
		t.Errorf("http: %d %q", res.StatusCode, res.Header.Get("Location"))
	}

	// The gate: no certificate for names the box does not serve, nor for a
	// custom domain whose DNS the box has not confirmed.
	for _, h := range []string{"unknown.box.test", "waiting.example.test", "evil.test"} {
		if _, err := handshake(pb.pool, ports[1], h); err == nil {
			t.Errorf("%s: handshake succeeded; the ask gate must refuse it", h)
		}
	}
	time.Sleep(200 * time.Millisecond)
	for len(evc) > 0 {
		events = append(events, <-evc)
	}
	for _, ev := range events {
		if ev.Host == "unknown.box.test" || ev.Host == "waiting.example.test" || ev.Host == "evil.test" {
			t.Errorf("an issuance was attempted for %s: %+v", ev.Host, ev)
		}
	}
	if !hasEvent(events, "app.box.test", "obtained") {
		t.Errorf("no obtained event for app.box.test: %+v", events)
	}

	// Once the box confirms its DNS, the waiting domain gets its certificate.
	cfg.ACME.Ready = append(cfg.ACME.Ready, "waiting.example.test")
	if err := e.Reload(cfg); err != nil {
		t.Fatal(err)
	}
	waitCert(t, "waiting.example.test", "live", 30*time.Second)
	if _, err := handshake(pb.pool, ports[1], "waiting.example.test"); err != nil {
		t.Errorf("waiting.example.test after ready: %v", err)
	}
}

func hasEvent(evs []CertEvent, host, kind string) bool {
	for _, e := range evs {
		if e.Host == host && e.Kind == kind {
			return true
		}
	}
	return false
}

// TestACMEWildcardDNS01 gets *.<domain> through a DNS provider: every box
// host is covered by one certificate, with no per-name issuance.
func TestACMEWildcardDNS01(t *testing.T) {
	isolate(t)
	dns := dnstest.Start(t)
	dns.AddZone("wild.test")
	dns.Set("*.wild.test", "A", "127.0.0.1")
	prov := dnstest.NewProvider(dns)
	ports := freePorts(t, 2)
	pb := startPebble(t, dns.Addr(), ports[0], ports[1], 0)
	up := upstreamServer(t, "platform")
	app := upstreamServer(t, "preview")
	// The cert source, as the domains module registers it.
	SetCertSource(func() CertState {
		return CertState{Wildcard: &DNSChallenge{Name: "fake", Provider: prov, Resolvers: []string{dns.Addr()}, PropagationTimeout: -1}}
	})
	defer SetCertSource(nil)
	e, err := Start(context.Background(), Config{
		Domain: "wild.test", Upstream: addr(up), DataDir: filepath.Join(t.TempDir(), "caddy"),
		HTTPPort: ports[0], HTTPSPort: ports[1],
		ACME:   &ACME{CA: pb.dir, TrustedRoots: pb.roots},
		Routes: []Route{{Host: "pr-7--web.wild.test", Upstream: addr(app)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	ci := waitCert(t, "dashboard.wild.test", "live", 30*time.Second)
	if ci.Subject != "*.wild.test" {
		t.Errorf("dashboard is covered by %q, want the wildcard", ci.Subject)
	}
	c := acmeClient(t, pb.pool, ports[1], ports[0])
	res, body := get(t, c, "https://pr-7--web.wild.test/")
	if res.StatusCode != 200 || !strings.Contains(body, "hello from preview") {
		t.Fatalf("preview: %d %s", res.StatusCode, body)
	}
	leaf, err := handshake(pb.pool, ports[1], "pr-7--web.wild.test")
	if err != nil || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "*.wild.test" {
		t.Fatalf("preview certificate: %v %v", leaf, err)
	}
	if prov.Calls["AppendRecords"] == 0 || prov.Calls["DeleteRecords"] == 0 {
		t.Errorf("the DNS-01 TXT record was not created and cleaned up: %v", prov.Calls)
	}
	if v := dns.Get("_acme-challenge.wild.test", "TXT"); len(v) != 0 {
		t.Errorf("challenge record left behind: %v", v)
	}
	// A route reload does not re-issue: the same wildcard keeps serving.
	before := prov.Calls["AppendRecords"]
	if err := e.Reload(Config{
		Domain: "wild.test", Upstream: addr(up), DataDir: e.Config().DataDir,
		HTTPPort: ports[0], HTTPSPort: ports[1],
		ACME:   &ACME{CA: pb.dir, TrustedRoots: pb.roots},
		Routes: []Route{{Host: "pr-7--web.wild.test", Upstream: addr(app)}, {Host: "new.wild.test", Upstream: addr(app)}},
	}); err != nil {
		t.Fatal(err)
	}
	if res, _ := get(t, c, "https://new.wild.test/"); res.StatusCode != 200 {
		t.Errorf("new app: %d", res.StatusCode)
	}
	if prov.Calls["AppendRecords"] != before {
		t.Errorf("reload re-issued the wildcard (%d → %d DNS writes)", before, prov.Calls["AppendRecords"])
	}
}

// TestACMERenewal: short-lived certificates are renewed before they expire.
func TestACMERenewal(t *testing.T) {
	isolate(t)
	dns := dnstest.Start(t)
	dns.AddZone("renew.test")
	dns.Set("*.renew.test", "A", "127.0.0.1")
	ports := freePorts(t, 2)
	pb := startPebble(t, dns.Addr(), ports[0], ports[1], 30) // 30-second certificates
	up := upstreamServer(t, "platform")
	e, err := Start(context.Background(), Config{
		Domain: "renew.test", Upstream: addr(up), DataDir: filepath.Join(t.TempDir(), "caddy"),
		HTTPPort: ports[0], HTTPSPort: ports[1],
		ACME: &ACME{CA: pb.dir, TrustedRoots: pb.roots, RenewInterval: time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	first := waitCert(t, "dashboard.renew.test", "live", 30*time.Second)
	deadline := time.Now().Add(45 * time.Second)
	for {
		ci := CertStatus("dashboard.renew.test")
		if ci.State == "live" && ci.NotAfter.After(first.NotAfter) {
			leaf, err := handshake(pb.pool, ports[1], "dashboard.renew.test")
			if err != nil || !leaf.NotAfter.After(first.NotAfter) {
				t.Fatalf("renewed certificate not served: %v %v", leaf, err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not renewed: %+v (first expired %s)", ci, first.NotAfter)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func TestAliasesAndRedirectInternal(t *testing.T) {
	isolate(t)
	up := upstreamServer(t, "platform")
	app := upstreamServer(t, "shop")
	cfg := testConfig(t, addr(up))
	cfg.Aliases = []string{"old.localhost"}
	cfg.Routes = []Route{{Host: "shop.tiffin.localhost", Upstream: addr(app)}, {Host: "www.tiffin.localhost", RedirectTo: "shop.tiffin.localhost"}}
	e, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	pemRoot, err := e.RootCAPEM()
	if err != nil {
		t.Fatal(err)
	}
	c := client(t, pemRoot, cfg.HTTPSPort)
	port := strconv.Itoa(cfg.HTTPSPort)
	for host, want := range map[string]string{
		"shop.tiffin.localhost": "hello from shop", "shop.old.localhost": "hello from shop",
		"dashboard.old.localhost": "hello from platform", "dashboard.tiffin.localhost": "hello from platform",
	} {
		res, body := get(t, c, "https://"+host+":"+port+"/")
		if res.StatusCode != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d %s", host, res.StatusCode, body)
		}
	}
	res, _ := get(t, c, "https://www.tiffin.localhost:"+port+"/p")
	if res.StatusCode != 308 || res.Header.Get("Location") != "https://shop.tiffin.localhost:"+port+"/p" {
		t.Errorf("redirect: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if h := res.Header.Get("Strict-Transport-Security"); h != "max-age=300" {
		t.Errorf("internal HSTS = %q", h)
	}
	// Dropping the alias stops serving the old names.
	cfg.Aliases = []string{}
	if err := e.Reload(cfg); err != nil {
		t.Fatal(err)
	}
	if res, err := c.Get("https://shop.old.localhost:" + port + "/"); err == nil {
		res.Body.Close()
		t.Errorf("old name still served after the alias is dropped: %d", res.StatusCode)
	}
}

func TestACMEConfigShape(t *testing.T) {
	base := Config{Domain: "example.com", Upstream: "127.0.0.1:7070", DataDir: "/x", ACME: &ACME{Email: "ops@example.com", Ready: []string{"Shop.Example.org"}},
		Routes: []Route{{Host: "web.example.com", Upstream: "127.0.0.1:1"}, {Host: "shop.example.org", Upstream: "127.0.0.1:1"}, {Host: "late.example.org", Upstream: "127.0.0.1:1"}}}
	c, err := base.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.proactiveHosts(); strings.Join(got, ",") != "dashboard.example.com,shop.example.org" {
		t.Errorf("proactive = %v", got)
	}
	al := c.Allowed()
	for h, want := range map[string]bool{"dashboard.example.com": true, "web.example.com": true, "shop.example.org": true, "late.example.org": false, "x.example.com": false} {
		if al[h] != want {
			t.Errorf("allowed[%s] = %v", h, al[h])
		}
	}
	for _, p := range c.acmeTLS()["automation"].(obj)["policies"].([]obj) {
		iss := p["issuers"].([]obj)
		if len(iss) != 1 || iss[0]["ca"] != nil || iss[0]["email"] != "ops@example.com" {
			t.Errorf("want Let's Encrypt alone, with the email: %v", iss)
		}
		if p["key_type"] != "p384" {
			t.Errorf("key type = %v, want p384", p["key_type"])
		}
	}
	if c.hstsMaxAge() != hstsPublic {
		t.Errorf("public CA HSTS = %s", c.hstsMaxAge())
	}
	c.ACME.CA = LetsEncryptStaging
	if c.hstsMaxAge() != 0 {
		t.Error("staging: no HSTS")
	}
	if _, err := ConfigJSON(Config{Domain: "example.com", Upstream: "127.0.0.1:1", DataDir: "/x", ACME: &ACME{CA: "http://insecure"}}); err == nil {
		t.Error("an http:// CA must be refused")
	}
	if _, err := ConfigJSON(Config{Domain: "example.com", Upstream: "127.0.0.1:1", DataDir: "/x", ACME: &ACME{Wildcard: &DNSChallenge{Name: "x"}}}); err == nil {
		t.Error("a DNS challenge without a provider must be refused")
	}
}

// TestAppsDomainConfig: apps on their own domain (example.app beside
// example.com): one-label hosts, aliases, the wildcard and the dashboard.
func TestAppsDomainConfig(t *testing.T) {
	prov := dnstest.NewProvider(nil)
	base := Config{Domain: "example.com", Apps: "Example.APP.", Upstream: "127.0.0.1:7070", DataDir: "/x",
		Aliases: []string{"example.com", "old.example", "example.app"},
		ACME:    &ACME{Ready: []string{"shop.example.org"}, Wildcard: &DNSChallenge{Name: "fake", Provider: prov}},
		Routes: []Route{{Host: "web.example.app", Upstream: "127.0.0.1:1"}, {Host: "shop.example.org", Upstream: "127.0.0.1:1"},
			{Host: "blog.example.com", Upstream: "127.0.0.1:1"}}}
	c, err := base.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if c.Apps != "example.app" || c.DashboardHost() != "dashboard.example.com" || strings.Join(c.Aliases, ",") != "example.com,old.example" {
		t.Fatalf("normalized: apps %q dashboard %q aliases %v", c.Apps, c.DashboardHost(), c.Aliases)
	}
	if got := strings.Join(c.dashboardHosts(), ","); got != "dashboard.example.com,dashboard.old.example" {
		t.Errorf("dashboard hosts = %s", got)
	}
	if got := strings.Join(c.hostsFor("web.example.app"), ","); got != "web.example.app,web.example.com,web.old.example" {
		t.Errorf("hostsFor = %s", got)
	}
	// The wildcard covers the apps; the dashboard is not under it, so it
	// gets its own certificate right away.
	if got := c.proactiveHosts(); strings.Join(got, ",") != "dashboard.example.com,shop.example.org" {
		t.Errorf("proactive = %v", got)
	}
	pol := c.acmeTLS()["automation"].(obj)["policies"].([]obj)
	if s := pol[0]["subjects"].([]string); len(s) != 1 || s[0] != "*.example.app" {
		t.Errorf("wildcard policy = %v", s)
	}
	al := c.Allowed()
	for h, want := range map[string]bool{"dashboard.example.com": true, "web.example.app": true, "web.example.com": true, "web.old.example": true,
		"shop.example.org": true, "x.example.app": false, "dashboard.example.app": false,
		"blog.example.com": true, // under an alias: the old apps domain's names keep working
	} {
		if al[h] != want {
			t.Errorf("allowed[%s] = %v", h, al[h])
		}
	}
	// Without the alias, a name under the box domain is a custom domain:
	// served only once its DNS points here.
	c.Aliases = []string{"old.example"}
	if c.Allowed()["blog.example.com"] {
		t.Error("blog.example.com allowed without being ready")
	}
	// The internal CA manages the apps wildcard and the dashboard.
	c.ACME, c.Internal = nil, true
	if got := c.managedHosts(); got[0] != "*.example.app" || got[1] != "dashboard.example.com" {
		t.Errorf("managed = %v", got)
	}
	// Without a separate apps domain nothing changes.
	same := Config{Domain: "example.com", Apps: "example.com", Upstream: "127.0.0.1:1", DataDir: "/x", ACME: &ACME{Wildcard: &DNSChallenge{Name: "fake", Provider: prov}}}
	if c, err := same.normalized(); err != nil || c.Apps != "" || len(c.proactiveHosts()) != 0 {
		t.Errorf("apps = domain: %q %v %v", c.Apps, c.proactiveHosts(), err)
	}
	if _, err := ConfigJSON(Config{Domain: "example.com", Apps: "bad_name", Upstream: "127.0.0.1:1", DataDir: "/x", Internal: true}); err == nil {
		t.Error("an invalid apps domain must be refused")
	}
}

// TestBareDomainRedirects: the bare box domain (and a separate apps
// domain) redirects while no route serves it, and the ask gate allows a
// certificate for exactly that name, only while it is unclaimed.
func TestBareDomainRedirects(t *testing.T) {
	defer setAllowed(nil)
	gate := func(c Config, host string) bool {
		t.Helper()
		r, err := render(c)
		if err != nil {
			t.Fatal(err)
		}
		setAllowed(r.Allowed)
		return askGate{}.CertificateAllowed(context.Background(), host) == nil
	}
	redirect := func(c Config, host string) string {
		t.Helper()
		n, err := c.normalized()
		if err != nil {
			t.Fatal(err)
		}
		for _, rt := range buildConfig(n)["apps"].(obj)["http"].(obj)["servers"].(obj)["https"].(obj)["routes"].([]obj) {
			m, _ := rt["match"].([]obj)
			if len(m) != 1 || !slices.Equal(m[0]["host"].([]string), []string{host}) {
				continue
			}
			h := rt["handle"].([]obj)[0]
			if h["status_code"] != 302 {
				return ""
			}
			return h["headers"].(obj)["Location"].([]string)[0]
		}
		return ""
	}

	// A managed name and an own domain behave the same.
	for _, domain := range []string{"acme.shiptiffin.app", "example.com"} {
		c := Config{Domain: domain, Upstream: "127.0.0.1:7070", DataDir: "/x", ACME: &ACME{},
			Routes: []Route{{Host: "web." + domain, Upstream: "127.0.0.1:1"}}}
		if got := redirect(c, domain); got != "https://dashboard."+domain+"/" {
			t.Errorf("%s redirects to %q", domain, got)
		}
		if !gate(c, domain) || !gate(c, strings.ToUpper(domain)) {
			t.Errorf("%s: the gate refuses the unclaimed bare domain", domain)
		}
		// Only that name: not its parent, a lookalike, a deeper name or
		// another domain.
		for _, h := range []string{"shiptiffin.app", "com", "x" + domain, "a.b." + domain, "www." + domain, "evil.test", domain + ".evil.test"} {
			if gate(c, h) {
				t.Errorf("%s: the gate allows %s", domain, h)
			}
		}
		// An app claims it: the app's route wins, and the name is a custom
		// domain, allowed only once its DNS points here.
		claimed := c
		claimed.Routes = append(slices.Clone(c.Routes), Route{Host: domain, Upstream: "127.0.0.1:2"})
		if got := redirect(claimed, domain); got != "" {
			t.Errorf("%s claimed: still redirects to %q", domain, got)
		}
		if gate(claimed, domain) {
			t.Errorf("%s claimed: allowed before its DNS is confirmed", domain)
		}
		ready := claimed
		ready.ACME = &ACME{Ready: []string{domain}}
		if !gate(ready, domain) {
			t.Errorf("%s claimed and ready: refused", domain)
		}
		// A path of it is a claim too.
		part := c
		part.Routes = append(slices.Clone(c.Routes), Route{Host: domain, PathPrefix: "/api", Upstream: "127.0.0.1:2"})
		if got := redirect(part, domain); got != "" {
			t.Errorf("%s/api claimed: still redirects to %q", domain, got)
		}
		// Removing the app brings the redirect back.
		if !gate(c, domain) {
			t.Errorf("%s unclaimed again: refused", domain)
		}
	}

	// Apps on a domain of their own: its bare name goes to the dashboard,
	// or to the box domain once an app serves that (the owner's website).
	apart := Config{Domain: "example.com", Apps: "example.app", Upstream: "127.0.0.1:7070", DataDir: "/x", ACME: &ACME{}}
	if got := redirect(apart, "example.app"); got != "https://dashboard.example.com/" {
		t.Errorf("example.app redirects to %q", got)
	}
	if !gate(apart, "example.com") || !gate(apart, "example.app") {
		t.Error("apart: the gate refuses an unclaimed bare domain")
	}
	site := apart
	site.Routes = []Route{{Host: "example.com", Upstream: "127.0.0.1:2"}}
	if got := redirect(site, "example.app"); got != "https://example.com/" {
		t.Errorf("example.app with example.com served: redirects to %q", got)
	}
	if redirect(site, "example.com") != "" || gate(site, "example.com") {
		t.Error("example.com served by an app (DNS unconfirmed): still redirected or allowed")
	}
	// A box on another port, with a public dashboard URL.
	local := Config{Domain: "tiffin.localhost", Upstream: "127.0.0.1:7070", DataDir: "/x", Internal: true, HTTPSPort: 8443, DashboardURL: "https://dashboard.tiffin.localhost:8475"}
	if got := redirect(local, "tiffin.localhost"); got != "https://dashboard.tiffin.localhost:8475/" {
		t.Errorf("local: redirects to %q", got)
	}
	if n, _ := local.normalized(); !slices.Contains(n.managedHosts(), "tiffin.localhost") {
		t.Error("local: the internal CA does not cover the bare domain")
	}
}

// TestACMEAppsDomain: with apps on their own domain, the DNS provider's
// wildcard covers *.<apps> and the dashboard gets its own certificate.
func TestACMEAppsDomain(t *testing.T) {
	isolate(t)
	dns := dnstest.Start(t)
	dns.AddZone("box.test")
	dns.AddZone("apps.test")
	dns.Set("dashboard.box.test", "A", "127.0.0.1")
	dns.Set("*.apps.test", "A", "127.0.0.1")
	prov := dnstest.NewProvider(dns)
	ports := freePorts(t, 2)
	pb := startPebble(t, dns.Addr(), ports[0], ports[1], 0)
	up := upstreamServer(t, "platform")
	app := upstreamServer(t, "preview")
	SetCertSource(func() CertState {
		return CertState{Wildcard: &DNSChallenge{Name: "fake", Provider: prov, Resolvers: []string{dns.Addr()}, PropagationTimeout: -1}}
	})
	defer SetCertSource(nil)
	e, err := Start(context.Background(), Config{
		Domain: "box.test", Apps: "apps.test", Upstream: addr(up), DataDir: filepath.Join(t.TempDir(), "caddy"),
		HTTPPort: ports[0], HTTPSPort: ports[1],
		ACME:   &ACME{CA: pb.dir, TrustedRoots: pb.roots},
		Routes: []Route{{Host: "pr-7--web.apps.test", Upstream: addr(app)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	if ci := waitCert(t, "dashboard.box.test", "live", 30*time.Second); ci.Subject != "dashboard.box.test" {
		t.Errorf("dashboard certificate covers %q", ci.Subject)
	}
	c := acmeClient(t, pb.pool, ports[1], ports[0])
	if res, body := get(t, c, "https://dashboard.box.test/"); res.StatusCode != 200 || !strings.Contains(body, "hello from platform") {
		t.Errorf("dashboard: %d %s", res.StatusCode, body)
	}
	waitCert(t, "pr-7--web.apps.test", "live", 30*time.Second)
	if res, body := get(t, c, "https://pr-7--web.apps.test/"); res.StatusCode != 200 || !strings.Contains(body, "hello from preview") {
		t.Fatalf("preview: %d %s", res.StatusCode, body)
	}
	leaf, err := handshake(pb.pool, ports[1], "pr-7--web.apps.test")
	if err != nil || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "*.apps.test" {
		t.Fatalf("preview certificate: %v %v", leaf, err)
	}
}

// An email-less ACME account whose files are only half there (a crash
// between certmagic's two writes, or another issuance mid-save) must not
// become an account with the contact "default": certmagic names the folder
// of the email-less account "default" and, finding it incomplete, used to
// make up mailto:default, which every CA rejects (and remembered it for the
// rest of the process).
func TestACMEHalfWrittenAccount(t *testing.T) {
	isolate(t)
	dns := dnstest.Start(t)
	dns.AddZone("half.test")
	dns.Set("*.half.test", "A", "127.0.0.1")
	ports := freePorts(t, 2)
	pb := startPebble(t, dns.Addr(), ports[0], ports[1], 0)
	dataDir := filepath.Join(t.TempDir(), "caddy")
	users := filepath.Join(dataDir, "acme", certmagic.StorageKeys.Safe((&certmagic.ACMEIssuer{CA: pb.dir}).IssuerKey()), "users")
	if err := os.MkdirAll(filepath.Join(users, "default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(users, "default", "default.json"), []byte(`{"status":"valid"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	up := upstreamServer(t, "platform")
	e, err := Start(context.Background(), Config{
		Domain: "half.test", Upstream: addr(up), DataDir: dataDir,
		HTTPPort: ports[0], HTTPSPort: ports[1],
		ACME: &ACME{CA: pb.dir, TrustedRoots: pb.roots},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	if ci := waitCert(t, "dashboard.half.test", "live", 30*time.Second); !strings.Contains(ci.Issuer, "Pebble") {
		t.Errorf("issuer = %q", ci.Issuer)
	}
}

// recordingDNS notes the zone and absolute name of every record it is asked
// to publish.
type recordingDNS struct {
	*dnstest.Provider
	mu    sync.Mutex
	asked []string
}

func (r *recordingDNS) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	r.mu.Lock()
	for _, rec := range recs {
		rr := rec.RR()
		r.asked = append(r.asked, zone+" "+rr.Type+" "+libdns.AbsoluteName(rr.Name, zone))
	}
	r.mu.Unlock()
	return r.Provider.AppendRecords(ctx, zone, recs)
}

// A managed box's domain is a name inside ShipTiffin's zone
// (<name>.shiptiffin.app): the wildcard's DNS-01 answer goes to
// _acme-challenge.<name>.<zone>, in the parent zone, which is the one record
// the control plane publishes for the box (internal/mod/managed/challenge.go).
func TestACMEWildcardUnderAParentZone(t *testing.T) {
	isolate(t)
	dns := dnstest.Start(t)
	dns.AddZone("parent.test")
	dns.Set("*.shop.parent.test", "A", "127.0.0.1")
	prov := &recordingDNS{Provider: dnstest.NewProvider(dns)}
	ports := freePorts(t, 2)
	pb := startPebble(t, dns.Addr(), ports[0], ports[1], 0)
	up := upstreamServer(t, "platform")
	SetCertSource(func() CertState {
		return CertState{Wildcard: &DNSChallenge{Name: "shiptiffin", Provider: prov, Resolvers: []string{dns.Addr()}, PropagationTimeout: -1}}
	})
	defer SetCertSource(nil)
	e, err := Start(context.Background(), Config{
		Domain: "shop.parent.test", Upstream: addr(up), DataDir: filepath.Join(t.TempDir(), "caddy"),
		HTTPPort: ports[0], HTTPSPort: ports[1],
		ACME: &ACME{CA: pb.dir, TrustedRoots: pb.roots},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	if ci := waitCert(t, "dashboard.shop.parent.test", "live", 30*time.Second); ci.Subject != "*.shop.parent.test" {
		t.Errorf("dashboard is covered by %q, want the wildcard", ci.Subject)
	}
	prov.mu.Lock()
	asked := slices.Clone(prov.asked)
	prov.mu.Unlock()
	if len(asked) == 0 {
		t.Fatal("no DNS-01 answer was published")
	}
	for _, a := range asked {
		if a != "parent.test. TXT _acme-challenge.shop.parent.test." {
			t.Errorf("published %q, want only the box's own challenge name in the parent zone", a)
		}
	}
}
