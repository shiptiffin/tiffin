package cloud

import (
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/provider/hetzner/hetznertest"
)

func TestRestrictedWorker(t *testing.T) {
	if os.Getenv("TIFFIN_CLOUD_TEST_PG") != "" {
		t.Skip("creating a login is only safe on the disposable cluster")
	}
	h := newHarness(t)
	owner := h.store
	ctx := t.Context()
	role := fmt.Sprintf("p_worker_%d", dbSeq.Add(1))
	ownerURL := pgBase + owner.Pool.Config().ConnConfig.Database
	workerURL, err := url.Parse(ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	workerURL.User = url.UserPassword(role, "temporary")
	h.exec("create role " + role + " login password 'temporary'")
	if _, err := OpenWorkerPG(ctx, ownerURL); err == nil {
		t.Fatal("accepted owner")
	}
	if _, err := OpenWorkerPG(ctx, workerURL.String()); err == nil {
		t.Fatal("ran before grants")
	}
	for range 2 {
		if err := Migrate(ctx, ownerURL, role); err != nil {
			t.Fatal(err)
		}
	}
	worker, err := OpenWorkerPG(ctx, workerURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(worker.Pool.Close)
	h.w.Store = worker
	h.provisioned("box_p", "worker", ProvisionArgs{})
	if _, err := worker.Sweep(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := worker.Readiness(ctx, "storage", true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := worker.ClaimChallenges(ctx, time.Hour, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.DropOffsite(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.OffsitePurgeDue(ctx, time.Now(), 5); err != nil {
		t.Fatal(err)
	}
	h.exec(`update cloud_boxes set status='deleting' where id='box_p'`)
	jobID := h.enqueue("box_p", "delete_server", hetznertest.Token, DeleteArgs{})
	job, err := worker.Claim(ctx, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("claim: %v, %v", job, err)
	}
	h.w.RunJob(ctx, job)
	if j := h.job(jobID); j.Status != "done" {
		t.Fatalf("restricted deletion: %s", j.text())
	}
	for _, q := range []string{
		"create table public.forbidden (id int)",
		"select * from cloud_customers", "select * from cloud_stripe_events",
		"select email from cloud_boxes", "update cloud_boxes set plan_status='active'",
		"insert into cloud_worker_mail(box_id,kind,key) values ('box_p','stripe_cancel','late')",
		"insert into cloud_worker_readiness(service,healthy) values ('monitor',true)",
		"select nextval('cloud_jobs_id_seq')",
	} {
		if _, err := worker.Pool.Exec(ctx, q); err == nil {
			t.Errorf("permitted %s", q)
		}
	}
}
