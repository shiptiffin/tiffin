package queue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Ask puts a signed question to a project's app and waits for the answer,
// for another module that needs one now. Nothing is kept or tried again. The
// app checks it like a job (verifyRequest).
func (m *Module) Ask(ctx context.Context, project, app, path string, body []byte) ([]byte, error) {
	e := m.engine()
	if e == nil {
		return nil, errors.New("the queue is not running yet")
	}
	return e.ask(ctx, project, app, path, body)
}

func (e *Engine) ask(ctx context.Context, project, app, path string, body []byte) ([]byte, error) {
	if err := e.validTarget(app, path, ""); err != nil {
		return nil, err
	}
	to, _, err := e.target(ctx, &jobRow{Project: project, App: app, Path: path})
	if err != nil {
		return nil, err
	}
	_, secret, err := e.cfg.Keys.Get(ctx, project)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "tiffin-queue/1")
	req.Header.Set(HeaderSignature, Sign(secret, e.now(), body))
	res, err := e.http.Do(req)
	if err != nil {
		return nil, errors.New(describeTransport(err, to, false))
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("the answer was cut off: %w", err)
	}
	if res.StatusCode/100 == 3 {
		return nil, fmt.Errorf("HTTP %d: the app redirected to %q, not followed", res.StatusCode, clip(res.Header.Get("Location"), 300))
	}
	if res.StatusCode/100 != 2 {
		return nil, errors.New(responseError(res.StatusCode, raw, ""))
	}
	return raw, nil
}
