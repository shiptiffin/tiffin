package observe

import (
	"context"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/platform"
)

// authUnit is the sign-in engine's service (auth.Unit): one process for
// every project, so what it logs is in the box's journal, where no project
// would ever see it.
const authUnit = "tiffin-auth.service"

// signInProblem turns a journal record of the sign-in engine about one
// project into a problem of that project: a failed sign-in it reports
// (packages/auth-engine/src/failures.ts, `problem`), or an error of its own.
// The library's lines are only the cause of those, and are left alone: it
// also calls a wrong password an error.
func (m *Module) signInProblem(rec map[string]any) {
	f := func(k string) string { s, _ := rec[k].(string); return s }
	project, group, level := f("f.project"), f("f.problem"), f("level")
	if f("unit") != authUnit || project == "" || strings.HasPrefix(project, "(") || f("f.source") == "better-auth" {
		return
	}
	pr := platform.Problem{Project: project, Source: "sign-in", Group: group, Title: f("_msg"), Where: f("f.path"), Detail: f("f.detail"), Tags: map[string]string{}}
	switch {
	case level == "error":
	case strings.HasPrefix(level, "warn") && group != "":
		pr.Level = "warning"
	default:
		return
	}
	if pr.Detail == "" {
		pr.Detail = f("f.err")
	}
	for _, k := range []string{"code", "host"} {
		if v := f("f." + k); v != "" {
			pr.Tags[k] = v
		}
	}
	if pr.Where == "" {
		pr.Where = "signing in"
	}
	if t, err := time.Parse(time.RFC3339Nano, f("_time")); err == nil {
		pr.At = t
	} else {
		pr.At = time.Now()
	}
	m.RecordProblem(context.Background(), m.p, pr)
}
