package platform

import (
	"context"
	"time"
)

// Problem is something that failed for a project: an email the box refused,
// a page that answered 500, a job that ran out of retries. Whoever notices
// it reports it (Platform.Report) and the observe module groups the reports
// into issues, next to the errors apps send themselves, so nothing fails
// without a trace. Report what a person should look at, not what a retry
// will fix.
type Problem struct {
	Project string // empty: the box itself (not kept as an issue)
	App     string
	// Source is the part of the box that noticed: edge, log, email, job,
	// webhook, deploy, browser, assistant, sign-in.
	Source string
	// Group identifies the problem: reports of one project, app and source
	// with the same Group are one issue. Keep IDs, addresses and times out
	// of it. Empty: the title.
	Group string
	Title string // what failed, in plain words
	Where string // the page, job or address it failed on
	// Detail is the error text, a stack trace or log lines. Never put a
	// visitor's email address or a secret in it.
	Detail string
	Tags   map[string]string
	Level  string // "error" (the default) or "warning"
	At     time.Time
}

// ProblemRecorder keeps reported problems (the observe module).
type ProblemRecorder interface {
	RecordProblem(ctx context.Context, p *Platform, pr Problem)
	// ProblemSolved resolves the issue a problem made, by its Project, App,
	// Source and Group.
	ProblemSolved(ctx context.Context, p *Platform, pr Problem)
}

// Solved says a reported problem is over (the next deploy went live, the
// sending domain was verified): its issue, if any, is resolved.
func (p *Platform) Solved(ctx context.Context, pr Problem) {
	if p == nil || pr.Project == "" {
		return
	}
	for _, m := range Modules() {
		if r, ok := m.(ProblemRecorder); ok {
			r.ProblemSolved(context.WithoutCancel(ctx), p, pr)
		}
	}
}

// Report hands a problem to the module that records them. It never fails
// and never blocks the caller on more than a local write.
func (p *Platform) Report(ctx context.Context, pr Problem) {
	if p == nil || pr.Project == "" || pr.Title == "" {
		return
	}
	if pr.At.IsZero() {
		pr.At = time.Now()
	}
	for _, m := range Modules() {
		if r, ok := m.(ProblemRecorder); ok {
			r.RecordProblem(context.WithoutCancel(ctx), p, pr)
		}
	}
}
