package payments

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
)

// A key that may not make products is named in the plan and the status, not
// by the first buyer; trying it leaves nothing behind in Stripe.
func TestKeyLacks(t *testing.T) {
	f := selling(t)
	ctx := context.Background()
	f.m.full = nil // connecting asked already
	a, err := hooks.PeekAccount(ctx, "shop", "", false)
	if err != nil {
		t.Fatal(err)
	}
	made := func() int { f.st.mu.Lock(); defer f.st.mu.Unlock(); return len(f.st.objs) }
	was := made()

	f.st.deny = "products"
	if got := f.m.lacks(ctx, a); !slices.Equal(got, []string{"Products: Write"}) {
		t.Fatalf("lacks %v", got)
	}
	s, err := f.m.spec(ctx, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if _, p := f.m.problems(ctx, "shop", s); !strings.Contains(strings.Join(p, "\n"), "lacks Products: Write") {
		t.Fatalf("status: %v", p)
	}
	_, res, err := f.p.DB.Load(ctx, "shop")
	if err != nil {
		t.Fatal(err)
	}
	plan := &change.Plan{Ops: []change.Op{{Address: change.KindService + "/payments"}}}
	if w := f.m.PlanWarnings(ctx, f.p, "shop", plan, res); len(w) != 2 || !strings.Contains(w[1], "lacks Products: Write") {
		t.Fatalf("plan: %v", w)
	}

	f.st.deny = "billing_portal" // two calls, one permission
	if got := f.m.lacks(ctx, a); !slices.Equal(got, []string{"Customer portal: Write"}) {
		t.Fatalf("lacks %v", got)
	}

	f.st.deny = "charges"
	if got := f.m.lacks(ctx, a); !slices.Equal(got, []string{"Charges and Refunds: Write"}) {
		t.Fatalf("lacks %v", got)
	}

	f.st.deny = "" // added in Stripe: it counts at once
	if got := f.m.lacks(ctx, a); got != nil {
		t.Fatalf("lacks %v", got)
	}
	if n := made(); n != was {
		t.Fatalf("trying the key made %d objects", n-was)
	}
}
