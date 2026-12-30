package observe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
)

// certRoutes gives the routes of the box in TestCertAlertSkipsNamesNoLongerServed.
type certRoutes struct{ hosts []string }

var testRoutes = &certRoutes{}

func init() { platform.Register(testRoutes) }

func (*certRoutes) Name() string { return "spy-cert-routes" }

func (c *certRoutes) Routes(context.Context, *platform.Platform) (out []edge.Route, _ error) {
	for _, h := range c.hosts {
		out = append(out, edge.Route{Host: h, Upstream: "127.0.0.1:1"})
	}
	return out, nil
}

type certEdge struct{ platform.EdgeController }

func (certEdge) SetRoutes([]edge.Route) error { return nil }

// After a move to another domain the old names' certificates stay on disk
// and run out there. Only names the box serves are worth an alert.
func TestCertAlertSkipsNamesNoLongerServed(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	db, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	crts := filepath.Join(dir, "certificates", "ca")
	if err := os.MkdirAll(crts, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dashboard.box.test", "*.apps.test", "shop.example.com",
		"gone.apps.test", "gone.example.com", "dashboard.old.test", "shop.old.test"} {
		tpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name},
			NotBefore: time.Now().Add(-89 * 24 * time.Hour), NotAfter: time.Now().Add(10 * time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(crts, name+".crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := &platform.Platform{DB: db, Domain: "box.test", Edge: certEdge{}}
	p.Reach.AppsDomain = "apps.test"
	a := &Alerter{Platform: p, CertDir: dir}
	if _, err := a.certs(ctx, Rule{Threshold: 72}); err == nil {
		t.Fatal("judged before the routes were loaded: a firing alert would resolve on every restart")
	}
	testRoutes.hosts = []string{"shop.example.com"}
	defer func() { testRoutes.hosts = nil }()
	if err := p.RefreshRoutes(ctx); err != nil {
		t.Fatal(err)
	}
	served := []string{"*.apps.test", "dashboard.box.test", "shop.example.com"}
	for _, c := range []struct {
		what  string
		until time.Time
		want  []string
	}{
		{"moving", time.Time{}, append([]string{"dashboard.old.test", "shop.old.test"}, served...)},
		{"moved", time.Now().Add(-time.Hour), served},
	} {
		if err := platform.SaveBoxDomain(ctx, db, platform.BoxDomain{Domain: "box.test", Previous: "old.test", PreviousUntil: c.until}); err != nil {
			t.Fatal(err)
		}
		fs, err := a.certs(ctx, Rule{Threshold: 72})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range fs {
			if !f.Bad {
				t.Errorf("%s: %s expires in 10 hours and is fine?", c.what, f.Subject)
			}
			got = append(got, f.Subject)
		}
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: judged %v, want %v", c.what, got, c.want)
		}
	}
}
