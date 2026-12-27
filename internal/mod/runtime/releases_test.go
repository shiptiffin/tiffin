package runtime

import (
	"context"
	"encoding/json"
	"sort"
	"testing"

	"github.com/shiptiffin/tiffin/internal/mod/releases"
)

// Production going live is noted each time, a rollback too; previews and
// restarts are not.
func TestReleasesAreNoted(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	noted := func() (out []releases.Release) {
		t.Helper()
		kv, err := h.r.p.DB.KVList(ctx, "releases")
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range kv {
			var r releases.Release
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].LiveAt.Before(out[j].LiveAt) })
		return out
	}
	v1 := h.deploy("api", "", map[string]string{"index.ts": "1"})
	v2 := h.deploy("api", "", map[string]string{"index.ts": "2"})
	h.deploy("api", "feat", map[string]string{"index.ts": "3"})
	if _, err := h.r.rollback(ctx, "shop", "api", v1.ID); err != nil {
		t.Fatal(err)
	}
	got := noted()
	if len(got) != 3 || got[0].Deploy != v1.ID || got[1].Deploy != v2.ID || got[2].Deploy != v1.ID ||
		got[1].Kind != releases.Deploy || got[2].Kind != releases.Rollback || got[0].Version != 1 || got[1].Version != 2 {
		t.Fatalf("noted %+v", got)
	}

	// A box from before the history starts it from its deploy records, once.
	_ = h.r.p.DB.KVDelete(ctx, "runtime", "releases-noted")
	kv, _ := h.r.p.DB.KVList(ctx, "releases")
	for k := range kv {
		_ = h.r.p.DB.KVDelete(ctx, "releases", k)
	}
	for range 2 {
		if err := h.r.noteEarlierReleases(ctx); err != nil {
			t.Fatal(err)
		}
	}
	got = noted()
	seen := map[string]bool{}
	for _, r := range got {
		seen[r.Deploy] = true
	}
	if len(got) < 2 || !seen[v1.ID] || !seen[v2.ID] || len(seen) != 2 {
		t.Fatalf("from the records: %+v", got)
	}
}
