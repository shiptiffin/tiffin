// Package stripeapi is a small client for the Stripe REST API, shared by
// the hooks module (routing Stripe events to projects) and analytics
// (revenue). Every request is pinned to Version, so the shapes callers
// parse are the ones documented for it.
package stripeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Version is the API version requests use
// (docs.stripe.com/api/versioning, current as of 2026-10).
const Version = "2026-09-30.endive"

// Base is Stripe's API; tests point it at a fake.
var Base = "https://api.stripe.com"

// Client calls Stripe with one secret or restricted key.
type Client struct {
	key string
	hc  *http.Client
}

// New returns a client for key.
func New(key string) *Client {
	return &Client{key: key, hc: &http.Client{Timeout: 30 * time.Second}}
}

// Error is an error Stripe answered.
type Error struct {
	Status  int
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Param   string `json:"param"`
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Stripe answered %d", e.Status)
	}
	return "Stripe: " + e.Message
}

// Missing reports whether Stripe said the object does not exist.
func (e *Error) Missing() bool {
	return e.Status == http.StatusNotFound || e.Code == "resource_missing"
}

// Denied reports whether Stripe refused the key: it is wrong, or it lacks
// the permission the call needs.
func (e *Error) Denied() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// Denied reports whether err is Stripe refusing the key.
func Denied(err error) bool {
	var se *Error
	return errors.As(err, &se) && se.Denied()
}

// Do sends one request: form is the query of a GET, else the body.
func (c *Client) Do(ctx context.Context, method, path string, form url.Values, out any) error {
	return c.do(ctx, method, path, "", form, out)
}

// Once sends a POST that Stripe carries out one time however often it is
// sent with the same key: the first answer comes back each time (for a day).
// One that got no answer is sent again.
func (c *Client) Once(ctx context.Context, path, key string, form url.Values, out any) error {
	err := c.do(ctx, http.MethodPost, path, key, form, out)
	var se *Error
	if err == nil || ctx.Err() != nil || errors.As(err, &se) && se.Status < 500 && se.Status != http.StatusConflict {
		return err
	}
	select {
	case <-ctx.Done():
		return err
	case <-time.After(400 * time.Millisecond):
	}
	return c.do(ctx, http.MethodPost, path, key, form, out)
}

func (c *Client) do(ctx context.Context, method, path, once string, form url.Values, out any) error {
	var body io.Reader
	u := Base + path
	if method == http.MethodGet {
		if len(form) > 0 {
			u += "?" + form.Encode()
		}
	} else if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Stripe-Version", Version)
	if once != "" {
		req.Header.Set("Idempotency-Key", once)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("reach Stripe: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("read Stripe's answer: %w", err)
	}
	if res.StatusCode/100 != 2 {
		var e struct {
			Error Error `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		e.Error.Status = res.StatusCode
		return &e.Error
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(bytes.TrimSpace(b), out)
}

// ErrStop, returned by a List callback, ends the listing without an error.
var ErrStop = errors.New("stop listing")

// List pages through a list endpoint (Stripe lists newest first), calling
// each for every object.
func (c *Client) List(ctx context.Context, path string, q url.Values, each func(json.RawMessage) error) error {
	q2 := url.Values{}
	for k, v := range q {
		q2[k] = v
	}
	q2.Set("limit", "100")
	for {
		var page struct {
			Data    []json.RawMessage `json:"data"`
			HasMore bool              `json:"has_more"`
		}
		if err := c.Do(ctx, http.MethodGet, path, q2, &page); err != nil {
			return err
		}
		last := ""
		for _, raw := range page.Data {
			if err := each(raw); errors.Is(err, ErrStop) {
				return nil
			} else if err != nil {
				return err
			}
			var o struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(raw, &o)
			last = o.ID
		}
		if !page.HasMore || last == "" {
			return nil
		}
		q2.Set("starting_after", last)
	}
}

// KeyHint is a key's kind and last four characters: rk_live_…a1b2.
func KeyHint(key string) string {
	i := strings.LastIndexByte(key, '_')
	if len(key) < 12 || i < 0 {
		return "…"
	}
	return key[:i+1] + "…" + key[len(key)-4:]
}

// ValidKey reports whether key looks like a Stripe secret or restricted key.
func ValidKey(key string) bool {
	if len(key) > 255 {
		return false
	}
	for _, p := range []string{"rk_live_", "rk_test_", "sk_live_", "sk_test_"} {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}
