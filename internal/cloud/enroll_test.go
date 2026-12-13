package cloud

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/licence"
	"github.com/shiptiffin/tiffin/internal/platform"
)

const ownIP = "5.161.20.7"

// ownBox adds a paid box whose server (the customer's own) asked to enroll from ip.
func (h *harness) ownBox(id, name, ip string) {
	h.exec(`insert into cloud_boxes (id, user_id, email, name, status, plan_status, first_paid_at, provider, enroll_ip)
		values ($1, 'u1', 'sam@example.com', $2, 'provisioning', 'active', now(), 'own', $3)`, id, name, ip)
}

func TestEnrollEndToEnd(t *testing.T) {
	h := newHarness(t)
	h.ownBox("box_e1", "shop", ownIP)
	id := h.enqueue("box_e1", "enroll", "", EnrollArgs{Name: "shop", IP: ownIP, OwnerName: "Sam Lee"})
	h.runNext()
	if j := h.job(id); j.Status != "done" || !strings.Contains(j.text(), "Pointing shop.shiptiffin.app at "+ownIP) {
		t.Fatalf("job: %s", j.text())
	}
	b := h.box("box_e1")
	if b.Status != "cert_pending" || b.IPv4 != ownIP || b.IPv6 != "" || b.DNSState != "live" || b.Generation != 1 || b.ServerID != 0 || b.InstalledAt != nil {
		t.Fatalf("box %+v", b)
	}
	// Only the name: nothing was made at Hetzner, nothing was connected to.
	if servers, volumes, firewalls, keys := h.hz.Count(); servers+volumes+firewalls+keys != 0 || len(h.connect) != 0 || len(h.opts) != 0 {
		t.Fatalf("the worker reached for the server: %v", h.connect)
	}
	if n := h.num(`select count(*) from cloud_hetzner_calls where box_id = 'box_e1'`); n != 0 {
		t.Fatalf("%d Hetzner calls", n)
	}
	for _, name := range []string{"shop.shiptiffin.app", "*.shop.shiptiffin.app"} {
		if got := h.cf.Records(name); !slices.Equal(got, []string{"A " + ownIP}) {
			t.Fatalf("%s: %v", name, got)
		}
	}
	// What the server fetches: a licence for this box, name and setup.
	var mc platform.ManagedConfig
	if err := json.Unmarshal([]byte(h.str(`select enroll_config from cloud_boxes where id = 'box_e1'`)), &mc); err != nil {
		t.Fatal(err)
	}
	pub, err := licence.ParsePublicKey(mc.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	l, err := licence.Verify(pub, mc.Licence)
	if err != nil || l.BoxID != "box_e1" || l.Name != "shop" || l.Domain != "shop.shiptiffin.app" || l.Gen != 1 {
		t.Fatalf("licence %+v %v", l, err)
	}
	if mc.ControlPlane != "https://shiptiffin.com" || mc.BoxID != "box_e1" || mc.OwnerName != "Sam Lee" {
		t.Fatalf("config %+v", mc)
	}
	// Ready once its dashboard answers, like any box.
	h.w.CheckCertificates(context.Background())
	if b := h.box("box_e1"); b.Status != "active" || b.ReadyAt == nil {
		t.Fatalf("box %+v", b)
	}
	// Its address is fixed for the enrolment: a row someone repointed is not published.
	h.exec(`update cloud_boxes set last_heartbeat_at = now(), ipv4 = '5.161.20.99', dns_state = 'parked' where id = 'box_e1'`)
	_ = h.w.DNS.Remove(context.Background(), "shop")
	jid := h.enqueue("box_e1", "dns_set", "", DNSArgs{Reason: "heartbeat", Gen: 1})
	h.runNext()
	if h.cf.Count() != 0 || !strings.Contains(h.job(jid).text(), "don't check out") {
		t.Fatalf("pointed at another address: %s", h.job(jid).text())
	}
	h.exec(`update cloud_boxes set ipv4 = $1 where id = 'box_e1'`, ownIP)
	h.enqueue("box_e1", "dns_set", "", DNSArgs{Reason: "heartbeat", Gen: 1})
	h.runNext()
	if got := h.cf.Records("shop.shiptiffin.app"); !slices.Equal(got, []string{"A " + ownIP}) {
		t.Fatalf("restored: %v", got)
	}
}

func TestEnrollRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		setup string
		args  EnrollArgs
		want  string
	}{
		"a server we made":        {`update cloud_boxes set provider = 'hetzner'`, EnrollArgs{Name: "shop", IP: ownIP}, "not on a server of your own"},
		"unpaid":                  {`update cloud_boxes set first_paid_at = null`, EnrollArgs{Name: "shop", IP: ownIP}, "payment"},
		"ended":                   {`update cloud_boxes set plan_status = 'canceled'`, EnrollArgs{Name: "shop", IP: ownIP}, "subscription"},
		"killed":                  {`update cloud_boxes set killed_at = now()`, EnrollArgs{Name: "shop", IP: ownIP}, "kill switch"},
		"running":                 {`update cloud_boxes set status = 'active', ready_at = now()`, EnrollArgs{Name: "shop", IP: ownIP}, "active"},
		"set up before":           {`update cloud_boxes set ready_at = now()`, EnrollArgs{Name: "shop", IP: ownIP}, "set up before"},
		"another name":            {``, EnrollArgs{Name: "cafe", IP: ownIP}, "named shop"},
		"an address it never saw": {``, EnrollArgs{Name: "shop", IP: "5.161.20.8"}, "another server asked"},
		"a private address":       {`update cloud_boxes set enroll_ip = '10.0.0.5'`, EnrollArgs{Name: "shop", IP: "10.0.0.5"}, "not a public address"},
		"IPv6":                    {`update cloud_boxes set enroll_ip = '2a01:4f8::1'`, EnrollArgs{Name: "shop", IP: "2a01:4f8::1"}, "not an IPv4 address"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.ownBox("box_e2", "shop", ownIP)
			if tc.setup != "" {
				h.exec(tc.setup + ` where id = 'box_e2'`)
			}
			was := h.box("box_e2")
			id := h.enqueue("box_e2", "enroll", "", tc.args)
			h.runNext()
			if j := h.job(id); j.Status != "failed" || !strings.Contains(j.text(), tc.want) {
				t.Fatalf("job: %s", j.text())
			}
			b := h.box("box_e2")
			if h.cf.Count() != 0 || b.Generation != 0 || h.str(`select enroll_config from cloud_boxes where id = 'box_e2'`) != "" {
				t.Fatalf("something was issued: %+v", b)
			}
			// A box that was waiting for this stops waiting; a running one is left alone.
			if want := map[bool]string{true: "failed", false: was.Status}[was.Status == "provisioning" && was.ReadyAt == nil]; b.Status != want {
				t.Fatalf("status %s, want %s", b.Status, want)
			}
		})
	}
}

// A publish that fails leaves nothing behind, and the next try starts over
// with a new licence (the earlier one's generation is revoked).
func TestEnrollFailsCleanlyAndRetries(t *testing.T) {
	h := newHarness(t)
	h.ownBox("box_e3", "shop", ownIP)
	h.cf.SetFault(func(method, _ string) bool { return method == "POST" })
	id := h.enqueue("box_e3", "enroll", "", EnrollArgs{Name: "shop", IP: ownIP})
	h.runNext()
	if j := h.job(id); j.Status != "failed" || !strings.Contains(j.text(), "DNS") {
		t.Fatalf("job: %s", j.text())
	}
	if b := h.box("box_e3"); b.Status != "failed" || h.cf.Count() != 0 || h.str(`select enroll_config from cloud_boxes where id = 'box_e3'`) != "" {
		t.Fatalf("left behind: %+v, %d records", b, h.cf.Count())
	}
	h.cf.SetFault(nil)
	// Run again, from another server this time.
	h.exec(`update cloud_boxes set status = 'provisioning', enroll_ip = '5.161.20.9' where id = 'box_e3'`)
	id = h.enqueue("box_e3", "enroll", "", EnrollArgs{Name: "shop", IP: "5.161.20.9"})
	h.runNext()
	if j := h.job(id); j.Status != "done" {
		t.Fatalf("job: %s", j.text())
	}
	if b := h.box("box_e3"); b.Status != "cert_pending" || b.Generation != 2 || b.IPv4 != "5.161.20.9" {
		t.Fatalf("box %+v", b)
	}
	if got := h.cf.Records("shop.shiptiffin.app"); !slices.Equal(got, []string{"A 5.161.20.9"}) {
		t.Fatalf("records: %v", got)
	}
}

func TestPublicIPv4(t *testing.T) {
	for _, ok := range []string{"5.161.20.7", "8.8.8.8", "203.0.114.1", "100.63.255.255", "172.32.0.1"} {
		if err := PublicIPv4(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "shop", "10.1.2.3", "172.16.0.1", "192.168.1.1", "127.0.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255",
		"203.0.113.5", "198.51.100.7", "192.0.2.1", "198.18.0.1", "2a01:4f8::1", "::ffff:5.161.20.7", "5.161.20.7/32", "5.161.20.7:80"} {
		if PublicIPv4(bad) == nil {
			t.Errorf("%s passes", bad)
		}
	}
}

// A worker that stops mid-enrolment: the enrolment fails (the customer runs
// the command again), and no Hetzner clean-up is queued for a server we never made.
func TestSweepFailsAStaleEnrolment(t *testing.T) {
	h := newHarness(t)
	h.ownBox("box_e4", "shop", ownIP)
	h.exec(`update cloud_boxes set enroll_config = '{}' where id = 'box_e4'`)
	id := h.enqueue("box_e4", "enroll", "", EnrollArgs{Name: "shop", IP: ownIP})
	h.exec(`update cloud_jobs set status = 'running', lease_until = now() - interval '1 second' where id = $1`, id)
	if _, err := h.store.Sweep(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if j := h.job(id); j.Status != "failed" {
		t.Fatalf("job: %+v", j)
	}
	if b := h.box("box_e4"); b.Status != "failed" || h.str(`select enroll_config from cloud_boxes where id = 'box_e4'`) != "" {
		t.Fatalf("box %+v", b)
	}
	if n := h.num(`select count(*) from cloud_jobs where box_id = 'box_e4' and kind <> 'enroll'`); n != 0 {
		t.Fatalf("%d other jobs queued", n)
	}
}
