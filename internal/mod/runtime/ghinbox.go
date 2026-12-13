package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/runtime/ghapp"
)

// Persist only the typed fields used for dispatch. A full push payload can
// contain 25 MB of diffs and contributor metadata. The signed original,
// not this projection or the unsigned delivery header, determines identity.
const nsGitHubInbox = "github/inbox-v1"

type inboxItem struct {
	Event          string
	AppID          int64
	Body           json.RawMessage
	Received, Next time.Time
	Attempts       int
	Enqueued       map[string]string `json:",omitempty"` // app environment to deploy ID
	key            string            // loaded from the KV key
}

func newInboxItem(event string, body []byte, id int64) (inboxItem, error) {
	var v any
	switch event {
	case "push":
		v = &ghapp.PushEvent{}
	case "pull_request":
		v = &ghapp.PullRequestEvent{}
	default:
		return inboxItem{}, fmt.Errorf("unsupported delivery")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return inboxItem{}, err
	}
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > 256<<10 {
		return inboxItem{}, fmt.Errorf("invalid delivery fields")
	}
	return inboxItem{Event: event, AppID: id, Body: raw, Received: time.Now().UTC()}, nil
}

// A successful insert is the acknowledgement boundary. The size check and
// insert run in one SQLite statement even for concurrent webhook requests.
func (r *rt) saveInbox(ctx context.Context, key string, item inboxItem) (bool, error) {
	raw, err := json.Marshal(item)
	if err != nil {
		return false, err
	}
	res, err := r.p.DB.SQL().ExecContext(ctx, `INSERT OR IGNORE INTO kv(ns,key,value)
 SELECT ?,?,? WHERE (SELECT count(*) FROM kv WHERE ns=?) < 256
 AND NOT EXISTS (SELECT 1 FROM kv WHERE ns=? AND key=?)`, nsGitHubInbox, key, raw, nsGitHubInbox, nsGitHubDeliveries, key)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return n == 1, err
	}
	for _, ns := range []string{nsGitHubInbox, nsGitHubDeliveries} {
		if _, ok, err := r.p.DB.KVGet(ctx, ns, key); ok || err != nil {
			return false, err
		}
	}
	return false, fmt.Errorf("delivery inbox at capacity")
}

type deliveryReply struct {
	status int
	msg    string
}

func (r *rt) acceptDelivery(wctx context.Context, c *ghConn, event string, body []byte) (int, string) {
	item, err := newInboxItem(event, body, c.Cred.ID)
	if err != nil {
		return http.StatusBadRequest, "bad payload"
	}
	key := deliveryKey(event, body)
	added, err := r.saveInbox(wctx, key, item)
	if err != nil {
		return http.StatusServiceUnavailable, "could not save delivery"
	}
	if !added {
		return http.StatusOK, "already handled or queued this delivery"
	}
	// Return the detailed result for quick deliveries. GitHub need not wait
	// for slow upstream calls. Worker lifetime follows the box, not the POST.
	out := make(chan deliveryReply, 1)
	go func() { out <- r.processDelivery(r.ctx, key) }()
	select {
	case result := <-out:
		return result.status, result.msg
	case <-time.After(2 * time.Second):
	case <-wctx.Done():
	}
	return http.StatusAccepted, "delivery saved"
}

func (r *rt) processDelivery(ctx context.Context, key string) deliveryReply {
	saved := deliveryReply{202, "delivery saved for retry"}
	// Serialize dispatch with retries so simultaneous updates cannot pass an
	// older head check after the newer job has already been enqueued.
	r.gh.dispatch.Lock()
	defer r.gh.dispatch.Unlock()
	raw, ok, err := r.p.DB.KVGet(ctx, nsGitHubInbox, key)
	if err != nil || !ok {
		return saved
	}
	var item inboxItem
	if json.Unmarshal(raw, &item) != nil || time.Now().Before(item.Next) {
		return saved
	}
	dup, done, err := r.claimDelivery(ctx, key)
	if err != nil {
		return saved
	}
	if dup {
		if _, ok, _ := r.p.DB.KVGet(ctx, nsGitHubDeliveries, key); ok {
			_ = r.p.DB.KVDelete(ctx, nsGitHubInbox, key)
		}
		return deliveryReply{200, "already handled this delivery"}
	}
	work, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	status, msg := 503, "waiting for GitHub"
	if c, err := r.github(work); err == nil && c.Cred.ID == item.AppID {
		item.key = key
		switch item.Event {
		case "push":
			status, msg = r.onPush(work, c, &item)
		case "pull_request":
			status, msg = r.onPullRequest(work, c, &item)
		}
	}
	if status >= 500 && time.Since(item.Received) < maxDeliveryAge {
		item.Attempts++
		item.Next = time.Now().UTC().Add(time.Second << min(item.Attempts, 8))
		raw, _ := json.Marshal(item)
		_ = r.p.DB.KVPut(ctx, nsGitHubInbox, key, raw)
		done(false)
		return saved
	}
	if status >= 400 {
		r.logEvent(ctx, GitHubEvent{Event: item.Event, Summary: "Delivery stopped: " + msg, OK: false})
	}
	done(true)
	// Never drop pending work until the deduplication marker is durable.
	if _, ok, _ := r.p.DB.KVGet(ctx, nsGitHubDeliveries, key); ok {
		_ = r.p.DB.KVDelete(ctx, nsGitHubInbox, key)
	}
	return deliveryReply{status, msg}
}

// Checkpoint each app independently. A retry after a partial failure should
// neither restart a healthy build nor replace a newer job in its queue.
func (r *rt) enqueueDelivery(ctx context.Context, item *inboxItem, j *ghJob) (string, error) {
	if id := item.Enqueued[j.key()]; id != "" {
		return id, nil
	}
	d, err := r.enqueue(ctx, j)
	if err != nil {
		return "", err
	}
	if item.Enqueued == nil {
		item.Enqueued = make(map[string]string)
	}
	item.Enqueued[j.key()] = d.ID
	raw, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	if err := r.p.DB.KVPut(ctx, nsGitHubInbox, item.key, raw); err != nil {
		return "", err
	}
	return d.ID, nil
}

func (r *rt) resumeInbox(ctx context.Context) {
	items, err := r.p.DB.KVList(ctx, nsGitHubInbox)
	if err != nil {
		return
	}
	for key := range items {
		if ctx.Err() != nil {
			return
		}
		r.processDelivery(ctx, key)
	}
}

func (r *rt) deliveryLoop(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		r.resumeInbox(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
