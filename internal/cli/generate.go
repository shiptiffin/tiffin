package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/spf13/cobra"
)

// generate adds one command per API operation, at the operation's CLI path.
// Hand-written commands win: a path that already exists is skipped.
func (a *app) generate(root *cobra.Command, spec *api.API) {
	oapi := spec.OpenAPI()
	for _, o := range spec.Operations() {
		words := api.CLIPath(o)
		if len(words) == 1 && words[0] == "-" {
			continue // dashboard-only operation
		}
		parent := root
		for _, w := range words[:len(words)-1] {
			parent = subgroup(parent, w)
		}
		leaf := words[len(words)-1]
		if find(parent, leaf) != nil {
			continue
		}
		parent.AddCommand(a.opCommand(oapi, o, leaf, func(n string) bool { return root.PersistentFlags().Lookup(n) != nil }))
	}
}

func find(parent *cobra.Command, name string) *cobra.Command {
	for _, c := range parent.Commands() {
		if c.Name() == name {
			return c
		}
	}
	return nil
}

func subgroup(parent *cobra.Command, name string) *cobra.Command {
	if c := find(parent, name); c != nil {
		return c
	}
	c := &cobra.Command{Use: name, Short: groupShort[parent.Name()+" "+name]}
	if c.Short == "" {
		c.Short = groupShort[name]
	}
	if c.Short == "" {
		c.Short = "Manage " + name
	}
	parent.AddCommand(c)
	return c
}

var groupShort = map[string]string{
	"projects":      "See projects and their current state",
	"changes":       "See, inspect and undo changes",
	"tokens":        "Create, list and revoke API keys",
	"audit":         "See security events",
	"schema":        "Print JSON Schemas",
	"mailroom":      "People who signed up, the emails that go to them, announcements",
	"payments":      "Sell on a project's site: Stripe accounts, orders, refunds",
	"secrets":       "Set and remove a project's secret env vars",
	"passkeys":      "List and remove the passkeys people sign in with",
	"server-access": "The SSH keys that log in to the server as root: list, add, remove",
	"people":        "Invite people and manage their roles",
	"session":       "Dashboard sessions",
	"sessions":      "See where people are signed in to the dashboard, and sign them out",
	"db":            "Inspect a project's Postgres database, or reach it from this computer",
	"kv":            "Browse a project's KV keys, or reach them from this computer",
	"branches":      "Clone and drop preview database branches",
	"snapshots":     "List and restore database snapshots",
	"data":          "Delete all data in a project's Database, KV or Files, and restore it within 7 days",
	"backups":       "List backups and set the backup schedule",
	"storage":       "Buckets, files, presigned links and quotas",
	"email":         "Send mail, read the dev inbox, set up a relay",
	"apps":          "Apps, deploys, rollbacks and logs",
	"deploys":       "List and inspect deploys",
	"queues":        "Jobs, queues, topics and dead letters",
	"queue":         "Send jobs and manage queues, topics, crons and dead letters",
	"dlq":           "Replay jobs from the dead-letter queue",
	"topics":        "Topics and their subscribers",
	"crons":         "Scheduled calls into your apps",
	"hooks":         "Inbound webhooks: sources, events, replay",
	"hooks sources": "Webhook sources: create, set secrets and Stripe keys",
	"hooks events":  "List and show inbound webhook events",
	"runs":          "Workflow runs",
	"events":        "Send events that workflows wait for",
	"jobs":          "Inspect, retry and cancel jobs",
	"workflows":     "Durable workflow runs, events and approvals",
	"metrics":       "Box and app metrics",
	"logs":          "Search and tail logs",
	"errors":        "Errors reported by your apps",
	"alerts":        "Alert rules and history",
	"analytics":     "Visitors, pageviews and events",
	"experiments":   "Try versions of something on visitors and see which does better",
	"auth":          "Your apps' users, sessions and organizations",
	"protect":       "Rate limits, bans, the bot challenge and under-attack mode",
	"git":           "The box's git remote for push-to-deploy",
	"github":        "Connect GitHub: deploy on push, a preview per pull request",
	"issues":        "Errors your apps reported, grouped into issues",
	"traces":        "Request traces your apps sent over OpenTelemetry",
	"observe":       "Observability settings and overview",
	"monitor":       "Have someone outside notice when this box stops answering",
	"previews":      "Preview deploys: list, sleep and delete",
	"templates":     "Starter apps to create a project from",
	"box":           "This machine: CPU, memory, disks and what each service and app uses",
	"domains":       "A project's own domains: add, remove, list and check DNS",
	"dns":           "DNS providers (Cloudflare) and records the box sets for you",
	"exports":       "List, inspect and delete box exports",
	"imports":       "List, inspect, apply and discard uploaded box exports",
	"update":        "Tiffin's own updates: status, check, apply now, and settings",
	// Groups of the same word under projects (parent + " " + word).
	"projects exports":    "Inspect project exports",
	"projects imports":    "Apply or discard an uploaded project export",
	"projects jobs":       "Follow a duplicate or an import",
	"projects icon":       "A project's icon: the app's own, an uploaded image, or its letters",
	"backups offsite":     "Copy backups off the box to an S3-compatible bucket, encrypted",
	"projects appearance": "A project's colour",
	// Groups whose word means something else at the top ("email box" is
	// not "box"), or that would otherwise read "Manage <word>".
	"email box":            "Who the box's own mail comes from, and the mail it sent",
	"email domain":         "Check the box's sending domain DNS",
	"email messages":       "Read and clear the dev inbox",
	"email rate-limit":     "A project's send rate limit",
	"email relay":          "The SMTP relay production mail goes through: set, test, remove",
	"email sending-domain": "A project's own sending domain",
	"email suppressions":   "Addresses mail is never sent to",
	"email webhooks":       "Delivery events from the relay's provider",
	"auth callback":        "Confirm an app's sign-in redirect URI is registered",
	"auth keys":            "An app's own keys for a sign-in provider",
	"auth orgs":            "A project's organizations",
	"auth providers":       "The box-wide keys for sign-in providers (Google, GitHub...)",
	"auth users":           "A project's users: list, ban, sign out",
	"box settings":         "How the box is shared",
	"observe settings":     "Retention, trace sampling and where alerts go",
	"dns records":          "A zone's DNS records",
	"alerts rules":         "Alert rules: list, create, delete",
	"kv hash":              "Set and delete a hash's fields",
	"kv list":              "Change a list's items: push, set, remove",
	"kv stream":            "Change a stream: add, delete, trim",
	"kv zset":              "Change a sorted set: add, score, remove",
	"storage objects":      "Files in a bucket: list, read, upload, move, delete",
	"storage quota":        "A project's storage limit, and the box's default",
	"storage trash":        "Deleted buckets: list and purge",
	"workflows approvals":  "Workflow steps waiting for a person's decision",
	"maintenance":          "Postgres minor updates",
	"manifest":             "Turn a manifest into tiffin.config.ts",
}

// switchFlags give a generated command a flag that sends the call to a
// sibling operation with the same inputs: `tiffin sql --write` is
// `tiffin sql write` (the path gains the suffix).
var switchFlags = map[string]struct{ flag, suffix, usage string }{
	"sql": {"write", "/write", "allow writes: runs as sql write (needs full access; the database is snapshotted first)"},
}

// trailingArg lets a command take one body field or query parameter as a
// last positional argument: `tiffin sql shop "select 1"` is
// `--sql "select 1"`, `tiffin kv get shop greet` is `--key greet`,
// `tiffin server-access add "$(cat ~/.ssh/id_ed25519.pub)"` is `--keys ...`.
var trailingArg = map[string]string{"sql": "sql", "sql-write": "sql", "kv-get": "key", "monitor-set": "url",
	"server-key-add": "keys", "server-key-remove": "fingerprint", "project-title": "title"}

// examples replace a generated command's example where a sample reads
// better than the bare command (a JSON body, say).
var examples = map[string]string{
	"analytics-next":         "  tiffin analytics next --project shop --app web --after page:/pricing --period 7d",
	"analytics-journeys":     "  tiffin analytics journeys --project shop --period 24h --outcome bounced",
	"analytics-box-journeys": "  tiffin analytics box-journeys --period 7d",
	"analytics-paths":        "  tiffin analytics paths --project shop --period 7d --device mobile",
	"desk-set":               "  tiffin desk set shop --enabled --notes \"Refunds within 30 days.\"\n  tiffin desk set shop --hide /app/*,/checkout\n  tiffin desk set shop --set-model claude-sonnet-5-6",
	"desk-models":            "  tiffin desk models --project shop",
	"desk-ask":               "  tiffin desk ask shop --question \"How much does it cost?\"",
	"desk-key":               "  tiffin desk key --key \"$ANTHROPIC_API_KEY\"\n  tiffin desk key --from shop\n  tiffin desk key --from shop --provider openai",
	"desk-limits":            "  tiffin desk limits --daily-dollars 5",
	"desk-chats":             "  tiffin desk chats --project shop --show unanswered",
	"experiments-list":       "  tiffin experiments list shop",
	"experiments-show":       "  tiffin experiments show shop price-on-home",
	"experiments-draft":      "  tiffin experiments draft shop --key price-on-home --question \"Does showing the price send more people on?\" --versions \"No price\" --versions \"Price under the button\" --pages / --goal page:/start --guard outcome:bought",
	"experiments-start":      "  tiffin experiments start shop price-on-home",
	"experiments-stop":       "  tiffin experiments stop shop price-on-home --why \"The page was down for a day.\"",
	"experiments-finish":     "  tiffin experiments finish shop price-on-home --lesson \"People go on when they know what it costs.\"",
	"analytics-funnel":       "  tiffin analytics funnel --project shop --steps page:/,page:/pricing,Signup --period 7d",
	"dns-records-delete": "  tiffin dns records delete --records '[{\"type\":\"A\",\"name\":\"old.example.com\"}]'\n" +
		"  tiffin dns records delete --records '[{\"type\":\"TXT\",\"name\":\"example.com\",\"value\":\"google-site-verification=abc\"}]'",
}

type bodyFlag struct {
	name string
	kind string // string | integer | boolean | array | json (any JSON, as text)
	flag string // the CLI flag (usually the kebab-case name)
	// words are the string values a "word or list" field takes as a bare
	// string (projects: "all" or a list): --projects all sends "all".
	words []string
	// file: a base64 field (an image, say) also takes @path, which sends
	// that file's bytes.
	file bool
}

// wordOrList returns the enum of a oneOf {string enum, array of strings}
// schema, such as an API key's projects ("all" or a list).
func wordOrList(s *huma.Schema) ([]string, bool) {
	if s == nil || len(s.OneOf) != 2 {
		return nil, false
	}
	var words []string
	list := false
	for _, o := range s.OneOf {
		switch {
		case o.Type == "string" && len(o.Enum) > 0:
			for _, e := range o.Enum {
				if w, ok := e.(string); ok {
					words = append(words, w)
				}
			}
		case o.Type == "array" && o.Items != nil && o.Items.Type == "string":
			list = true
		}
	}
	return words, list && len(words) > 0
}

// stringItems reports whether an array schema's items are strings, which a
// comma-separated flag can carry.
func stringItems(oapi *huma.OpenAPI, s *huma.Schema) bool {
	it := s.Items
	if it != nil && it.Ref != "" {
		it = oapi.Components.Schemas.SchemaFromRef(it.Ref)
	}
	return it != nil && it.Type == "string"
}

// exampleArgs gives path parameters sample values for a command's example
// ("shop", "web"), or their names where no sample reads better.
func exampleArgs(params []string) []string {
	samples := map[string]string{"project": "shop", "app": "web", "bucket": "uploads", "queue": "emails", "key": "greet", "sql": "\"select 1\"",
		"keys": "\"$(cat ~/.ssh/id_ed25519.pub)\"", "fingerprint": "SHA256:...", "title": "\"Shop storefront\""}
	out := make([]string, len(params))
	for i, p := range params {
		out[i] = orDefault(samples[p], "<"+p+">")
	}
	return out
}

func (a *app) opCommand(oapi *huma.OpenAPI, o *huma.Operation, leaf string, isGlobal func(flag string) bool) *cobra.Command {
	var pathParams []string
	var queryParams []*huma.Param
	for _, p := range o.Parameters {
		switch p.In {
		case "path":
			pathParams = append(pathParams, p.Name)
		case "query":
			queryParams = append(queryParams, p)
		}
	}
	use := leaf
	for _, p := range pathParams {
		use += " <" + p + ">"
	}
	trailing := trailingArg[o.OperationID]
	nargs := cobra.ExactArgs(len(pathParams))
	example := append(api.CLIPath(o), exampleArgs(pathParams)...)
	if trailing != "" {
		use += " [" + trailing + "]"
		nargs = cobra.RangeArgs(len(pathParams), len(pathParams)+1)
		example = append(example, exampleArgs([]string{trailing})...)
	}
	long := o.Summary
	if !strings.HasSuffix(long, "?") && !strings.HasSuffix(long, ".") {
		long += "."
	}
	long += "\n\n" + o.Description
	if api.Confirmable(o) {
		long += "\n\nWithout --confirm nothing changes: the plan is printed and the exit code is 4."
	}
	var required []string
	for _, p := range queryParams {
		if p.Required {
			required = append(required, p.Name)
		}
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: o.Summary,
		Long:  long,
		// A missing required query parameter is a usage error here, with the
		// usage line, not a 422 from the box.
		Args: func(c *cobra.Command, args []string) error {
			if err := nargs(c, args); err != nil {
				return err
			}
			for _, name := range required {
				if !c.Flags().Changed(flagName(name)) && (name != trailing || len(args) <= len(pathParams)) {
					return fmt.Errorf("missing --%s", flagName(name))
				}
			}
			return nil
		},
		Example: "  tiffin " + strings.Join(example, " "),
	}
	if ex, ok := examples[o.OperationID]; ok {
		cmd.Example = ex
	}
	query := map[string]*string{}
	for _, p := range queryParams {
		v := new(string)
		query[p.Name] = v
		def := ""
		if p.Schema != nil && p.Schema.Default != nil {
			def = fmt.Sprint(p.Schema.Default)
		}
		cmd.Flags().StringVar(v, flagName(p.Name), "", describe(p.Description, def))
		if p.Schema != nil && p.Schema.Type == "boolean" {
			cmd.Flags().Lookup(flagName(p.Name)).NoOptDefVal = "true" // --revoked means --revoked=true
		}
	}
	var flags []bodyFlag
	values := map[string]any{}
	var rawBody, bodyFile string
	if o.RequestBody != nil {
		if mt := o.RequestBody.Content["application/json"]; mt != nil && mt.Schema != nil {
			s := mt.Schema
			if s.Ref != "" {
				s = oapi.Components.Schemas.SchemaFromRef(s.Ref)
			}
			names := make([]string, 0, len(s.Properties))
			for n := range s.Properties {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				ps := s.Properties[n]
				if ps.Ref != "" {
					ps = oapi.Components.Schemas.SchemaFromRef(ps.Ref)
				}
				// A body field named like a global flag (--url, --home...)
				// gets the command's name in front (--git-url), so the global
				// flag keeps working.
				fn := flagName(n)
				if isGlobal(fn) {
					fn = leaf + "-" + fn
				}
				f := bodyFlag{name: n, kind: ps.Type, flag: fn}
				switch ps.Type {
				case "string":
					if n == "intent" && cmd.Flags().ShorthandLookup("m") == nil {
						// -m, as in apply and git commit: every op with an intent takes it.
						values[n] = cmd.Flags().StringP(fn, "m", "", ps.Description)
					} else if ps.ContentEncoding == "base64" {
						f.file = true
						values[n] = cmd.Flags().String(fn, "", ps.Description+" (@path sends a file)")
					} else {
						values[n] = cmd.Flags().String(fn, "", ps.Description)
					}
				case "integer":
					values[n] = cmd.Flags().Int(fn, 0, ps.Description)
				case "boolean":
					values[n] = cmd.Flags().Bool(fn, false, ps.Description)
				case "array":
					if stringItems(oapi, ps) {
						values[n] = cmd.Flags().StringSlice(fn, nil, ps.Description+" (comma-separated)")
						break
					}
					// Items that are not strings (objects, numbers, any JSON)
					// cannot be spelled comma-separated: the flag takes the
					// array as JSON.
					f.kind = "jsonarray"
					values[n] = cmd.Flags().String(fn, "", ps.Description+` (a JSON array, e.g. '[...]')`)
				default:
					if words, ok := wordOrList(ps); ok {
						f.kind, f.words = "array", words
						values[n] = cmd.Flags().StringSlice(fn, nil, ps.Description+" (comma-separated, or "+strings.Join(words, " or ")+")")
						break
					}
					if ps.Type != "" || len(ps.Properties) > 0 || len(ps.OneOf) > 0 || len(ps.AnyOf) > 0 {
						continue // objects come in through --body
					}
					// Any JSON (a job's payload, a workflow's input): taken as
					// JSON text, or as a plain string when it is not JSON.
					f.kind = "json"
					values[n] = cmd.Flags().String(fn, "", ps.Description+" (JSON)")
				}
				flags = append(flags, f)
			}
			cmd.Flags().StringVar(&rawBody, "body", "", "request body as JSON (merged under the flags)")
			cmd.Flags().StringVar(&bodyFile, "body-file", "", "read the request body from a JSON file (- for stdin)")
		}
	}
	var noWait bool
	if startsDeploy[o.OperationID] {
		cmd.Flags().BoolVar(&noWait, "no-wait", false, "return once the deploy is queued instead of waiting until it is live")
		cmd.Long += "\n\nThe CLI streams the build and waits until the deploy is live or failed, then prints its address and " +
			"link preview, as tiffin deploy does; --no-wait returns once it is queued."
	}
	sw, hasSwitch := switchFlags[o.OperationID]
	var switched bool
	if hasSwitch {
		cmd.Flags().BoolVar(&switched, sw.flag, false, sw.usage)
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		path := o.Path
		if switched {
			path += sw.suffix
		}
		for i, p := range pathParams {
			path = strings.ReplaceAll(path, "{"+p+"}", url.PathEscape(args[i]))
		}
		q := url.Values{}
		for name, v := range query {
			if cmd.Flags().Changed(flagName(name)) {
				q.Set(name, *v)
			}
		}
		var body any
		if o.RequestBody != nil {
			m := map[string]any{}
			if err := a.readBody(rawBody, bodyFile, m); err != nil {
				return err
			}
			for _, f := range flags {
				if !cmd.Flags().Changed(f.flag) {
					continue
				}
				switch v := values[f.name].(type) {
				case *string:
					m[f.name] = *v
					if f.kind == "json" && json.Valid([]byte(*v)) {
						m[f.name] = json.RawMessage(*v)
					}
					if f.kind == "jsonarray" {
						if t := strings.TrimSpace(*v); !strings.HasPrefix(t, "[") || !json.Valid([]byte(t)) {
							return &exitError{ExitInvalid, "--" + f.flag + " takes a JSON array, e.g. --" + f.flag + ` '[{"a":1}]'`}
						}
						m[f.name] = json.RawMessage(*v)
					}
					if path, ok := strings.CutPrefix(*v, "@"); ok && f.file {
						b, err := os.ReadFile(path)
						if err != nil {
							return &exitError{ExitInvalid, err.Error()}
						}
						m[f.name] = base64.StdEncoding.EncodeToString(b)
					}
				case *int:
					m[f.name] = *v
				case *bool:
					m[f.name] = *v
				case *[]string:
					if len(*v) == 1 && slices.Contains(f.words, (*v)[0]) {
						m[f.name] = (*v)[0]
					} else {
						m[f.name] = *v
					}
				}
			}
			if _, inQuery := query[trailing]; trailing != "" && !inQuery && len(args) > len(pathParams) {
				m[trailing] = args[len(pathParams)]
			}
			body = m
		}
		if _, inQuery := query[trailing]; inQuery && len(args) > len(pathParams) {
			q.Set(trailing, args[len(pathParams)])
		}
		if startsDeploy[o.OperationID] && !noWait {
			return a.callDeploy(cmd.Context(), o.Method, path, q, body)
		}
		return a.call(cmd.Context(), o.Method, path, q, body)
	}
	return cmd
}

// startsDeploy are the operations that queue a deploy. The CLI follows the
// deploy to the end, as tiffin deploy does, unless --no-wait.
var startsDeploy = map[string]bool{"deploy-github": true, "deploy-redeploy": true, "deploy-git": true, "deploy-template": true}

// callDeploy starts a deploy and follows it until it is live or failed.
func (a *app) callDeploy(ctx context.Context, method, path string, q url.Values, body any) error {
	c, err := a.client(ctx)
	if err != nil {
		return err
	}
	defer c.close()
	status, raw, err := c.do(ctx, method, path, q, body)
	if err != nil {
		return &exitError{ExitError, err.Error()}
	}
	var d rtDeploy
	if status/100 != 2 || json.Unmarshal(raw, &d) != nil || d.ID == "" {
		a.emit(status, raw)
		a.code = exitFor(status, raw)
		return nil
	}
	fd, check, err := a.finishDeploy(ctx, c, &d, false)
	if err != nil {
		return err
	}
	a.printDeploys([]*rtDeploy{fd}, map[string]string{fd.ID: check})
	if fd.Status != "live" {
		a.code = ExitError
	}
	return nil
}

func (a *app) readBody(raw, file string, into map[string]any) error {
	var data []byte
	switch {
	case file == "-":
		b, err := readAll(a.io.In)
		if err != nil {
			return err
		}
		data = b
	case file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			return &exitError{ExitInvalid, err.Error()}
		}
		data = b
	case raw != "":
		data = []byte(raw)
	default:
		return nil
	}
	if err := api.DecodeJSON(data, &into); err != nil { // numbers sent as written, not rounded through float64
		return &exitError{ExitInvalid, "request body is not a JSON object: " + err.Error()}
	}
	return nil
}

// flagName turns camelCase API names into kebab-case flags (ttlHours → ttl-hours).
func flagName(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('-')
			}
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func describe(desc, def string) string {
	if def != "" {
		return desc + " (default " + def + ")"
	}
	return desc
}

// call performs an API call, prints the result and sets the exit code.
func (a *app) call(ctx context.Context, method, path string, q url.Values, body any) error {
	c, err := a.client(ctx)
	if err != nil {
		return err
	}
	defer c.close()
	status, raw, err := c.do(ctx, method, path, q, body)
	if err != nil {
		return &exitError{ExitError, err.Error()}
	}
	a.emit(status, raw)
	a.code = exitFor(status, raw)
	return nil
}
