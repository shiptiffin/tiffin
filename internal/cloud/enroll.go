package cloud

// A server the customer already has, at any provider, becomes their managed
// box by enrolling itself: it asks shiptiffin.com with a one-time code, and
// this job gives it a name and a licence. Nothing is made, connected to or
// deleted: the worker never holds a way into the server, and has no key for
// its provider. The address the name points at is the one the server asked
// from (the website saw it; the worker can't learn it any other way), so
// unlike a server made by provision it is taken on the website's word. It
// is fixed for the enrolment all the same: a later write to the row fails
// the address check (AddrMAC) like any other.

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/shiptiffin/tiffin/internal/licence"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// OwnProvider marks a box on a server the customer brought.
const OwnProvider = "own"

// EnrollArgs is what the customer's server asked for.
type EnrollArgs struct {
	Name string `json:"name"`
	// IP is the public IPv4 address the server asked from.
	IP string `json:"ip"`
	// OwnerName is the name on the customer's ShipTiffin account, if it has a real one.
	OwnerName string `json:"ownerName,omitempty"`
}

// PublicIPv4 reports whether s is an IPv4 address the internet can reach:
// the only kind a shiptiffin.app name is pointed at.
func PublicIPv4(s string) error {
	ip, err := netip.ParseAddr(s)
	switch {
	case err != nil || !ip.Is4():
		return errors.New("not an IPv4 address")
	case !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast():
		return errors.New("not a public address")
	}
	for _, block := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return errors.New("not a public address")
		}
	}
	return nil
}

func (w *Worker) enroll(ctx context.Context, job *Job, box *Box, a EnrollArgs, progress func(string)) (err error) {
	var (
		started bool
		gen     int64
	)
	defer func() {
		if err == nil || ctx.Err() != nil {
			return // a lost lease or a shutdown: the sweep fails the enrolment
		}
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		progress("Stopped: " + firstLine(err.Error()))
		if !started {
			if box.Status == "provisioning" && box.ReadyAt == nil {
				_ = w.Store.SetStatus(bg, job.Lease, box.ID, "failed")
			}
			return
		}
		_ = w.Store.SetEnrollConfig(bg, job.Lease, box.ID, "")
		if ok, ferr := w.Store.FailSetup(bg, job.Lease, box.ID, gen); ferr != nil || !ok {
			return
		}
		// The name may point at the server already; it comes back with the next try.
		if w.DNS.Remove(bg, box.Name) == nil {
			_ = w.Store.SetDNS(bg, job.Lease, box.ID, "removed")
		}
	}()
	if err := ValidName(a.Name); err != nil {
		return fmt.Errorf("box name %q: %w", a.Name, err)
	}
	switch {
	case box.Name != a.Name:
		return fmt.Errorf("the job is for %s but the box is named %s", a.Name, box.Name)
	case box.Provider != OwnProvider:
		return errors.New("this box is not on a server of your own")
	case box.Killed:
		return errors.New("this box was turned off by the abuse kill switch")
	case !extrasOn(box):
		return errors.New("the box's first payment hasn't gone through, or its subscription isn't active")
	case box.Status != "provisioning" && box.Status != "paid" && box.Status != "failed":
		return fmt.Errorf("the box is %s; a server enrolls only for a new box", box.Status)
	case box.ReadyAt != nil || box.InstalledAt != nil:
		return errors.New("this box was set up before; it is not set up again")
	case a.IP != box.EnrollIP:
		return errors.New("another server asked for this box since")
	}
	if err := PublicIPv4(a.IP); err != nil {
		return fmt.Errorf("the server's address %s: %w", a.IP, err)
	}
	if gen, err = w.Store.NextGeneration(ctx, job.Lease, box.ID); err != nil {
		return err
	}
	box.Generation, started = gen, true
	if err := w.Store.SetStatus(ctx, job.Lease, box.ID, "provisioning"); err != nil {
		return err
	}
	if err := w.Store.SetServer(ctx, job.Lease, box.ID, ServerInfo{IPv4: a.IP, MAC: AddrMAC(w.SealKey, box.ID, a.Name, a.IP, "", gen)}); err != nil {
		return err
	}

	domain := w.DNS.Domain(a.Name)
	tok, err := licence.Sign(w.Licence, licence.Licence{BoxID: box.ID, Name: a.Name, Domain: domain, Issued: w.Now().Unix(), Gen: gen})
	if err != nil {
		return err
	}
	raw, err := json.Marshal(platform.ManagedConfig{ControlPlane: w.ControlURL, BoxID: box.ID, Licence: tok,
		PublicKey: licence.PublicKeyText(w.Licence.Public().(ed25519.PublicKey)), OwnerName: tokens.CleanName(a.OwnerName)})
	if err != nil {
		return err
	}

	progress("Pointing " + domain + " at " + a.IP)
	// The intent first, as in a setup: records a failed publish leaves are known to exist.
	if err := w.Store.SetDNS(ctx, job.Lease, box.ID, "pending"); err != nil {
		return err
	}
	if err := w.DNS.Set(ctx, a.Name, a.IP, ""); err != nil {
		return fmt.Errorf("set the DNS records: %w", err)
	}
	if err := w.Store.SetDNS(ctx, job.Lease, box.ID, "live"); err != nil {
		return err
	}
	// The licence last: the server installs only once its name is in place.
	if err := w.Store.SetEnrollConfig(ctx, job.Lease, box.ID, string(raw)); err != nil {
		return err
	}
	if err := w.Store.SetStatus(ctx, job.Lease, box.ID, "cert_pending"); err != nil {
		return err
	}
	progress("Your server has its name and licence. It is ready when https://dashboard." + domain + " answers (we check every minute)")
	return nil
}
