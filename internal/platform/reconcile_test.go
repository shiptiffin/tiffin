package platform

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/state"
)

// A failed resource makes the box status not ok, with what to run.
func TestResourceCheckReportsFailures(t *testing.T) {
	ctx := context.Background()
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := &Platform{DB: db}
	c := &change.Change{ID: "chg_1", Project: "shop", Version: 1, At: time.Now(),
		Plan: change.Plan{Project: "shop", Ops: []change.Op{{Action: change.Create, Address: "env/shared", After: json.RawMessage(`{"vars":{"A":"1"}}`)}}}}
	if err := db.Commit(ctx, c); err != nil {
		t.Fatal(err)
	}
	_ = db.SetResourceStatus(ctx, "shop", "env/shared", StateReady, "")
	if c := p.resourceCheck(ctx); !c.OK {
		t.Fatalf("ready: %+v", c)
	}
	_ = db.SetResourceStatus(ctx, "shop", "app/web", StateFailed, "instance tf.shop.web.prod.3 exited with code 1\nlast lines")
	got := p.resourceCheck(ctx)
	if got.OK || !strings.Contains(got.Detail, "shop app/web (instance tf.shop.web.prod.3 exited with code 1)") || !strings.Contains(got.Detail, "tiffin projects get shop") {
		t.Fatalf("failed: %+v", got)
	}
}

// A destroyed project whose deletion failed has no resources left, only
// the failed status: the check still reports it.
func TestResourceCheckReportsFailedDeletions(t *testing.T) {
	ctx := context.Background()
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := &Platform{DB: db}
	_ = db.SetResourceStatus(ctx, "gone", "service/postgres", StateFailed, "snapshot the database: disk full")
	got := p.resourceCheck(ctx)
	if got.OK || !strings.Contains(got.Detail, "gone service/postgres (snapshot the database: disk full)") {
		t.Fatalf("failed deletion not reported: %+v", got)
	}
}

// A secret has nothing to converge, so it must not keep a status: an import
// marks every resource pending, and a pending secret nothing ever settled
// kept the import waiting 15 minutes for a project that was long converged.
func TestConvergeSettlesSecretStatuses(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sec, err := OpenSecrets(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	p := &Platform{DB: db, Engine: change.NewEngine(db), Secrets: sec, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	c := &change.Change{ID: "chg_1", Project: "shop", Version: 1, At: time.Now(),
		Plan: change.Plan{Project: "shop", Ops: []change.Op{{Action: change.Create, Address: "env/shared", After: json.RawMessage(`{"vars":{"A":"1"}}`)}}}}
	if err := db.Commit(ctx, c); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"one", "two"} {
		if _, err := p.SetSecrets(ctx, "shop", map[string]string{"GREETING": v, "OTHER": "x"}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	// What an import leaves: every resource pending, plus a stale row.
	for _, addr := range []string{"env/shared", "secret/GREETING", "secret/OTHER", "secret/GONE"} {
		_ = db.SetResourceStatus(ctx, "shop", addr, StatePending, "imported; converging")
	}
	newReconciler(p).converge(ctx, "shop")
	st, _ := db.ResourceStatuses(ctx, "shop")
	if len(st) != 1 || st["env/shared"].State != StateReady {
		t.Fatalf("after converge: %+v", st)
	}

	// Deleting a secret that still had a row drops the row too.
	plan, err := p.PlanSecrets(ctx, "shop", nil, []string{"OTHER"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Engine.Apply(ctx, change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "system"}}); err != nil {
		t.Fatal(err)
	}
	_ = db.SetResourceStatus(ctx, "shop", "secret/OTHER", StatePending, "")
	newReconciler(p).converge(ctx, "shop")
	if st, _ = db.ResourceStatuses(ctx, "shop"); len(st) != 1 {
		t.Fatalf("after deleting a secret: %+v", st)
	}
}

// holdSpy applies "readonly" holds the way the box does: while one holds,
// the project's database refuses writes.
type holdSpy struct{}

var held = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

func (holdSpy) Name() string    { return "spy-readonly" }
func (holdSpy) Order() int      { return 5 }
func (holdSpy) Kinds() []string { return []string{change.KindReadOnly} }
func (holdSpy) Reconcile(_ context.Context, _ *Platform, project, _ string, spec json.RawMessage) error {
	held.Lock()
	defer held.Unlock()
	held.m[project] = spec != nil
	return nil
}

func init() { Register(holdSpy{}) }

// Lifting a read-only hold must come before the services that write to the
// database converge, and a resource that failed is tried again on its own
// (backing off) until it converges.
func TestConvergeLiftsHoldFirstAndRetriesFailures(t *testing.T) {
	ctx := context.Background()
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := &Platform{DB: db, Engine: change.NewEngine(db), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	spies.mu.Lock()
	spies.calls = nil
	spies.fail = func(project, address string) error {
		held.Lock()
		defer held.Unlock()
		if held.m[project] {
			return errors.New("cannot execute CREATE SCHEMA in a read-only transaction")
		}
		return nil
	}
	spies.mu.Unlock()
	defer func() { spies.mu.Lock(); spies.fail = nil; spies.mu.Unlock() }()

	apply := func(ops ...change.Op) {
		t.Helper()
		plan, err := p.Engine.PlanEdit(ctx, "held", func(cur map[string]change.Resource) (map[string]change.Resource, error) {
			return change.ApplyOps(cur, ops), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Engine.Apply(ctx, change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "system"}}); err != nil {
			t.Fatal(err)
		}
	}
	r := newReconciler(p)
	now := time.Now()
	r.now = func() time.Time { return now }
	apply(change.Op{Action: change.Create, Address: "service/postgres", After: json.RawMessage(`{}`)},
		change.Op{Action: change.Create, Address: "service/auth", After: json.RawMessage(`{}`)},
		change.Op{Action: change.Create, Address: change.KindReadOnly, After: json.RawMessage(`{"reason":"limit"}`)})
	r.converge(ctx, "held")
	if st, _ := db.ResourceStatuses(ctx, "held"); st["service/postgres"].State != StateReady || st[change.KindReadOnly].State != StateReady {
		t.Fatalf("holding: %+v", st)
	}
	// Converging while held (another change, a restart) fails the services...
	r.converge(ctx, "held")
	if st, _ := db.ResourceStatuses(ctx, "held"); st["service/postgres"].State != StateFailed || st["service/auth"].State != StateFailed {
		t.Fatalf("converged while held: %+v", st)
	}
	if len(p.Failed(ctx, "held")) != 2 {
		t.Fatalf("Failed = %v", p.Failed(ctx, "held"))
	}
	// ...and is tried again after a backoff, not before.
	r.queueDue()
	if r.queue["held"] {
		t.Fatal("retried at once")
	}
	now = now.Add(retryBase)
	r.queueDue()
	if !r.queue["held"] {
		t.Fatal("not retried after the backoff")
	}
	delete(r.queue, "held")
	r.converge(ctx, "held") // still held: fails again, waits twice as long
	now = now.Add(retryBase)
	if r.queueDue(); r.queue["held"] {
		t.Fatal("backoff did not grow")
	}

	// Lifting the hold converges the services in the same pass.
	apply(change.Op{Action: change.Delete, Address: change.KindReadOnly})
	r.converge(ctx, "held")
	st, _ := db.ResourceStatuses(ctx, "held")
	if st["service/postgres"].State != StateReady || st["service/auth"].State != StateReady {
		t.Fatalf("after lifting: %+v", st)
	}
	if _, ok := st[change.KindReadOnly]; ok {
		t.Fatalf("hold status left: %+v", st)
	}
	if _, ok := r.retry["held"]; ok {
		t.Fatal("a converged project keeps retrying")
	}
}

// A project made before Database, KV, Files, Email and Analytics were always
// there gets them on its next converge, as a change by the system; a plan
// that would take one away is refused.
func TestConvergeAddsAlwaysOnParts(t *testing.T) {
	ctx := context.Background()
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := &Platform{DB: db, Engine: change.NewEngine(db), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	c := &change.Change{ID: "chg_1", Project: "shop", Version: 1, At: time.Now(),
		Plan: change.Plan{Project: "shop", Ops: []change.Op{{Action: change.Create, Address: change.KindProject, After: json.RawMessage(`{}`)}}}}
	if err := db.Commit(ctx, c); err != nil {
		t.Fatal(err)
	}
	newReconciler(p).converge(ctx, "shop")
	_, res, _ := db.Load(ctx, "shop")
	if missing := change.AlwaysOnMissing(res); len(missing) != 0 || len(res) != 7 {
		t.Fatalf("after converge: missing %v, %d resources", missing, len(res))
	}
	cs, _ := db.ListChanges(ctx, change.ListFilter{Project: "shop"})
	if len(cs) != 2 || cs[0].Actor.Kind != "system" || !strings.Contains(cs[0].Intent, "Every project has") {
		t.Fatalf("changes: %+v", cs[0])
	}
	delete(res, "service/postgres")
	var pe *change.PreconditionError
	if err := p.CheckPlan(ctx, "shop", res); !errors.As(err, &pe) {
		t.Fatalf("a plan without the database: %v", err)
	}
}

type appHealthSpy struct{}
type onAppReconcile struct{}

func (appHealthSpy) Name() string    { return "spy-app-health" }
func (appHealthSpy) Kinds() []string { return []string{change.KindApp} }
func (appHealthSpy) Reconcile(ctx context.Context, _ *Platform, project, _ string, _ json.RawMessage) error {
	if f, ok := ctx.Value(onAppReconcile{}).(func(context.Context, string)); ok {
		f(ctx, project)
	}
	return nil
}

func init() { Register(appHealthSpy{}) }

func TestReconcileHealthWaitLetsAnotherProjectProgress(t *testing.T) {
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := &Platform{DB: db, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	p.rec = newReconciler(p)
	for _, project := range []string{"slow", "fast", "third"} {
		c := &change.Change{ID: "chg_" + project, Project: project, Version: 1, At: time.Now(),
			Plan: change.Plan{Project: project, Ops: []change.Op{{Action: change.Create, Address: "app/web", After: json.RawMessage(`{}`)}}}}
		if err := db.Commit(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	entered := make(chan string, 10)
	ready := make(chan struct{})
	first := true
	ctx, cancel := context.WithCancel(context.Background())
	ctx = context.WithValue(ctx, onAppReconcile{}, func(ctx context.Context, project string) {
		entered <- project
		if project == "slow" && first {
			first = false
			WaitForAppHealth(ctx, project, func() {
				select {
				case <-ready:
				case <-ctx.Done():
				}
			})
			entered <- "promote"
		}
	})
	done := make(chan struct{})
	go func() { p.rec.run(ctx); close(done) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("workers did not stop")
		}
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-entered:
			if got != want {
				t.Fatalf("expected %s, got %s", want, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("did not see " + want)
		}
	}
	p.ReconcileProject("slow")
	expect("slow")
	for range 10 {
		p.ReconcileProject("slow")
	}
	p.ReconcileProject("fast")
	expect("fast")
	p.ReconcileProject("third")
	expect("third")
	close(ready)
	expect("promote")
	expect("slow")
}

// The scheduler can cancel a queued writer even if another project is
// still running. A callback for a different project cannot release it.
func TestReconcileWriterCancellation(t *testing.T) {
	r := newReconciler(nil)
	r.writer <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.converge(ctx, "waiting")
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled project blocked on the writer")
	}
	ctx = context.WithValue(context.Background(), appWaitKey{}, appWait{"one", r.writer})
	for _, project := range []string{"two", "one"} {
		WaitForAppHealth(ctx, project, func() {
			if unlocked := len(r.writer) == 0; unlocked != (project == "one") {
				t.Fatalf("wrong project was allowed to yield writer: %s", project)
			}
		})
	}
	if len(r.writer) != 1 {
		t.Fatal("resumed without writer")
	}
}
