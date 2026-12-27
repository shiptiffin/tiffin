package observe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/mod/observe/sentry"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Nothing fails silently: besides the errors apps send with a Sentry SDK,
// the box turns what it sees go wrong into issues by itself. Error lines in
// an app's log, requests answered with a 5xx, mail that was refused, jobs
// and webhooks that were given up on, failed deploys and errors in
// visitors' browsers all land in the same list, grouped, with a count.
// An issue's platform says which part noticed (Problem.Source).

// problemFlush is how often gathered problems are written: a burst of one
// error is one write with a count.
const problemFlush = 2 * time.Second

// maxPending bounds the different problems gathered between two writes.
const maxPending = 500

type problemKey struct{ project, app, source, group string }

type pendingProblem struct {
	platform.Problem
	n int64
}

type problems struct {
	mu      sync.Mutex
	pending map[problemKey]*pendingProblem
	noticed map[string]time.Time // project+source: when its owner was last told
}

func groupOf(pr platform.Problem) string {
	if pr.Group != "" {
		return pr.Group
	}
	return normalLine(pr.Title)
}

var reNumber = regexp.MustCompile(`[-+]?<n>(?:[.,:]<n>)*`)

// normalLine is a log line without what varies between two of the same
// error; -14.4 and 1.5 are both a number.
func normalLine(s string) string { return reNumber.ReplaceAllString(sentry.Normalize(s), "<n>") }

func problemFingerprint(pr platform.Problem) []string {
	return []string{"tiffin", pr.Source, groupOf(pr)}
}

// RecordProblem implements platform.ProblemRecorder.
func (m *Module) RecordProblem(_ context.Context, _ *platform.Platform, pr platform.Problem) {
	if m.store == nil {
		return
	}
	q := &m.problems
	q.mu.Lock()
	defer q.mu.Unlock()
	k := problemKey{pr.Project, pr.App, pr.Source, groupOf(pr)}
	if p := q.pending[k]; p != nil {
		p.n++
		p.At = pr.At
		return
	}
	if len(q.pending) >= maxPending {
		return
	}
	if q.pending == nil {
		q.pending = map[problemKey]*pendingProblem{}
	}
	q.pending[k] = &pendingProblem{pr, 1}
}

// ProblemSolved implements platform.ProblemRecorder.
func (m *Module) ProblemSolved(ctx context.Context, _ *platform.Platform, pr platform.Problem) {
	if m.store == nil {
		return
	}
	m.problems.mu.Lock()
	delete(m.problems.pending, problemKey{pr.Project, pr.App, pr.Source, groupOf(pr)})
	m.problems.mu.Unlock()
	_ = m.store.ResolveFingerprint(ctx, pr.Project, pr.App, sentry.Fingerprint(&sentry.Event{Fingerprint: problemFingerprint(pr)}))
}

func (m *Module) problemLoop(ctx context.Context) {
	t := time.NewTicker(problemFlush)
	defer t.Stop()
	prune := time.NewTicker(24 * time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			m.flushProblems(context.WithoutCancel(ctx))
			return
		case <-prune.C:
			if err := m.store.PruneIssues(ctx); err != nil {
				m.p.Log.Error("observe: prune issues", "err", err)
			}
		case <-t.C:
			m.flushProblems(ctx)
		}
	}
}

// flushProblems writes what was gathered as issues.
func (m *Module) flushProblems(ctx context.Context) {
	m.problems.mu.Lock()
	batch := m.problems.pending
	m.problems.pending = nil
	m.problems.mu.Unlock()
	for _, p := range batch {
		level := p.Level
		if level == "" {
			level = "error"
		}
		ev := &sentry.Event{EventID: eventID(), Timestamp: p.At, Level: level, Platform: p.Source, Transaction: p.Where,
			Message: p.Title, Detail: p.Detail, Tags: map[string]string{"source": p.Source}, Fingerprint: problemFingerprint(p.Problem)}
		for k, v := range p.Tags {
			ev.Tags[k] = v
		}
		if p.n > 1 {
			ev.Tags["times"] = fmt.Sprint(p.n)
		}
		ev.Bound()
		if !m.store.roomFor(ctx, p.Project, p.App, sentry.Fingerprint(ev)) {
			continue
		}
		is, news, err := m.store.RecordEvents(ctx, p.Project, p.App, ev, p.n)
		if err != nil {
			m.p.Log.Error("observe: record a problem", "project", p.Project, "source", p.Source, "err", err)
			continue
		}
		if t, err := m.store.TenantFor(ctx, p.Project); err == nil {
			m.batch.Add(t, "source,app", map[string]any{"_msg": is.Title, "_time": p.At.UTC().Format(time.RFC3339Nano),
				"level": level, "app": p.App, "issue": is.ID, "culprit": is.Culprit, "source": "errors", "from": p.Source})
		}
		if news && level == "error" {
			m.tellOwner(ctx, is, p.Source)
		}
	}
}

func eventID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// urgentSources are the problems a customer is waiting on right now: mail
// that did not go out, a job or webhook that was given up on.
var urgentSources = map[string]string{"email": "Email is failing", "job": "A job was given up on", "webhook": "A webhook could not be delivered",
	"sign-in": "People can't sign in"}

// noticeEvery spaces the notices of one kind for one project.
const noticeEvery = 6 * time.Hour

// tellOwner sends a notice about a new urgent issue, by email only when
// error emails are on (SettingEmailErrors). The others wait in the list:
// their rate has its own alert (error-spike).
func (m *Module) tellOwner(ctx context.Context, is *Issue, source string) {
	what, ok := urgentSources[source]
	if !ok {
		return
	}
	k := is.Project + "\x00" + source
	m.problems.mu.Lock()
	if m.problems.noticed == nil {
		m.problems.noticed = map[string]time.Time{}
	}
	if time.Since(m.problems.noticed[k]) < noticeEvery {
		m.problems.mu.Unlock()
		return
	}
	m.problems.noticed[k] = time.Now()
	m.problems.mu.Unlock()
	go m.notice(ctx, kindProblem, is.Project, fmt.Sprintf("%s for %s: %s (tiffin issues get %s)", what, is.Project, is.Title, is.ID))
}

// ---- requests answered with a 5xx ----

// boxErrors name what the box answered for an app that couldn't.
var boxErrors = map[string]string{
	"no-answer":    "The app stopped answering",
	"no-instances": "The app was not running",
	"cannot-start": "The app could not start",
	"overloaded":   "The app had more requests at once than it takes, so some visitors got the busy page",
	"time-limit":   "A request took longer than the app's time limit",
}

// edgeProblem records a request that failed on the server's side.
func (m *Module) edgeProblem(ctx context.Context, site edgelog.Site, e *edgelog.Entry, path string) {
	if strings.HasPrefix(path, "/_tiffin/") || junkPath(path) {
		return
	}
	route := RoutePattern(path)
	pr := platform.Problem{Project: site.Project, App: site.App, Source: "edge", At: e.Time, Where: e.Method + " " + route,
		Title: fmt.Sprintf("%s %s answered %d", e.Method, route, e.Status),
		Tags:  map[string]string{"path": path, "host": e.Host, "status": fmt.Sprint(e.Status), "ms": fmt.Sprintf("%.0f", e.Duration*1000)}}
	if what := boxErrors[e.BoxError]; what != "" {
		// The app as a whole, whichever pages were asked for meanwhile.
		pr.Title, pr.Group = what, e.BoxError
		if e.BoxError == "time-limit" {
			pr.Title, pr.Group = what+": "+e.Method+" "+route, e.BoxError+" "+e.Method+" "+route
		}
	}
	if id := strings.ReplaceAll(e.RequestID, "-", ""); id != "" {
		pr.Tags["trace_id"] = id
	}
	m.RecordProblem(ctx, m.p, pr)
}

var (
	reVariable = regexp.MustCompile(`[0-9]|^.{41,}$|%`)
	reVersion  = regexp.MustCompile(`^v[0-9]{1,2}$`)
	reJunk     = regexp.MustCompile(`(?i)\.(php|aspx?|jsp|cgi|env|git|sql|bak)(/|$)|^/(wp-|\.git|\.env|cgi-bin|phpmyadmin|xmlrpc)|%c0`)
)

// junkPath reports a path only scanners ask for.
func junkPath(path string) bool { return reJunk.MatchString(path) }

// RoutePattern is a path with its variable parts as *: /zip/14201 is /zip/*.
func RoutePattern(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if reVariable.MatchString(s) && !reVersion.MatchString(s) {
			segs[i] = "*"
		}
	}
	if len(segs) > 7 {
		segs = append(segs[:7], "…")
	}
	return strings.Join(segs, "/")
}

// ---- error lines in an app's log ----

// maxErrorLines is how many lines after an error line are kept with it.
const maxErrorLines = 40

// logErrors gathers one log file's error lines with the lines that belong
// to them (a stack trace). A tailer calls it from one goroutine; the timer
// ends an error nothing follows.
type logErrors struct {
	m *Module
	l AppLog

	mu    sync.Mutex
	cur   *platform.Problem
	lines []string
	timer *time.Timer
}

var (
	// What printed the line, ahead of what it says.
	reLinePrefix = regexp.MustCompile(`^(?:\[?\d{4}-\d\d-\d\d[T ][\d:.,]+(?:Z|[+-]\d\d:?\d\d)?\]?|\[?\d\d:\d\d:\d\d(?:[.,]\d+)?\]?)\s*`)
	// Lines that go on about the error before them.
	reContinues = regexp.MustCompile(`^(?:\s+\S|[})\]]|at |Caused by|Read more: |\[cause\]|\[errors\]|digest:|code:|Node\.js v|-+ |<---|---->)`)
	// A line on stderr without a level that still says something failed.
	reSaysFailed = regexp.MustCompile(`(?i)\b(?:fail(?:ed|ure|s|ing)?|error|errors|exception|could ?n[o']t|cannot|can't|unable to|refused|timed? ?out|denied|rejected|unhandled|uncaught|crash(?:ed)?)\b`)
	// Lines that say nothing went wrong with the app: bots posting to
	// pages, visitors who left, the box stopping an old release.
	reNoise = regexp.MustCompile(`(?i)Failed to find Server Action|Server Reference ID did not match|No API Route handler exists|` +
		`^(?:\[?error\]?:? ?)?(?:aborted|the operation was aborted\.?|request aborted)$|\bECONNRESET\b.*aborted|terminated by signal SIGTERM|Polite quit request|` +
		`^\(node:\d+\)|DeprecationWarning|ExperimentalWarning|\b0 (?:errors|failed|failures)\b|URI malformed|Invalid URL.*\.php`)
)

// problemLine reads a log record as a problem: its level, or "" for none.
func problemLine(rec map[string]any) (msg, level string) {
	msg, _ = rec["_msg"].(string)
	msg = strings.TrimSpace(reLinePrefix.ReplaceAllString(strings.TrimSpace(stripANSI(msg)), ""))
	if msg == "" || reNoise.MatchString(msg) {
		return msg, ""
	}
	lv, _ := rec["level"].(string)
	switch levelName(lv) {
	case "error":
		return msg, "error"
	case "":
		if inferLevel(msg) == "error" {
			return msg, "error"
		}
		if rec["stream"] == "stderr" && inferLevel(msg) == "" && reSaysFailed.MatchString(msg) {
			return msg, "error"
		}
	}
	return msg, ""
}

func (e *logErrors) add(rec map[string]any) {
	if e.l.Env != "" && e.l.Env != "prod" {
		return // previews are for trying things
	}
	raw, _ := rec["_msg"].(string)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur != nil && (strings.TrimSpace(raw) == "" || reContinues.MatchString(stripANSI(raw))) {
		if len(e.lines) < maxErrorLines && strings.TrimSpace(raw) != "" {
			e.lines = append(e.lines, stripANSI(raw))
		}
		return
	}
	e.end()
	msg, level := problemLine(rec)
	if level == "" || reContinues.MatchString(stripANSI(raw)) {
		return
	}
	at := time.Now()
	if s, _ := rec["_time"].(string); s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			at = t
		}
	}
	title := msg
	if len(title) > 300 {
		title = strings.ToValidUTF8(title[:300], "") + "…"
	}
	e.cur = &platform.Problem{Project: e.l.Project, App: e.l.App, Source: "log", Level: level, Title: title,
		Group: normalLine(msg), At: at, Tags: map[string]string{"deploy": e.l.Deploy}}
	for _, k := range []string{"stack", "err", "error"} { // a JSON logger's own fields
		if s, _ := rec[k].(string); s != "" {
			e.lines = append(e.lines, k+": "+s)
		}
	}
	e.timer = time.AfterFunc(problemFlush, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.end()
	})
}

// end reports the gathered error.
func (e *logErrors) end() {
	if e.cur == nil {
		return
	}
	e.timer.Stop()
	e.cur.Detail = strings.Join(e.lines, "\n")
	for _, l := range e.lines {
		if at := strings.TrimSpace(l); strings.HasPrefix(at, "at ") && !strings.Contains(at, "node:") && !strings.Contains(at, "node_modules") {
			e.cur.Where = strings.TrimPrefix(at, "at ")
			break
		}
	}
	e.m.RecordProblem(context.Background(), e.m.p, *e.cur)
	e.cur, e.lines = nil, nil
}
