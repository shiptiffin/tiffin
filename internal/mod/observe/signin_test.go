package observe

import (
	"fmt"
	"testing"
)

func TestFailedSignInsAreIssuesOfTheirProject(t *testing.T) {
	m := problemModule(t)
	line := func(unit, msg string) {
		rec, _, ok := journalRecord([]byte(fmt.Sprintf(`{"__REALTIME_TIMESTAMP":"1727900000000000","PRIORITY":"6","_SYSTEMD_UNIT":%q,"MESSAGE":%q}`, unit, msg)))
		if !ok {
			t.Fatal(msg)
		}
		m.signInProblem(rec)
	}
	failed := `{"level":"error","msg":"Sign-in with Google failed: the provider refused the keys or the redirect address","project":"shop","problem":"google:invalid_code","code":"invalid_code","detail":"invalid_client","host":"shop.example.com"}`
	line(authUnit, failed)
	line(authUnit, failed)
	line(authUnit, `{"level":"warn","msg":"A link from an email failed: the link had expired","project":"shop","problem":"link:expired_token","code":"expired_token"}`)
	line(authUnit, `{"level":"error","msg":"auth request failed","project":"blog","path":"/api/auth/get-session","err":"Error: boom"}`)
	// Not problems of a project: the library's own lines, a passing warning,
	// the box itself, another service naming a project.
	line(authUnit, `{"level":"error","msg":"Invalid password","project":"shop","source":"better-auth"}`)
	line(authUnit, `{"level":"warn","msg":"postgres connection error","project":"shop"}`)
	line(authUnit, `{"level":"error","msg":"auth config reload failed"}`)
	line(authUnit, `{"level":"error","msg":"x","project":"(sign-in callback)"}`)
	line("other.service", failed)

	got := map[string]Issue{}
	for _, is := range issues(t, m) {
		got[is.Project+": "+is.Title] = is
	}
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	g := got["shop: Sign-in with Google failed: the provider refused the keys or the redirect address"]
	if g.Count != 2 || g.Level != "error" || g.Platform != "sign-in" {
		t.Fatalf("%+v", g)
	}
	if l := got["shop: A link from an email failed: the link had expired"]; l.Level != "warning" {
		t.Fatalf("%+v", l)
	}
	if b := got["blog: auth request failed"]; b.Culprit != "/api/auth/get-session" {
		t.Fatalf("%+v", b)
	}
}
