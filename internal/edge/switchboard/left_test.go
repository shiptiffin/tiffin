package switchboard

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A visitor who leaves before the app answers is not an app failure: the
// access log shows 499, never a 502 that would open an issue.
func TestVisitorLeavingIsNotAFailure(t *testing.T) {
	hold := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 1024)
		for {
			if _, err := r.Body.Read(buf); err != nil {
				break
			}
		}
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	}))
	defer app.Close()
	defer close(hold)
	b := New(nil, nil)
	b.Set(Table{
		Hosts: map[string][]Route{"app.test": {{Env: "p/a"}}},
		Envs:  map[string]*Env{"p/a": {Project: "p", App: "a", Live: "d1", Instances: []Instance{{Name: "p-a-1", Port: portOf(t, app.Listener.Addr().String())}}}},
	})
	got := make(chan int, 1)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, r)
		got <- rec.Code
	}))
	defer front.Close()
	for name, request := range map[string]string{
		"while waiting":     "GET /live HTTP/1.1\r\nHost: app.test\r\n\r\n",
		"halfway an upload": "POST /api/send HTTP/1.1\r\nHost: app.test\r\nContent-Length: 5000\r\n\r\n{\"type\":",
	} {
		c, err := net.Dial("tcp", front.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(c, request)
		time.Sleep(50 * time.Millisecond)
		c.Close()
		select {
		case code := <-got:
			if code != statusVisitorLeft {
				t.Errorf("%s: %d, want %d", name, code, statusVisitorLeft)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: still waiting", name)
		}
	}
}
