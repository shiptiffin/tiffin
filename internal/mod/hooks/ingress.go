package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/shiptiffin/tiffin/internal/manifest"
)

// IngressPath is where senders POST: /_tiffin/hooks/<source>, on the box's
// dashboard host and on every app host.
const IngressPath = "/_tiffin/hooks/"

// maxBody is the largest event taken (GitHub caps payloads at 25 MB, but
// Stripe's and Standard Webhooks' are far under 1 MB).
const maxBody = 1 << 20

// keptHeaders are the request headers stored with an event (never the
// signatures): what tells events apart and helps debugging.
var keptHeaders = []string{"Content-Type", "User-Agent", "Webhook-Id", "Webhook-Timestamp",
	"X-GitHub-Event", "X-GitHub-Delivery", "X-GitHub-Hook-ID", "X-GitHub-Hook-Installation-Target-Type"}

// Handler serves the ingress. The box's HTTP server mounts it on the
// dashboard host; the edge sends app hosts' /_tiffin/hooks/ to the
// module's own listener.
func Handler() http.Handler { return mod }

func (m *Module) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, IngressPath)
	name = strings.TrimSuffix(name, "/")
	if !ok || name == "" || strings.Contains(name, "/") {
		reply(w, http.StatusNotFound, map[string]string{"error": "POST events to " + IngressPath + "<source>"})
		return
	}
	if r.Method != http.MethodPost {
		reply(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only: webhook senders post events here"})
		return
	}
	if m.st == nil {
		reply(w, http.StatusServiceUnavailable, map[string]string{"error": "the webhook inbox is starting"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		reply(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "the event is over 1 MB"})
		return
	}
	ctx := r.Context()
	src, err := m.lookup(ctx, name)
	if errors.Is(err, errNoSource) {
		reply(w, http.StatusNotFound, map[string]string{"error": "no webhook source " + name})
		return
	}
	if err != nil {
		reply(w, http.StatusServiceUnavailable, map[string]string{"error": "the source could not be read; try again"})
		return
	}
	secret, ok := m.secret(src)
	if !ok {
		// 503: senders retry, so events sent before the secret is set arrive once it is.
		reply(w, http.StatusServiceUnavailable, map[string]string{"error": "source " + name + " has no signing secret yet: tiffin hooks sources set-secret " + name})
		return
	}
	id, err := src.check(body, r.Header, secret, m.now())
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !json.Valid(body) {
		reply(w, http.StatusBadRequest, map[string]string{"error": "the body is not JSON: set the sender's content type to application/json"})
		return
	}
	rec := &record{Source: name, EventID: id, Provider: src.Verify, Type: eventType(src.Verify, body, r.Header),
		ReceivedAt: m.now().UTC(), Origin: "push", Headers: headersOf(r.Header, src), Body: body}
	n, fresh, err := m.take(r.Context(), rec)
	if err != nil {
		reply(w, http.StatusInternalServerError, map[string]string{"error": "the event could not be stored; send it again"})
		return
	}
	if !fresh {
		reply(w, http.StatusOK, map[string]any{"duplicate": true, "id": PublicID(n)})
		return
	}
	reply(w, http.StatusOK, map[string]any{"received": true, "id": PublicID(n)})
}

// take stores an event and has the worker route it (in tests: routes it now).
func (m *Module) take(ctx context.Context, rec *record) (int64, bool, error) {
	id, fresh, err := m.st.insert(ctx, rec)
	if err != nil || !fresh {
		return id, fresh, err
	}
	rec.ID = id
	if m.inline {
		m.process(ctx, rec)
	} else {
		m.kick()
	}
	return id, true, nil
}

// eventType is the event's type: Stripe's and Standard Webhooks' "type",
// GitHub's event header with the body's action (issues.opened).
func eventType(verify string, body []byte, h http.Header) string {
	var b struct {
		Type   string `json:"type"`
		Action string `json:"action"`
	}
	_ = json.Unmarshal(body, &b)
	if verify == manifest.VerifyGitHub {
		t := h.Get("X-GitHub-Event")
		if t != "" && b.Action != "" {
			t += "." + b.Action
		}
		return t
	}
	return b.Type
}

func headersOf(h http.Header, src *source) map[string]string {
	out := map[string]string{}
	keep := keptHeaders
	if src.IDHeader != "" {
		keep = append(append([]string(nil), keep...), src.IDHeader)
	}
	for _, k := range keep {
		if v := h.Get(k); v != "" {
			if len(v) > 500 {
				v = v[:500]
			}
			out[http.CanonicalHeaderKey(k)] = v
		}
	}
	return out
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
