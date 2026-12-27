package observe

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/platform"
)

func problemModule(t *testing.T) *Module {
	t.Helper()
	st, err := OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Module{p: &platform.Platform{}, store: st, batch: &LogBatcher{V: &Victoria{}}}
}

func issues(t *testing.T, m *Module) []Issue {
	t.Helper()
	m.flushProblems(context.Background())
	is, err := m.store.ListIssues(context.Background(), IssueFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return is
}

// feed runs log lines through one app's log file, as the tailer does.
func feed(m *Module, env string, lines ...string) {
	e := &logErrors{m: m, l: AppLog{Project: "shop", App: "web", Env: env, Deploy: "dep_1"}}
	for _, l := range lines {
		stream := "stdout"
		if s, ok := strings.CutPrefix(l, "ERR "); ok {
			stream, l = "stderr", s
		}
		e.add(appLogRecord([]byte(fmt.Sprintf(`{"log":%q,"stream":%q,"time":"2026-12-22T20:28:05.1Z"}`, l+"\n", stream)), e.l))
	}
	e.mu.Lock()
	e.end()
	e.mu.Unlock()
}

func TestLogErrorsBecomeIssues(t *testing.T) {
	m := problemModule(t)
	feed(m, "prod",
		"ERR ai: diagnosis failed its check: number 1.5 is not in the input",
		"▲ Next.js 16.5.0",
		"ERR ai: diagnosis failed its check: number -14.4 is not in the input",
		"ERR 21:09:46 [ERROR] PostgresError: server shutting down",
		"ERR     at Query.run (/app/src/db.ts:12:9)",
		"ERR     at node:internal/process:1:1",
		"ERR 21:10:46 [ERROR] PostgresError: server shutting down",
	)
	got := map[string]Issue{}
	for _, i := range issues(t, m) {
		got[i.Title] = i
	}
	if len(got) != 2 {
		t.Fatalf("issues: %+v", got)
	}
	for title, i := range got {
		if i.Count != 2 || i.Platform != "log" || i.Level != "error" || i.Project != "shop" {
			t.Errorf("%s: %+v", title, i)
		}
	}
	for _, i := range got {
		if strings.Contains(i.Title, "Postgres") {
			d, err := m.store.GetIssue(context.Background(), i.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Events) == 0 || i.Title != "[ERROR] PostgresError: server shutting down" || !strings.Contains(d.Events[len(d.Events)-1].Event.Detail+d.Events[0].Event.Detail, "db.ts:12:9") {
				t.Fatalf("the stack is not with the error: %+v", d)
			}
		}
	}
}

func TestReadMoreBelongsToTheErrorBefore(t *testing.T) {
	m := problemModule(t)
	feed(m, "prod",
		"ERR Error: Dynamic server usage failed on /prices",
		"ERR Read more: https://nextjs.org/docs/messages/dynamic-server-error",
	)
	is := issues(t, m)
	if len(is) != 1 || is[0].Title != "Error: Dynamic server usage failed on /prices" {
		t.Fatalf("%+v", is)
	}
	d, err := m.store.GetIssue(context.Background(), is[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Events) != 1 || !strings.Contains(d.Events[0].Event.Detail, "dynamic-server-error") {
		t.Fatalf("the link is not with the error: %+v", d)
	}
}

func TestLogNoiseIsNotAnIssue(t *testing.T) {
	m := problemModule(t)
	feed(m, "prod",
		"ERR Error: The Server Reference ID did not match the expected format",
		"ERR 10:00:00 [WARN] [router] No API Route handler exists for the method GET",
		"ERR Error: aborted",
		`ERR error: script "start" was terminated by signal SIGTERM (Polite quit request)`,
		"Compiled with 0 errors",
		"GET /error-codes 200",
		"ERR (node:1) DeprecationWarning: something failed",
		"",
	)
	// Next.js says a bot's made-up Server Action in two lines and a stack.
	feed(m, "prod",
		`ERR Error: Failed to find Server Action "x". This request might be from an older or newer deployment.`,
		"ERR Read more: https://nextjs.org/docs/messages/failed-to-find-server-action",
		"ERR     at l (/app/node_modules/next/dist/compiled/next-server/app-page-turbo.runtime.prod.js:3:149)",
	)
	feed(m, "pr-12", "ERR TypeError: x is undefined") // a preview
	if is := issues(t, m); len(is) != 0 {
		t.Fatalf("noise became issues: %+v", is)
	}
}

func TestFailedRequestsBecomeIssues(t *testing.T) {
	m := problemModule(t)
	site := edgelog.Site{Project: "shop", App: "web"}
	hit := func(method, path string, status int, box string) {
		m.edgeProblem(context.Background(), site, &edgelog.Entry{Time: time.Now(), Method: method, Status: status, BoxError: box}, path)
	}
	hit("POST", "/api/ai/diagnosis", 502, "") // the app's own 502
	for _, z := range []string{"14201", "07077", "08260"} {
		hit("GET", "/zip/"+z, 500, "")
		hit("GET", "/zip/"+z, 502, "no-answer") // the app crashed: one issue whatever the page
	}
	hit("GET", "/montana/storms/2026-10-11", 502, "no-answer")
	hit("GET", "/montana/", 503, "overloaded") // a crowd: one issue whatever the page
	hit("POST", "/order", 503, "overloaded")
	hit("GET", "/xmlrpc.php", 500, "")
	hit("GET", "/_tiffin/hooks/stripe", 500, "")
	want := map[string]int64{"POST /api/ai/diagnosis answered 502": 1, "GET /zip/* answered 500": 3, "The app stopped answering": 4,
		"The app had more requests at once than it takes, so some visitors got the busy page": 2}
	is := issues(t, m)
	for _, i := range is {
		if want[i.Title] != i.Count {
			t.Errorf("%s: count %d, want %d", i.Title, i.Count, want[i.Title])
		}
	}
	if len(is) != len(want) {
		t.Fatalf("%d issues, want %d: %+v", len(is), len(want), is)
	}
}

func TestSolvedProblemComesBack(t *testing.T) {
	m, ctx := problemModule(t), context.Background()
	pr := platform.Problem{Project: "shop", Source: "deploy", Group: "deploy", Title: "A deploy failed", At: time.Now()}
	m.RecordProblem(ctx, m.p, pr)
	if is := issues(t, m); len(is) != 1 || is[0].Status != "unresolved" {
		t.Fatalf("%+v", is)
	}
	m.ProblemSolved(ctx, m.p, pr)
	if is := issues(t, m); is[0].Status != "resolved" {
		t.Fatalf("%+v", is)
	}
	m.RecordProblem(ctx, m.p, pr)
	if is := issues(t, m); len(is) != 1 || is[0].Status != "unresolved" || is[0].Count != 2 {
		t.Fatalf("%+v", is)
	}
}

func TestProblemsAreBounded(t *testing.T) {
	m, ctx := problemModule(t), context.Background()
	for i := range maxPending + 100 {
		m.RecordProblem(ctx, m.p, platform.Problem{Project: "shop", Source: "log", Group: fmt.Sprint("g", i), Title: "x", At: time.Now()})
	}
	m.flushProblems(ctx)
	m.RecordProblem(ctx, m.p, platform.Problem{Project: "shop", Source: "log", Group: "one more", Title: "x", At: time.Now()})
	m.RecordProblem(ctx, m.p, platform.Problem{Project: "shop", Source: "log", Group: "g1", Title: "x", At: time.Now()})
	m.flushProblems(ctx)
	var n, c int
	_ = m.store.db.QueryRow(`SELECT COUNT(*), MAX(count) FROM issues`).Scan(&n, &c)
	if n != maxIssues || c != 2 {
		t.Fatalf("%d issues (want %d), highest count %d (want 2)", n, maxIssues, c)
	}
}

func TestRoutePattern(t *testing.T) {
	for in, want := range map[string]string{"/": "/", "/zip/14201": "/zip/*", "/api/v1/users/42": "/api/v1/users/*",
		"/manning-christmas-k24u/live": "/*/live", "/pricing": "/pricing"} {
		if got := RoutePattern(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
