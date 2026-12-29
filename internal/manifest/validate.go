package manifest

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // cron time zones validate the same on every machine
	"unicode"
)

// FieldError is one thing wrong with a manifest.
type FieldError struct {
	// Path is a JSON pointer to the offending value, e.g. "/apps/web/instances".
	// The empty string is the document root.
	Path string `json:"path"`
	// Message says what is wrong and, where possible, how to fix it.
	Message string `json:"message"`
}

// ValidationError lists every problem found in a manifest. Errors are sorted
// by path so output is deterministic.
type ValidationError struct {
	Errors []FieldError `json:"errors"`
}

// Error joins all field errors, one per line, as "<pointer>: <message>".
func (e *ValidationError) Error() string {
	lines := make([]string, len(e.Errors))
	for i, fe := range e.Errors {
		p := fe.Path
		if p == "" {
			p = "/"
		}
		lines[i] = p + ": " + fe.Message
	}
	return strings.Join(lines, "\n")
}

func newValidationError(errs []FieldError) *ValidationError {
	slices.SortStableFunc(errs, func(a, b FieldError) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Message, b.Message)
	})
	errs = slices.CompactFunc(errs, func(a, b FieldError) bool { return a == b })
	return &ValidationError{Errors: errs}
}

// Validate checks a manifest against the JSON Schema and the semantic rules
// the schema cannot express (workers have no routes, routes are unique
// across apps, the email sender is an address, crons and queues target real apps, topics subscribe real queues). It expects a normalized manifest: zero values of defaulted
// fields (instances 0, memoryMB 0) are reported as errors. It returns nil or
// a *ValidationError.
func Validate(m *Manifest) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("manifest: marshal: %w", err)
	}
	doc, err := decodeAny(raw)
	if err != nil {
		return fmt.Errorf("manifest: re-decode: %w", err)
	}
	errs, err := validateSchema(doc)
	if err != nil {
		return err
	}
	errs = append(errs, keyErrors(doc)...)
	errs = append(errs, semanticErrors(m)...)
	if len(errs) == 0 {
		return nil
	}
	return newValidationError(errs)
}

// ValidateFunnelStep checks one trimmed step in a config or a funnel query.
// Commas separate steps in the query. Repeated steps are allowed.
func ValidateFunnelStep(step string) error {
	if step == "" || step != strings.TrimSpace(step) || step == "pageview" || len(step) > 120 ||
		strings.Contains(step, ",") || strings.IndexFunc(step, unicode.IsControl) >= 0 {
		return fmt.Errorf("must be a page:/path or event name of 1 to 120 bytes without commas or control characters")
	}
	if path, page := strings.CutPrefix(step, "page:"); page &&
		(!strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "?#") || strings.IndexFunc(path, unicode.IsSpace) >= 0) {
		return fmt.Errorf("needs an exact path such as page:/pricing without a query or fragment")
	}
	return nil
}

// semanticErrors implements the rules JSON Schema cannot express.
func semanticErrors(m *Manifest) []FieldError {
	var errs []FieldError
	if why := TitleProblem(m.Title); why != "" {
		errs = append(errs, FieldError{Path: "/title", Message: why})
	}
	if sleepRe.MatchString(m.SleepAfter) {
		if _, err := ParseSleepAfter(m.SleepAfter); err != nil {
			errs = append(errs, FieldError{Path: "/sleepAfter", Message: fmt.Sprintf("must be between 1h and 30d (got %q)", m.SleepAfter)})
		}
	}
	if p := m.Services.Payments; p != nil {
		errs = append(errs, paymentsErrors(p)...)
	}
	if r := m.Services.Mailroom; r != nil {
		errs = append(errs, mailroomErrors(r, m.Services.Payments)...)
	}
	if a := m.Services.Analytics; a != nil {
		for i, name := range a.ExcludedEvents {
			if name == "pageview" || strings.TrimSpace(name) != name {
				errs = append(errs, FieldError{Path: fmt.Sprintf("/services/analytics/excludedEvents/%d", i), Message: "use an exact custom event without surrounding spaces"})
			}
		}
	}
	if a := m.Services.Analytics; a != nil && a.Funnel != nil {
		f := a.Funnel
		const base = "/services/analytics/funnel"
		// Enforce the byte limits after trimming. JSON Schema measures
		// characters on the raw input before normalization.
		if f.Name == "" || len(f.Name) > 80 || strings.IndexFunc(f.Name, func(r rune) bool {
			return unicode.IsControl(r) || bidiControl(r) || r == '\u2028' || r == '\u2029'
		}) >= 0 {
			errs = append(errs, FieldError{Path: base + "/name", Message: "must be one line of 1 to 80 bytes without control characters"})
		}
		for i, step := range f.Steps {
			if err := ValidateFunnelStep(step); err != nil {
				errs = append(errs, FieldError{Path: fmt.Sprintf("%s/steps/%d", base, i), Message: err.Error()})
			}
		}
	}
	owners := map[string]string{} // normalized route -> owning app
	for _, name := range sortedKeys(m.Apps) {
		app := m.Apps[name]
		base := "/apps/" + escapePointer(name)
		if g := app.Git; g != nil && g.Path != "" {
			for _, seg := range strings.Split(g.Path, "/") {
				if seg == ".." || seg == "." || seg == "" {
					errs = append(errs, FieldError{Path: base + "/git/path",
						Message: fmt.Sprintf("%q must be a folder inside the repository, like \"apps/web\" (no \"..\", \".\" or empty parts)", g.Path)})
					break
				}
			}
		}
		switch {
		case app.Runtime == RuntimeNode && app.Framework == FrameworkStatic:
			errs = append(errs, FieldError{Path: base + "/runtime",
				Message: "static apps are files served by the edge and run on no runtime; remove \"runtime\" or pick another framework"})
		case app.Runtime == RuntimeNode && app.Framework == FrameworkHono:
			errs = append(errs, FieldError{Path: base + "/runtime",
				Message: "framework \"hono\" is Hono on Bun; for Hono on Node.js use framework \"bun\" with @hono/node-server and a start script"})
		case app.Runtime != "" && app.Framework.IsPython():
			errs = append(errs, FieldError{Path: base + "/runtime",
				Message: fmt.Sprintf("framework %q is a Python app: runtime picks Bun or Node.js for JavaScript apps; remove \"runtime\" (set the Python version in .python-version)", app.Framework)})
		}
		switch {
		case app.Command != "" && app.Framework == FrameworkStatic:
			errs = append(errs, FieldError{Path: base + "/command",
				Message: "static apps are files served by the edge and run no command; remove \"command\" or pick another framework"})
		case app.Command != "" && strings.TrimSpace(app.Command) == "":
			errs = append(errs, FieldError{Path: base + "/command", Message: "the command is blank; remove \"command\" to use the detected start command"})
		}
		switch {
		case app.Release != "" && app.Framework == FrameworkStatic:
			errs = append(errs, FieldError{Path: base + "/release",
				Message: "static apps are files served by the edge and run no release command; remove \"release\" or pick another framework"})
		case app.Release != "" && strings.TrimSpace(app.Release) == "":
			errs = append(errs, FieldError{Path: base + "/release", Message: "the release command is blank; remove \"release\" or name a command"})
		}
		if len(app.Packages) > 0 && app.Framework == FrameworkStatic {
			errs = append(errs, FieldError{Path: base + "/packages",
				Message: "static apps are files served by the edge and run no programs; remove \"packages\" or pick another framework"})
		}
		errs = append(errs, diskErrors(base, app)...)
		errs = append(errs, buildErrors(base, app)...)
		if app.TimeoutSeconds != 0 && app.Framework == FrameworkStatic {
			errs = append(errs, FieldError{Path: base + "/timeoutSeconds",
				Message: "static apps are files served by the edge, which has no time limit to set; remove \"timeoutSeconds\""})
		}
		if app.Concurrency != 0 && (app.Framework == FrameworkStatic || app.Role == RoleWorker) {
			errs = append(errs, FieldError{Path: base + "/concurrency",
				Message: "only an app that answers requests has a limit on them; remove \"concurrency\""})
		}
		if a := app.Assets; a != nil {
			for _, seg := range strings.Split(a.Dir, "/") {
				if seg == ".." || seg == "" {
					errs = append(errs, FieldError{Path: base + "/assets/dir",
						Message: fmt.Sprintf("%q must be a folder inside the app's build, like \"dist/client\" (no \"..\" or empty parts)", a.Dir)})
					break
				}
			}
		}
		if app.Role == RoleWorker && len(app.Routes) > 0 {
			errs = append(errs, FieldError{
				Path:    base + "/routes",
				Message: fmt.Sprintf("worker apps cannot have routes (got %s); remove \"routes\" or set role to \"web\"", quoteList(app.Routes)),
			})
			continue
		}
		for i, r := range app.Routes {
			key := normalizeRoute(r)
			if h, _, _ := strings.Cut(key, "/"); !strings.Contains(h, ".") && len(h) > 63 {
				errs = append(errs, FieldError{
					Path: fmt.Sprintf("%s/routes/%d", base, i),
					Message: fmt.Sprintf("address %q is longer than 63 characters, the most a name under the box domain can have; "+
						"set a shorter one in \"routes\" (an app that sets none is served at <project>-<app>)", h),
				})
				continue
			}
			if prev, dup := owners[key]; dup {
				who := fmt.Sprintf("app %q", prev)
				if prev == name {
					who = "this app"
				}
				errs = append(errs, FieldError{
					Path:    fmt.Sprintf("%s/routes/%d", base, i),
					Message: fmt.Sprintf("route %q is already used by %s; routes must be unique across apps", r, who),
				})
				continue
			}
			owners[key] = name
		}
	}
	if e := m.Services.Email; e != nil && e.From != "" {
		if !emailRe.MatchString(e.From) {
			errs = append(errs, FieldError{
				Path:    "/services/email/from",
				Message: fmt.Sprintf("%q is not a valid email address; use a bare address such as \"hello@example.com\", or remove \"from\" to use \"<project>@<box domain>\"", e.From),
			})
		}
	}
	for _, name := range sortedKeys(m.Crons) {
		c := m.Crons[name]
		errs = append(errs, targetErrors("cron", "/crons/"+escapePointer(name), name, c.App, c.URL, c.Path)...)
		if _, ok := m.Apps[c.App]; !ok && c.App != "" {
			msg := fmt.Sprintf("cron %q targets app %q, which is not defined in \"apps\"", name, c.App)
			if len(m.Apps) > 0 {
				msg += "; defined apps: " + quoteList(sortedKeys(m.Apps))
			} else {
				msg += "; add the app to \"apps\" first"
			}
			errs = append(errs, FieldError{Path: "/crons/" + escapePointer(name) + "/app", Message: msg})
		}
		if c.Timezone != "" {
			if _, err := time.LoadLocation(c.Timezone); err != nil || c.Timezone == "Local" {
				errs = append(errs, FieldError{Path: "/crons/" + escapePointer(name) + "/timezone",
					Message: fmt.Sprintf("%q is not an IANA time zone name; use one such as \"America/New_York\", \"Europe/London\" or \"UTC\"", c.Timezone)})
			}
		}
	}
	errs = append(errs, queueErrors(m)...)
	errs = append(errs, hookErrors(m)...)
	errs = append(errs, domainErrors(m)...)
	errs = append(errs, bucketErrors(m)...)
	return errs
}

// S3BucketName is the storage gateway's bucket for a project's bucket:
// "<project>--<bucket>". Both are slugs (no "--", no dash at either end), so
// the first "--" splits it and no two projects' buckets can share a name.
func S3BucketName(project, bucket string) string { return project + "--" + bucket }

// S3NameProblem says why an S3 bucket name won't do, or "": S3 allows 63
// characters, and reserves some prefixes and suffixes (AWS SDKs take a name
// ending in "--x-s3" for a directory bucket and sign it differently).
func S3NameProblem(name string) string {
	if len(name) > 63 {
		return fmt.Sprintf("its S3 name %q is %d characters; S3 allows 63", name, len(name))
	}
	for _, pre := range []string{"xn--", "sthree-", "amzn-s3-demo-"} {
		if strings.HasPrefix(name, pre) {
			return fmt.Sprintf("its S3 name %q starts with %q, which S3 reserves", name, pre)
		}
	}
	for _, suf := range []string{"-s3alias", "--ol-s3", ".mrap", "--x-s3", "--table-s3"} {
		if strings.HasSuffix(name, suf) {
			return fmt.Sprintf("its S3 name %q ends in %q, which S3 reserves", name, suf)
		}
	}
	return ""
}

// bucketErrors checks each bucket's S3 name ("<project>--<bucket>") is one
// S3 clients accept, before anything is committed.
func bucketErrors(m *Manifest) []FieldError {
	if m.Project == "" || m.Services.Storage == nil {
		return nil
	}
	var errs []FieldError
	for _, name := range sortedKeys(m.Services.Storage.Buckets) {
		if why := S3NameProblem(S3BucketName(m.Project, name)); why != "" {
			errs = append(errs, FieldError{Path: "/services/storage/buckets/" + escapePointer(name),
				Message: fmt.Sprintf("bucket %q: %s; pick another bucket name", name, why)})
		}
	}
	return errs
}

// queueErrors checks queues and topics against the rest of the manifest:
// queues target real apps, topics subscribe real queues, and no name is both
// a queue and a topic (a name with subscribers fans out, so the two would
// be ambiguous when an app sends to it).
func queueErrors(m *Manifest) []FieldError {
	var errs []FieldError
	for _, name := range sortedKeys(m.Queues) {
		q := m.Queues[name]
		base := "/queues/" + escapePointer(name)
		errs = append(errs, targetErrors("queue", base, name, q.App, q.URL, q.Path)...)
		if _, ok := m.Apps[q.App]; !ok && q.App != "" {
			msg := fmt.Sprintf("queue %q targets app %q, which is not defined in \"apps\"", name, q.App)
			if len(m.Apps) > 0 {
				msg += "; defined apps: " + quoteList(sortedKeys(m.Apps))
			} else {
				msg += "; add the app to \"apps\" first"
			}
			errs = append(errs, FieldError{Path: base + "/app", Message: msg})
		}
		if q.RateLimit > 0 && q.RatePeriodSeconds == 0 {
			errs = append(errs, FieldError{Path: base + "/ratePeriodSeconds",
				Message: fmt.Sprintf("queue %q sets rateLimit %d without ratePeriodSeconds; add the window in seconds, e.g. 60 for \"%d per minute\"", name, q.RateLimit, q.RateLimit)})
		}
		if _, clash := m.Topics[name]; clash {
			errs = append(errs, FieldError{Path: base,
				Message: fmt.Sprintf("%q is both a queue and a topic; a name with subscribers fans out, so pick different names", name)})
		}
	}
	for _, name := range sortedKeys(m.Topics) {
		for i, sub := range m.Topics[name].Subscribers {
			if _, ok := m.Queues[sub]; ok {
				continue
			}
			msg := fmt.Sprintf("topic %q subscribes queue %q, which is not defined in \"queues\"", name, sub)
			if len(m.Queues) > 0 {
				msg += "; defined queues: " + quoteList(sortedKeys(m.Queues))
			} else {
				msg += "; declare the queue in \"queues\" first"
			}
			errs = append(errs, FieldError{Path: fmt.Sprintf("/topics/%s/subscribers/%d", escapePointer(name), i), Message: msg})
		}
	}
	return errs
}

// targetErrors checks that a cron or queue calls exactly one thing: an app
// (with an optional path) or a web address outside the box.
func targetErrors(kind, base, name, app, rawURL, path string) []FieldError {
	switch {
	case app == "" && rawURL == "":
		return []FieldError{{Path: base, Message: fmt.Sprintf("%s %q needs \"app\" (an app of this project) or \"url\" (a web address to call, such as \"https://hooks.example.com/digest\")", kind, name)}}
	case app != "" && rawURL != "":
		return []FieldError{{Path: base + "/url", Message: fmt.Sprintf("%s %q sets both \"app\" and \"url\"; keep one: the app to call, or the address outside the box", kind, name)}}
	case rawURL == "":
		return nil
	}
	var errs []FieldError
	if u, err := url.Parse(rawURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		errs = append(errs, FieldError{Path: base + "/url", Message: fmt.Sprintf("%q is not a web address a %s can call; use a full address such as \"https://hooks.example.com/digest\" (no user name, password or #fragment)", rawURL, kind)})
	}
	if path != "" {
		errs = append(errs, FieldError{Path: base + "/path", Message: fmt.Sprintf("%s %q has a \"url\", so \"path\" has nothing to apply to; put the whole address in \"url\"", kind, name)})
	}
	return errs
}

var (
	// slugRe is a name: no double dash, as names join with "__" in database,
	// role and key names ("shop--read" would be shop's read-only role).
	slugRe = regexp.MustCompile(`^[a-z](-?[a-z0-9]){0,39}$`)
	// topicRe is a topic name: like a slug but dots are allowed ("order.created").
	topicRe = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,63}$`)
	// emailRe accepts a bare address: a local part, "@", and a dotted hostname.
	emailRe  = regexp.MustCompile(`^[A-Za-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`)
	envKeyRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
)

// domainErrors checks the domains section against the apps' routes: every
// domain is served by an app, a www redirect does not shadow a route, and
// each app has at most one primary domain, which it serves whole.
func domainErrors(m *Manifest) []FieldError {
	var errs []FieldError
	hosts := map[string]string{} // route host → app
	whole := map[string]string{} // host → the app serving all of it (a route without a path)
	for _, name := range sortedKeys(m.Apps) {
		for _, r := range m.Apps[name].Routes {
			h, _, hasPath := strings.Cut(normalizeRoute(r), "/")
			if _, ok := hosts[h]; !ok {
				hosts[h] = name
			}
			if _, ok := whole[h]; !ok && !hasPath {
				whole[h] = name
			}
		}
	}
	primaryOf := map[string]string{} // app → its primary domain
	for _, d := range sortedKeys(m.Domains) {
		base := "/domains/" + escapePointer(d)
		if _, ok := hosts[d]; !ok {
			errs = append(errs, FieldError{Path: base, Message: fmt.Sprintf("no app serves %q; add it to an app's routes, e.g. \"routes\": [\"web\", %q]", d, d)})
		}
		if m.Domains[d].WWW == WWWRedirect {
			www := "www." + d
			if strings.HasPrefix(d, "www.") {
				errs = append(errs, FieldError{Path: base + "/www", Message: fmt.Sprintf("%q already starts with www.; set www: \"redirect\" on the bare domain instead", d)})
			} else if app, ok := hosts[www]; ok {
				errs = append(errs, FieldError{Path: base + "/www", Message: fmt.Sprintf("%s is a route of app %q, so it cannot also redirect; remove one of them", www, app)})
			}
		}
		if !m.Domains[d].Primary {
			continue
		}
		app, ok := whole[d]
		switch {
		case !ok && hosts[d] != "":
			errs = append(errs, FieldError{Path: base + "/primary", Message: fmt.Sprintf("a primary domain is served whole by one app, but only paths of %q are routes; add %q (no path) to the app's routes", d, d)})
		case !ok:
			// No app serves it: reported above.
		case primaryOf[app] != "":
			errs = append(errs, FieldError{Path: base + "/primary", Message: fmt.Sprintf("app %q already has the primary domain %q; an app has one primary, so set primary on only one of them", app, primaryOf[app])})
		default:
			primaryOf[app] = d
		}
	}
	return errs
}

// keyErrors checks the names used as map keys in a decoded JSON document: app
// and bucket names are slugs, env variable names are UPPER_SNAKE_CASE. It is
// lenient about shape; shape errors are the schema's job.
func keyErrors(doc any) []FieldError {
	var errs []FieldError
	slug := func(base string, obj any) {
		for key := range asMap(obj) {
			if !slugRe.MatchString(key) || len(key) > 40 {
				errs = append(errs, FieldError{Path: base + "/" + escapePointer(key), Message: fmt.Sprintf("name %q %s", key, patternHints[slugRe.String()])})
			}
		}
	}
	env := func(base string, obj any) {
		for key := range asMap(obj) {
			if !envKeyRe.MatchString(key) {
				errs = append(errs, FieldError{Path: base + "/" + escapePointer(key), Message: fmt.Sprintf("variable name %q %s", key, patternHints[envKeyRe.String()])})
			}
		}
	}
	root := asMap(doc)
	env("/env", root["env"])
	apps := asMap(root["apps"])
	slug("/apps", apps)
	for name, app := range apps {
		env("/apps/"+escapePointer(name)+"/env", asMap(app)["env"])
	}
	slug("/crons", root["crons"])
	slug("/hooks", root["hooks"])
	slug("/queues", root["queues"])
	for key := range asMap(root["topics"]) {
		if !topicRe.MatchString(key) {
			errs = append(errs, FieldError{Path: "/topics/" + escapePointer(key), Message: fmt.Sprintf("name %q %s", key, patternHints[topicRe.String()])})
		}
	}
	slug("/services/storage/buckets", asMap(asMap(asMap(root["services"])["storage"])["buckets"]))
	for key := range asMap(root["domains"]) {
		if !domainRe.MatchString(key) || len(key) > 253 {
			errs = append(errs, FieldError{Path: "/domains/" + escapePointer(key),
				Message: fmt.Sprintf("%q must be a full lowercase host name with at least one dot, such as \"example.com\" (no scheme, port, path or wildcard)", key)})
		}
	}
	return errs
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func escapePointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}

func quoteList(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(q, ", ")
}

// boxEnv are variables the box sets for apps; prefixes end in "_".
var boxEnv = []string{"PORT", "DATABASE_URL", "DIRECT_DATABASE_URL", "DATABASE_POOL_MAX", "REDIS_URL", "VALKEY_PREFIX", "SMTP_URL", "EMAIL_FROM", "TIFFIN_EMAIL_WORDS", "SENTRY_DSN",
	"S3_", "AWS_", "TIFFIN_", "OTEL_", "UPSTASH_REDIS_REST_", "KV_REST_API_", "NEXT_PUBLIC_SENTRY_DSN", "NEXT_PUBLIC_TIFFIN_", "PUBLIC_TIFFIN_URL"}

// buildInlined are prefixes of env names that frameworks write into an
// app's browser code at build time: Next.js (NEXT_PUBLIC_), Vite (VITE_),
// SvelteKit and Astro (PUBLIC_).
var buildInlined = []string{"NEXT_PUBLIC_", "VITE_", "PUBLIC_"}

// BuildInlined reports whether frameworks build an env var of this name
// into browser code, so a new value needs a new build, not a restart.
func BuildInlined(name string) bool {
	for _, p := range buildInlined {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// SetByBox reports whether the box gives apps an env var of this name, so
// a value of the project's own (env or a secret) would replace it.
func SetByBox(name string) bool {
	for _, b := range boxEnv {
		if name == b || (strings.HasSuffix(b, "_") && strings.HasPrefix(name, b)) {
			return true
		}
	}
	return false
}

// Warnings are things a valid manifest probably did not mean: plans show
// them so a person or agent can fix them before applying. They never block.
func Warnings(m *Manifest) []string {
	var out []string
	if m.Services.Auth != nil {
		for _, name := range sortedKeys(m.Apps) {
			for _, r := range m.Apps[name].Routes {
				if i := strings.IndexByte(r, '/'); i >= 0 && (r[i:] == "/api/auth" || strings.HasPrefix(r[i:], "/api/auth/")) {
					out = append(out, fmt.Sprintf("apps.%s route %q is under /api/auth, which services.auth serves on every app host: the app never gets those requests. Pick another path", name, r))
				}
			}
		}
	}
	if a := m.Services.Auth; a != nil && a.EmailVerification != nil && !*a.EmailVerification {
		out = append(out, "services.auth.emailVerification is false: anyone can sign up with an address they don't own. "+
			"Fine for testing; before real users sign up, remove it (verification turns on by itself once the box has an SMTP relay) or set it to true")
	}
	over := func(where string, env map[string]string) {
		for _, k := range sortedKeys(env) {
			if SetByBox(k) {
				out = append(out, fmt.Sprintf("%s sets %s, which replaces the value the box gives apps; leave it out unless you mean to override the box", where, k))
			}
		}
	}
	over("env", m.Env)
	for _, name := range sortedKeys(m.Apps) {
		over("apps."+name+".env", m.Apps[name].Env)
	}
	for _, name := range sortedKeys(m.Apps) {
		if a := m.Apps[name]; len(a.Watch) > 0 && a.Git == nil {
			out = append(out, fmt.Sprintf("apps.%s.watch filters GitHub pushes, and the app has no repository (git): it does nothing until one is connected", name))
		}
	}
	if pg := m.Services.Postgres; pg != nil && pg.Previews == PreviewDBShared {
		for _, name := range sortedKeys(m.Apps) {
			if m.Apps[name].Release != "" {
				out = append(out, fmt.Sprintf("services.postgres.previews is \"shared\": previews use the production database, so they skip apps.%s.release, "+
					"and a preview whose code changes the schema on start still changes production's. Remove it (each preview then gets its own branch) unless previews need live data", name))
			}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

var diskPathRe = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// diskErrors checks an app's persistent folders: plain relative paths
// (no "." or ".." parts), none inside another, and no static apps.
func diskErrors(base string, app App) []FieldError {
	if len(app.Disk) == 0 {
		return nil
	}
	if app.Framework == FrameworkStatic {
		return []FieldError{{Path: base + "/disk",
			Message: "static apps are files served by the edge and write nothing; remove \"disk\" or pick another framework"}}
	}
	var errs []FieldError
	sized := app.Disk.sized()
	for i, f := range app.Disk {
		p := f.Path
		at := fmt.Sprintf("%s/disk/%d", base, i)
		if sized {
			at = base + "/disk/" + escapePointer(p)
		}
		if !diskPathRe.MatchString(p) || slices.ContainsFunc(strings.Split(p, "/"), func(s string) bool { return s == "." || s == ".." || s == "" }) {
			errs = append(errs, FieldError{Path: at,
				Message: fmt.Sprintf("%q must be a folder inside the app's working directory, like \"data\" (no \"..\", \".\" or empty parts)", p)})
			continue
		}
		for _, q := range app.Disk.Paths()[:i] {
			if p != q && (strings.HasPrefix(p, q+"/") || strings.HasPrefix(q, p+"/")) {
				errs = append(errs, FieldError{Path: at, Message: fmt.Sprintf("%q and %q overlap; list only the outer folder", q, p)})
			}
		}
	}
	return errs
}

// buildErrors checks how an app is built: the builder's own fields, and
// the build overrides that only some builders honour.
func buildErrors(base string, app App) []FieldError {
	var errs []FieldError
	add := func(field, msg string) { errs = append(errs, FieldError{Path: base + "/" + field, Message: msg}) }
	image := app.Builder == BuilderDockerfile || app.Builder == BuilderPrebuilt
	switch {
	case app.Builder == BuilderStatic && app.Framework != FrameworkStatic:
		add("builder", fmt.Sprintf("builder \"static\" serves files, but framework is %q; remove one of them", app.Framework))
	case image && app.Framework == FrameworkStatic:
		add("builder", fmt.Sprintf("static apps are files served by the edge, not an image; remove \"builder\" or pick another framework (got builder %q)", app.Builder))
	}
	if app.Builder != BuilderDockerfile {
		if app.Dockerfile != "" {
			add("dockerfile", "a Dockerfile path is only used with builder \"dockerfile\"; set builder to \"dockerfile\" or remove \"dockerfile\"")
		}
		if app.Target != "" {
			add("target", "a build target is a Dockerfile stage, only used with builder \"dockerfile\"; set builder to \"dockerfile\" or remove \"target\"")
		}
	}
	if app.Dockerfile != "" && !relPath(app.Dockerfile) {
		add("dockerfile", fmt.Sprintf("%q must be a file inside the app's folder, like \"Dockerfile\" or \"docker/web.Dockerfile\" (no \"..\" or leading /)", app.Dockerfile))
	}
	how := map[Builder]string{BuilderDockerfile: "the Dockerfile builds the app: put that step in it", BuilderPrebuilt: "a prebuilt image is built elsewhere: nothing installs or builds on the box"}[app.Builder]
	for _, f := range []struct{ name, v string }{{"install", app.Install}, {"build", app.Build}} {
		switch {
		case f.v == "":
		case strings.TrimSpace(f.v) == "":
			add(f.name, fmt.Sprintf("the %s command is blank; remove \"%s\" to use the detected one", f.name, f.name))
		case image:
			add(f.name, fmt.Sprintf("%s; remove \"%s\" or the builder", how, f.name))
		}
	}
	if image && app.Runtime != "" {
		add("runtime", fmt.Sprintf("the image brings its own runtime (builder %q); remove \"runtime\"", app.Builder))
	}
	if app.Builder == BuilderDockerfile && len(app.Packages) > 0 {
		add("packages", "the Dockerfile builds the image: install the packages in it (RUN apt-get install ...); remove \"packages\"")
	}
	if app.Output != "" {
		switch {
		case app.Framework != FrameworkStatic && app.Framework != FrameworkNext:
			add("output", fmt.Sprintf("an output folder is what a static site (or a Next.js static export) serves; framework %q runs a server, so remove \"output\"", app.Framework))
		case image:
			add("output", fmt.Sprintf("an output folder is for sites built on the box, not with builder %q; remove \"output\"", app.Builder))
		case app.Output != "." && !relPath(app.Output):
			add("output", fmt.Sprintf("%q must be a folder inside the app, like \"dist\" (no \"..\" or leading /)", app.Output))
		}
	}
	if app.Builder == BuilderPrebuilt && app.Git != nil {
		add("builder", "a prebuilt app only takes images (tiffin deploy --prebuilt), so pushes to its repository would have nothing to build; remove \"git\" or the builder")
	}
	for i, w := range app.Watch {
		p := strings.TrimPrefix(strings.TrimPrefix(w, "!"), "/")
		if p == "" || slices.Contains(strings.Split(p, "/"), "..") {
			errs = append(errs, FieldError{Path: fmt.Sprintf("%s/watch/%d", base, i),
				Message: fmt.Sprintf("%q must be a path pattern inside the repository, like \"apps/web/**\" or \"!**/*.md\"", w)})
		}
	}
	return errs
}

// relPath reports whether p is a path inside a folder: relative, without
// "..", "." or empty parts.
func relPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// headerRe is an HTTP header name.
var headerRe = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,100}$`)

// ValidHeader reports whether s is an HTTP header name.
func ValidHeader(s string) bool { return headerRe.MatchString(s) }

// ValidVerify reports whether s is a webhook verifier.
func ValidVerify(s string) bool { return slices.Contains(Verifiers, s) }

// hookErrors checks each hook is one kind (its own source, or a share of a
// box-wide one) with only that kind's fields, and delivers to a real app.
func hookErrors(m *Manifest) []FieldError {
	var errs []FieldError
	for _, name := range sortedKeys(m.Hooks) {
		h := m.Hooks[name]
		base := "/hooks/" + escapePointer(name)
		bad := func(field, msg string) {
			errs = append(errs, FieldError{Path: base + field, Message: fmt.Sprintf("hook %q: %s", name, msg)})
		}
		switch {
		case h.Verify == "" && h.Source == "":
			bad("", "set verify (the hook is its own source: "+strings.Join(Verifiers, ", ")+") or source (a box-wide source, from tiffin hooks sources list)")
		case h.Verify != "" && h.Source != "":
			bad("/source", "set verify or source, not both: verify makes the hook its own source, source takes a share of a box-wide one")
		}
		if h.Source != "" && (!slugRe.MatchString(h.Source) || len(h.Source) > 40) {
			bad("/source", fmt.Sprintf("source %q is not a source name (%s)", h.Source, patternHints[slugRe.String()]))
		}
		if h.Source == "" {
			if h.Match != "" {
				bad("/match", "match picks this project's events on a box-wide source; it needs source")
			}
			if len(h.Products) > 0 {
				bad("/products", "products route a box-wide Stripe source's events; they need source")
			}
		}
		for i, p := range h.Products {
			if !strings.HasPrefix(p, "prod_") && !strings.HasPrefix(p, "price_") || len(p) > 100 {
				errs = append(errs, FieldError{Path: fmt.Sprintf("%s/products/%d", base, i), Message: fmt.Sprintf("hook %q: %q is not a Stripe product or price id (prod_..., price_...)", name, p)})
			}
		}
		if len(h.Match) > 200 {
			bad("/match", "match is at most 200 characters")
		}
		if h.Verify == VerifyHMAC {
			if h.Header == "" {
				bad("/header", "an hmac hook names the header its sender signs in, e.g. \"X-Signature\"")
			}
		} else {
			for _, f := range [][2]string{{"header", h.Header}, {"encoding", h.Encoding}, {"idHeader", h.IDHeader}} {
				if f[1] != "" {
					bad("/"+f[0], f[0]+" is for verify \"hmac\" only; the other verifiers know their headers")
				}
			}
		}
		for _, f := range [][2]string{{"header", h.Header}, {"idHeader", h.IDHeader}} {
			if f[1] != "" && !headerRe.MatchString(f[1]) {
				bad("/"+f[0], fmt.Sprintf("%q is not an HTTP header name", f[1]))
			}
		}
		if h.Path == "" {
			if h.App != "" {
				bad("/app", "app needs a path: without one, events stay in the inbox for the box itself (revenue) and no app gets them")
			}
			continue
		}
		if h.App == "" {
			bad("/app", "set app: the project has several apps and none is named \"web\"")
			continue
		}
		if _, ok := m.Apps[h.App]; !ok {
			msg := fmt.Sprintf("hook %q delivers to app %q, which is not defined in \"apps\"", name, h.App)
			if len(m.Apps) > 0 {
				msg += "; defined apps: " + quoteList(sortedKeys(m.Apps))
			}
			errs = append(errs, FieldError{Path: base + "/app", Message: msg})
		}
	}
	return errs
}
