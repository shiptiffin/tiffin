package queue

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAsk(t *testing.T) {
	var a *app
	e := newEngine(t, func(c *Config) {
		c.Endpoint = func(context.Context, string, string, string) (string, error) { return a.srv.URL, nil }
	})
	a = newApp(t, e.Engine, proj)
	a.handle("/mail", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"subject":"Hello"}`) })
	a.handle("/broken", func(w http.ResponseWriter, r *http.Request) { http.Error(w, `{"error":"no such booking"}`, 500) })
	a.handle("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/mail", http.StatusTemporaryRedirect)
	})
	ctx := context.Background()

	raw, err := e.ask(ctx, proj, "web", "/mail", []byte(`{"email":"welcome"}`))
	if err != nil || string(raw) != `{"subject":"Hello"}` || a.badSig.Load() != 0 {
		t.Fatalf("%s %v, %d bad signatures", raw, err, a.badSig.Load())
	}
	for path, want := range map[string]string{"/broken": "HTTP 500: no such booking", "/moved": "redirected", "mail": "", "https://example.com/": ""} {
		if _, err := e.ask(ctx, proj, "web", path, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	// Nothing is kept, so nothing is tried again.
	time.Sleep(200 * time.Millisecond)
	if n := len(a.deliveries()); n != 3 {
		t.Errorf("%d requests, not 3", n)
	}
}
