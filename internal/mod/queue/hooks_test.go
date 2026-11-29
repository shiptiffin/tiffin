package queue

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// A webhook event the hooks module hands over is delivered like a job, on
// the box-owned _hooks queue: signed, with the event as the payload, and
// dead-lettered when the app answers 489.
func TestDeliverHook(t *testing.T) {
	var a *app
	e := newEngine(t, func(c *Config) {
		c.Endpoint = func(ctx context.Context, project, name, release string) (string, error) { return a.srv.URL, nil }
	})
	a = newApp(t, e.Engine, proj)
	ctx := context.Background()
	payload := json.RawMessage(`{"id":"hook_1","source":"shop.github","provider":"github","event":{"zen":"hi"}}`)
	id, err := e.SendHook(ctx, proj, "web", "/api/github/", payload)
	if err != nil {
		t.Fatal(err)
	}
	e.waitState(proj, id, stateCompleted, 5*time.Second)
	got := a.deliveries()
	var ev struct {
		ID    string `json:"id"`
		Event struct {
			Zen string `json:"zen"`
		} `json:"event"`
	}
	if len(got) != 1 || got[0].Queue != queueHooks || got[0].Type != "job" || json.Unmarshal(got[0].Payload, &ev) != nil || ev.ID != "hook_1" || ev.Event.Zen != "hi" {
		t.Fatalf("deliveries %+v", got)
	}
	state, attempts, _, err := e.HookJob(ctx, proj, id)
	if err != nil || state != stateCompleted || attempts != 1 {
		t.Fatalf("hook job: %s %d %v", state, attempts, err)
	}
	if state, _, _, err := e.HookJob(ctx, proj, "job_999999"); err != nil || state != HookJobGone {
		t.Fatalf("missing job: %s %v", state, err)
	}

	a.handle("/give-up", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(StatusNonRetrying) })
	id, err = e.SendHook(ctx, proj, "web", "/give-up", payload)
	if err != nil {
		t.Fatal(err)
	}
	e.waitState(proj, id, stateDead, 5*time.Second)
	if state, _, lastErr, _ := e.HookJob(ctx, proj, id); state != stateDead || lastErr == "" {
		t.Fatalf("489: %s %q", state, lastErr)
	}
	if _, err := e.SendHook(ctx, proj, "", "/x", payload); err == nil {
		t.Fatal("a delivery without an app was taken")
	}
	if c := defaultConfig(proj, queueHooks); c.MaxAttempts != 20 {
		t.Fatalf("_hooks retries %d times", c.MaxAttempts)
	}
}
