package change

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/manifest"
)

// Resource address kinds.
const (
	KindProject = "project"
	KindApp     = "app"
	KindService = "service"
	KindBucket  = "bucket"
	KindEnv     = "env"
	KindQueue   = "queue"
	KindTopic   = "topic"
	KindCron    = "cron"
	KindHook    = "hook"
	KindDomain  = "domain"
	// KindSecret is a secret env var. Manifests never list secrets: their
	// spec is the value sealed to the box's key (see platform.Secrets), set
	// and removed by the secrets API, and kept by every manifest plan.
	KindSecret = "secret"
	// KindReadOnly ("readonly", one per project) is a hold on a project's
	// writes: its database refuses writes and its buckets refuse uploads.
	// The box sets and lifts it (data disk nearly full, or the project over
	// its storage limit); undoing that change lifts it by hand. Manifests
	// never list it, and every manifest plan keeps it.
	KindReadOnly = "readonly"
	// KindStorageLimit ("storagelimit", one per project) is the project's
	// own storage limit, set by the box owner (storage quota set): spec
	// {"maxBytes": N}, N > 0 bytes or -1 for none. Without one the box
	// default applies. Manifests never list it, and every manifest plan
	// keeps it.
	KindStorageLimit = "storagelimit"
	// KindStopped ("stopped", one per project) stops every app of the
	// project and keeps them stopped (deploys and restarts are refused)
	// until it is removed: a project moved to another box stays on the old
	// one this way, its data intact. Undoing the change starts the apps
	// again. Manifests never list it, and every manifest plan keeps it.
	KindStopped = "stopped"
	// KindEmptied ("emptied/postgres", "emptied/valkey", "emptied/storage")
	// is "Delete all data" of one always-on part: making or updating it
	// empties the part (its data is kept DataKeep, then gone for good);
	// deleting it, or undoing the change that made it, puts that data back.
	// Spec: EmptiedSpec. Manifests never list it, and every manifest plan
	// keeps it.
	KindEmptied = "emptied"
)

// EmptyParts are the parts "Delete all data" empties, by service name.
var EmptyParts = []string{"postgres", "valkey", "storage"}

// DataKeep is how long the data a "Delete all data" took is kept, so it can
// be restored.
const DataKeep = 7 * 24 * time.Hour

// EmptiedSpec is an emptied/<part> resource's spec. Version is the
// project's version when the data was deleted: it tells one delete from
// the next, so a confirm binds to exactly one.
type EmptiedSpec struct {
	Version int64 `json:"version"`
}

// EmptyAddress is the resource that empties a part: "emptied/postgres".
func EmptyAddress(part string) string { return KindEmptied + "/" + part }

// Unmanaged reports whether resources of this address are outside the
// manifest (secrets, read-only holds, storage limits): a manifest plan keeps
// them as they are.
func Unmanaged(address string) bool {
	k := Kind(address)
	return k == KindSecret || k == KindReadOnly || k == KindStorageLimit || k == KindStopped || k == KindEmptied
}

// ProjectSpec is the spec of the "project" resource: project-wide settings.
// A project without any is "{}".
type ProjectSpec struct {
	// Title is the name people read, shown beside the slug in lists ("":
	// none, see manifest.Manifest.Title).
	Title string `json:"title,omitempty"`
	// Resources is the project's budget (nil: automatic).
	Resources *manifest.Resources `json:"resources,omitempty"`
	// SleepAfter is when idle production apps sleep ("": never).
	SleepAfter string `json:"sleepAfter,omitempty"`
	// DeployAddresses: who may open its deploys' own addresses ("":
	// signed-in, see manifest.Manifest.DeployAddresses).
	DeployAddresses string `json:"deployAddresses,omitempty"`
	// KeepVersions: how many earlier production builds each app keeps
	// (nil: the default, see manifest.Manifest.KeepVersions).
	KeepVersions *int `json:"keepVersions,omitempty"`
}

// Kind returns the kind part of an address ("app/web" → "app").
func Kind(address string) string {
	k, _, _ := strings.Cut(address, "/")
	return k
}

// Name returns the name part of an address ("app/web" → "web").
func Name(address string) string {
	_, n, _ := strings.Cut(address, "/")
	return n
}

// Resources flattens a normalized manifest into addressable resources.
// Every project has a "project" resource so an empty project still exists.
func Resources(m *manifest.Manifest) (map[string]Resource, error) {
	out := map[string]Resource{}
	add := func(addr string, spec any) error {
		b, err := compact(spec)
		if err != nil {
			return err
		}
		out[addr] = Resource{Address: addr, Spec: b}
		return nil
	}
	if err := add(KindProject, ProjectSpec{Title: m.Title, Resources: m.Resources, SleepAfter: m.SleepAfter, DeployAddresses: m.DeployAddresses,
		KeepVersions: m.KeepVersions}); err != nil {
		return nil, err
	}
	for name, app := range m.Apps {
		if err := add(KindApp+"/"+name, app); err != nil {
			return nil, err
		}
	}
	for k, v := range m.Env {
		if err := add(KindEnv+"/"+k, v); err != nil {
			return nil, err
		}
	}
	s := m.Services
	if s.Postgres != nil {
		if err := add(KindService+"/postgres", s.Postgres); err != nil {
			return nil, err
		}
	}
	if s.Valkey != nil {
		if err := add(KindService+"/valkey", s.Valkey); err != nil {
			return nil, err
		}
	}
	if s.Storage != nil {
		if err := add(KindService+"/storage", struct{}{}); err != nil {
			return nil, err
		}
		for name, b := range s.Storage.Buckets {
			if err := add(KindBucket+"/"+name, b); err != nil {
				return nil, err
			}
		}
	}
	if s.Auth != nil {
		if err := add(KindService+"/auth", s.Auth); err != nil {
			return nil, err
		}
	}
	if s.Email != nil {
		if err := add(KindService+"/email", s.Email); err != nil {
			return nil, err
		}
	}
	if s.Analytics != nil {
		if err := add(KindService+"/analytics", s.Analytics); err != nil {
			return nil, err
		}
	}
	if s.Payments != nil {
		if err := add(KindService+"/payments", s.Payments); err != nil {
			return nil, err
		}
	}
	if s.Mailroom != nil {
		if err := add(KindService+"/mailroom", s.Mailroom); err != nil {
			return nil, err
		}
	}
	for name, q := range m.Queues {
		if err := add(KindQueue+"/"+name, q); err != nil {
			return nil, err
		}
	}
	for name, t := range m.Topics {
		if err := add(KindTopic+"/"+name, t); err != nil {
			return nil, err
		}
	}
	for name, c := range m.Crons {
		if err := add(KindCron+"/"+name, c); err != nil {
			return nil, err
		}
	}
	for name, h := range m.Hooks {
		if err := add(KindHook+"/"+name, h); err != nil {
			return nil, err
		}
	}
	for name, d := range m.Domains {
		if err := add(KindDomain+"/"+name, d); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// compact marshals v to compact JSON with sorted map keys and no HTML escaping.
func compact(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), nil
}

// Diff computes the ops that turn current into desired, sorted so creates of
// containers come before their contents and deletes come after.
func Diff(current, desired map[string]Resource) []Op {
	var ops []Op
	for addr, want := range desired {
		have, ok := current[addr]
		switch {
		case !ok:
			ops = append(ops, Op{Action: Create, Address: addr, After: want.Spec})
		case !jsonEqual(have.Spec, want.Spec):
			ops = append(ops, Op{Action: Update, Address: addr, Before: have.Spec, After: want.Spec, Fields: changedFields(have.Spec, want.Spec)})
		}
	}
	for addr, have := range current {
		if _, ok := desired[addr]; !ok {
			ops = append(ops, Op{Action: Delete, Address: addr, Before: have.Spec})
		}
	}
	sortOps(ops)
	for i := range ops {
		ops[i].Risk, ops[i].Reason = Classify(ops[i])
	}
	return ops
}

// order of kinds when creating; deletes run in reverse. Emptying a part
// comes after its service and buckets (it re-creates the buckets empty) and
// restoring it before they go. Queues come after
// apps (they push jobs into them), topics after the queues they fan out to,
// and crons and hooks (which deliver into apps) last.
var kindOrder = map[string]int{KindProject: 0, KindService: 1, KindBucket: 2, KindEnv: 3, KindSecret: 3, KindApp: 4, KindQueue: 5, KindTopic: 6, KindCron: 7, KindHook: 7, KindDomain: 8, KindStorageLimit: 9, KindReadOnly: 9, KindStopped: 9, KindEmptied: 3}

// SortOps orders ops: creates (containers first), updates, then deletes
// (contents first).
func SortOps(ops []Op) { sortOps(ops) }

func sortOps(ops []Op) {
	actionOrder := map[Action]int{Create: 0, Update: 1, Delete: 2}
	sort.SliceStable(ops, func(i, j int) bool {
		a, b := ops[i], ops[j]
		if a.Action != b.Action {
			return actionOrder[a.Action] < actionOrder[b.Action]
		}
		ka, kb := kindOrder[Kind(a.Address)], kindOrder[Kind(b.Address)]
		if ka != kb {
			if a.Action == Delete {
				return ka > kb
			}
			return ka < kb
		}
		return a.Address < b.Address
	})
}

func jsonEqual(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ca, _ := compact(x)
	cb, _ := compact(y)
	return bytes.Equal(ca, cb)
}

func changedFields(before, after json.RawMessage) []string {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(after, &b) != nil {
		return nil // scalar specs (env values) have no fields
	}
	set := map[string]bool{}
	for k, v := range a {
		if w, ok := b[k]; !ok || !jsonEqual(v, w) {
			set[k] = true
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			set[k] = true
		}
	}
	fields := make([]string, 0, len(set))
	for k := range set {
		fields = append(fields, k)
	}
	sort.Strings(fields)
	return fields
}

// AlwaysOnMissing says which always-on parts (manifest.AlwaysOn, and the
// bucket manifest.DefaultBucket) a project's desired resources would lack,
// as addresses. A desired state without a project resource is the project
// being deleted, which takes everything: nothing is missing then.
func AlwaysOnMissing(desired map[string]Resource) []string {
	if _, ok := desired[KindProject]; !ok {
		return nil
	}
	var out []string
	for _, s := range manifest.AlwaysOn {
		if _, ok := desired[KindService+"/"+s]; !ok {
			out = append(out, KindService+"/"+s)
		}
	}
	if _, ok := desired[KindBucket+"/"+manifest.DefaultBucket]; !ok {
		out = append(out, KindBucket+"/"+manifest.DefaultBucket)
	}
	return out
}

// AlwaysOnResources are the always-on parts with their default settings,
// for a project that has none of them yet.
func AlwaysOnResources(project string) map[string]Resource {
	res, _ := Resources(manifest.Normalize(&manifest.Manifest{Project: project}))
	out := map[string]Resource{}
	for addr, r := range res {
		if addr != KindProject {
			out[addr] = r
		}
	}
	return out
}

// ErrAlwaysOn refuses a desired state without an always-on part.
func ErrAlwaysOn(missing []string) error {
	return &PreconditionError{Address: strings.Join(missing, ", "), Detail: "Database, KV, Files (with its bucket " + manifest.DefaultBucket +
		"), Email and Analytics are always there and can't be removed. To empty one, use Delete all data " +
		"(POST /v1/projects/{project}/data/{part}/empty); to remove everything, delete the project"}
}

// RestoreExpired refuses ops that would restore data a "Delete all data"
// took after DataKeep, when it is gone: deleting an emptied/<part> resource
// whose spec says when. at is when each version's delete happened (by
// version, from the change log); unknown versions pass.
func RestoreExpired(ops []Op, deletedAt func(part string, version int64) (time.Time, bool), now time.Time) error {
	for _, o := range ops {
		if o.Action != Delete || Kind(o.Address) != KindEmptied {
			continue
		}
		var s EmptiedSpec
		if json.Unmarshal(o.Before, &s) != nil {
			continue
		}
		if at, ok := deletedAt(Name(o.Address), s.Version); ok && now.Sub(at) > DataKeep {
			return &PreconditionError{Address: o.Address, Detail: fmt.Sprintf("the data deleted on %s was kept for 7 days and is gone now; there is nothing to restore",
				at.UTC().Format("2 January 2006"))}
		}
	}
	return nil
}

// ProjectTitle is the title in a project's resources ("": none).
func ProjectTitle(res map[string]Resource) string {
	var ps ProjectSpec
	if r, ok := res[KindProject]; ok {
		_ = json.Unmarshal(r.Spec, &ps)
	}
	return ps.Title
}

// WithTitle returns the project's resources with its title set to title
// ("" clears it), the rest of its settings as they are.
func WithTitle(res map[string]Resource, title string) (map[string]Resource, error) {
	var ps ProjectSpec
	if r, ok := res[KindProject]; ok {
		if err := json.Unmarshal(r.Spec, &ps); err != nil {
			return nil, fmt.Errorf("resource %s: %w", KindProject, err)
		}
	}
	ps.Title = title
	spec, err := compact(ps)
	if err != nil {
		return nil, err
	}
	res[KindProject] = Resource{Address: KindProject, Spec: spec}
	return res, nil
}
