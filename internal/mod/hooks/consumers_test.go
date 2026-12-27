package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/platform"
)

// A consumer gets every event once it can take it: an outage costs no tries,
// a failure is tried again, and the app's delivery waits for neither.
func TestConsumers(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	old := consumers
	t.Cleanup(func() { consumers = old })
	consumers = nil
	var answer error
	var got []string
	Subscribe("sales", func(_ context.Context, e Event) error {
		if e.Project != "shop" {
			t.Errorf("%s came without its project", e.EventID)
		}
		if answer == nil {
			got = append(got, e.EventID)
		}
		return answer
	})
	now := time.Now()
	h.m.now = func() time.Time { return now }
	send := func(id string) *record {
		t.Helper()
		r := &record{Source: "pay", EventID: id, Provider: "stripe", Type: "charge.succeeded", ReceivedAt: now, Body: json.RawMessage(`{}`)}
		var err error
		if r.ID, _, err = h.m.st.insert(ctx, r); err != nil {
			t.Fatal(err)
		}
		r.Project = "shop" // routed; process saves it once the event is handed on
		if err := h.m.hand(ctx, r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	want := func(received, waiting, failed int64, taken int) {
		t.Helper()
		p, err := ProgressOf(ctx, "sales", "shop")
		if err != nil || p.Received != received || p.Waiting != waiting || p.Failed != failed || len(got) != taken {
			t.Fatalf("%+v %v, %d taken; want %d received, %d waiting, %d failed, %d taken", p, err, len(got), received, waiting, failed, taken)
		}
	}
	send("evt_1")
	want(1, 0, 0, 1)

	// The database is away for far longer than ten tries would last.
	answer = platform.ErrDatabaseStarting
	send("evt_2")
	send("evt_3")
	for range 100 {
		now = now.Add(time.Hour)
		h.m.takeAll(ctx)
	}
	want(3, 2, 0, 1)
	answer = nil
	h.m.takeAll(ctx)
	want(3, 0, 0, 3)
	if got[1] != "evt_2" || got[2] != "evt_3" {
		t.Fatalf("out of order: %v", got)
	}

	// A failure is tried again later, and given up after ten.
	answer = errors.New("Stripe said 500")
	r := send("evt_4")
	h.m.takeAll(ctx) // not its turn yet
	want(4, 1, 0, 3)
	for range maxRouteTrys {
		now = now.Add(2 * time.Hour)
		h.m.takeAll(ctx)
	}
	want(4, 0, 1, 3)
	answer = nil
	if err := h.m.hand(ctx, r); err != nil { // replayed by hand
		t.Fatal(err)
	}
	want(4, 0, 0, 4)

	answer = GiveUp(errors.New("no such charge"))
	send("evt_5")
	want(5, 0, 1, 4)
	answer = Skip
	send("evt_6")
	want(5, 0, 1, 4)

	if err := h.m.st.purge(ctx, now.Add(keepEvents+time.Hour)); err != nil {
		t.Fatal(err)
	}
	want(0, 0, 0, 4)
}
