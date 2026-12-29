package change

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/shiptiffin/tiffin/internal/manifest"
)

// Classify assigns a risk tier to one op, with a plain-words reason.
// The rule of thumb: anything that can destroy data that no inverse can
// bring back is irreversible; anything that exposes data to the outside
// world is outbound; the rest can be undone by applying the inverse.
func Classify(op Op) (Tier, string) {
	kind, name := Kind(op.Address), Name(op.Address)
	switch op.Action {
	case Create:
		if kind == KindEmptied {
			return TierIrreversible, "deletes all data in " + partNoun(name) + "; it can be restored for 7 days, then it is gone for good"
		}
		if kind == KindReadOnly {
			return TierReversible, "stops the project's database writes and file uploads; undo lifts it"
		}
		if kind == KindStopped {
			return TierReversible, "stops every app of the project (its data stays); undo starts them again"
		}
		if kind == KindService && name == "analytics" {
			if t, why, ok := attributionReason(nil, op.After); ok {
				return t, why
			}
		}
		return TierReversible, "new " + kindNoun(kind, name) + "; undo deletes it"
	case Delete:
		switch kind {
		case KindService:
			switch name {
			case "auth":
				return TierIrreversible, "deletes every user account, session and organization of the project"
			case "analytics":
				return TierReversible, "stops collecting analytics; what was collected stays for its retention (tiffin analytics delete removes it)"
			case "email":
				return TierReversible, "removes the email service; undo restores it"
			case "mailroom":
				return TierReversible, "stops the signup forms and the emails that go out by themselves; people and what they agreed to are kept, and undo restores it"
			case "payments":
				return TierReversible, "stops selling on the site and answers no more questions about who paid; orders are kept, running subscriptions go on in Stripe, and undo restores it"
			}
			if name == "postgres" {
				return TierIrreversible, "deletes the database and all its data (a snapshot is kept for 7 days, then gone for good)"
			}
			if name == "storage" {
				return TierIrreversible, "removes the project's storage key; its buckets go with their own deletes (kept in the trash for 7 days)"
			}
			return TierIrreversible, fmt.Sprintf("deletes the %s service and all its data", name)
		case KindCron:
			return TierReversible, fmt.Sprintf("removes cron %q; undo restores it", name)
		case KindHook:
			return TierReversible, fmt.Sprintf("removes hook %q: its events are no longer taken or delivered (a source of its own answers 404); undo restores it", name)
		case KindQueue:
			return TierIrreversible, fmt.Sprintf("deletes queue %q and any jobs still waiting or dead in it", name)
		case KindTopic:
			return TierReversible, fmt.Sprintf("removes topic %q and its subscribers; undo restores them", name)
		case KindBucket:
			return TierIrreversible, fmt.Sprintf("deletes bucket %q and every file in it (kept in the trash for 7 days, then gone for good)", name)
		case KindProject:
			return TierIrreversible, "deletes the project"
		case KindApp:
			return TierReversible, fmt.Sprintf("stops and removes app %q; its builds are kept so undo restores it", name)
		case KindReadOnly:
			return TierReversible, "lets the project write again; undo makes it read-only again"
		case KindStopped:
			return TierReversible, "starts the project's apps again; undo stops them"
		case KindEmptied:
			return TierIrreversible, "puts back the data deleted from " + partNoun(name) + ", replacing what it holds now"
		default:
			return TierReversible, "removes " + kindNoun(kind, name) + "; undo restores it"
		}
	case Update:
		switch kind {
		case KindEmptied:
			return TierIrreversible, "deletes all data in " + partNoun(name) + " again; it can be restored for 7 days, and the data deleted before can't be any more"
		case KindService:
			if name == "postgres" {
				if dropped := droppedExtensions(op.Before, op.After); len(dropped) > 0 {
					return TierIrreversible, "drops Postgres extension(s) " + strings.Join(dropped, ", ") + " and every column, index or job that uses them"
				}
			}
			if name == "analytics" && shortenedRetention(op.Before, op.After) {
				return TierIrreversible, "shortens analytics retention and deletes events older than the new limit"
			}
			if name == "analytics" {
				if t, why, ok := attributionReason(op.Before, op.After); ok {
					return t, why
				}
			}
		case KindProject:
			a, b := projectSpec(op.Before), projectSpec(op.After)
			if keptVersions(b) < keptVersions(a) {
				return TierReversible, fmt.Sprintf("keeps %d earlier versions of each app instead of %d: the extra ones are removed at its next deploy or within the hour, "+
					"and undo restores the setting, not them; no app restarts", keptVersions(b), keptVersions(a))
			}
			if !reflect.DeepEqual(a.Resources, b.Resources) {
				return TierReversible, "changes the project's share of the box; applies live without restarting apps, and undo restores the previous limits"
			}
			if untitled, untitledB := a, b; a.Title != b.Title {
				untitled.Title, untitledB.Title = "", ""
				if reflect.DeepEqual(untitled, untitledB) {
					return TierReversible, "changes the title lists show for the project; its name, addresses and data stay as they are, and undo restores the previous title"
				}
			}
			return TierReversible, "changes the project's settings; applies without restarting apps, and undo restores the previous settings"
		case KindSecret:
			return TierReversible, "replaces secret " + name + "'s value; undo restores the previous value"
		case KindBucket:
			if becamePublic(op.Before, op.After) {
				return TierOutbound, fmt.Sprintf("makes bucket %q publicly readable by anyone with a link", name)
			}
		}
		return TierReversible, "updates " + kindNoun(kind, name) + "; undo restores the previous settings"
	}
	return Tier("unknown"), "unknown action"
}

// partNoun is an always-on part as the dashboard names it.
func partNoun(name string) string {
	switch name {
	case "postgres":
		return "the database"
	case "valkey":
		return "KV"
	case "storage":
		return "Files"
	}
	return name
}

func kindNoun(kind, name string) string {
	switch kind {
	case KindProject:
		return "project"
	case KindEnv:
		return "env var " + name
	case KindSecret:
		return "secret " + name
	case KindReadOnly:
		return "read-only hold"
	case KindStorageLimit:
		return "storage limit"
	case KindStopped:
		return "stop"
	case KindEmptied:
		return "deleted data of " + partNoun(name)
	case KindService:
		return name + " service"
	}
	return kind + " " + name
}

func droppedExtensions(before, after json.RawMessage) []string {
	var a, b struct {
		Extensions []string `json:"extensions"`
	}
	_ = json.Unmarshal(before, &a)
	_ = json.Unmarshal(after, &b)
	var dropped []string
	for _, e := range a.Extensions {
		if !slices.Contains(b.Extensions, e) {
			dropped = append(dropped, e)
		}
	}
	return dropped
}

func projectSpec(raw json.RawMessage) ProjectSpec {
	var ps ProjectSpec
	_ = json.Unmarshal(raw, &ps)
	return ps
}

// keptVersions is how many earlier production builds a project spec keeps
// each app (before disk pressure).
func keptVersions(ps ProjectSpec) int {
	if ps.KeepVersions == nil {
		return manifest.DefaultKeepVersions
	}
	return *ps.KeepVersions
}

func becamePublic(before, after json.RawMessage) bool {
	var a, b struct {
		Public bool `json:"public"`
	}
	_ = json.Unmarshal(before, &a)
	_ = json.Unmarshal(after, &b)
	return !a.Public && b.Public
}

func shortenedRetention(before, after json.RawMessage) bool {
	var a, b struct {
		RetentionDays int `json:"retentionDays"`
	}
	_ = json.Unmarshal(before, &a)
	_ = json.Unmarshal(after, &b)
	return b.RetentionDays < a.RetentionDays
}
