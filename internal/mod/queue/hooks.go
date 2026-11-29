package queue

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/shiptiffin/tiffin/internal/platform"
)

// The hooks module (internal/mod/hooks) stores inbound webhooks and hands
// each one routed to a project to this module, which delivers it like any
// job: POSTed to the app's path, signed with the project's signing secret,
// retried with backoff, dead-lettered when retries run out or the app
// answers 489. Hook deliveries go on the box-owned queue _hooks, so queue
// stats, jobs and dlq replay show and handle them like the rest. It finds
// these methods by their method set (HookDeliverer), so neither module
// imports the other.

// queueHooks is the box-owned queue inbound webhooks are delivered on.
const queueHooks = "_hooks"

// HookDeliverer is what this module offers the hooks module.
type HookDeliverer interface {
	DeliverHook(ctx context.Context, p *platform.Platform, project, app, path string, payload json.RawMessage) (job string, err error)
	HookJob(ctx context.Context, p *platform.Platform, project, job string) (state string, attempts int, lastError string, err error)
}

var _ HookDeliverer = (*Module)(nil)

// HookJobGone is HookJob's state for a job the queue no longer has
// (finished jobs are purged after a while).
const HookJobGone = "gone"

// DeliverHook enqueues one webhook event for project's app at path.
func (m *Module) DeliverHook(ctx context.Context, _ *platform.Platform, project, app, path string, payload json.RawMessage) (string, error) {
	e := m.engine()
	if e == nil {
		return "", errors.New("the queue is not running yet")
	}
	return e.SendHook(ctx, project, app, path, payload)
}

// HookJob reports a hook delivery's state: scheduled, queued, running,
// retrying, completed, dead, cancelled or gone (HookJobGone), with its
// attempts and latest error.
func (m *Module) HookJob(ctx context.Context, _ *platform.Platform, project, job string) (string, int, string, error) {
	e := m.engine()
	if e == nil {
		return "", 0, "", errors.New("the queue is not running yet")
	}
	return e.HookJob(ctx, project, job)
}

// SendHook enqueues a webhook delivery on the project's _hooks queue.
func (e *Engine) SendHook(ctx context.Context, project, app, path string, payload json.RawMessage) (string, error) {
	if app == "" || path == "" {
		return "", invalid("a webhook delivery needs an app and a path", "")
	}
	if err := e.validTarget(app, path, ""); err != nil {
		return "", err
	}
	if !json.Valid(payload) {
		return "", invalid("payload must be JSON", "")
	}
	if len(payload) > maxPayload {
		return "", invalid("the webhook event is over 1 MB", "")
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	cfg, err := e.queueConfig(ctx, tx, project, queueHooks)
	if err != nil {
		return "", err
	}
	id, err := e.insertJob(ctx, tx, newJob{project: project, queue: queueHooks, kind: kindJob, app: app, path: path, payload: payload,
		priority: prioNormal, maxAttempts: cfg.MaxAttempts, leaseS: cfg.LeaseS, runAt: e.now(), by: "hooks"})
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return jobID(id), nil
}

// HookJob reports one job's state (any job of the project, in practice a
// hook delivery).
func (e *Engine) HookJob(ctx context.Context, project, job string) (string, int, string, error) {
	id, err := ParseJobID(job)
	if err != nil {
		return "", 0, "", err
	}
	j, err := e.GetJob(ctx, project, id)
	var qe *Error
	if errors.As(err, &qe) && qe.Status == 404 {
		return HookJobGone, 0, "", nil
	}
	if err != nil {
		return "", 0, "", err
	}
	return j.State, j.Attempt, j.LastError, nil
}
