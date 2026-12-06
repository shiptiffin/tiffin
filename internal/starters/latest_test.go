package starters

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func registry(t *testing.T, version string, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/next/latest" {
			http.NotFound(w, r)
			return
		}
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "tiffin/") || strings.Contains(ua, "@") {
			t.Errorf("User-Agent %q", ua)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"name":"next","version":"` + version + `"}`))
	}))
	t.Cleanup(srv.Close)
	old := Registry
	Registry = srv.URL
	t.Cleanup(func() { Registry = old })
	return srv
}

func nextDir(t *testing.T, pkg string) string {
	t.Helper()
	dir := t.TempDir()
	for f, c := range map[string]string{"package.json": pkg, "bun.lock": "lock"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const starterPkg = `{
  "name": "web",
  "dependencies": {
    "next": "16.5.0",
    "eslint-config-next": "16.5.0",
    "@next/mdx": "16.5.0",
    "postgres": "3.4.9",
    "react": "19.3.1"
  }
}
`

func TestUseLatestNextBumps(t *testing.T) {
	registry(t, "16.6.2", 200)
	dir := nextDir(t, starterPkg)
	v, err := UseLatestNext(context.Background(), dir)
	if err != nil || v != "16.6.2" {
		t.Fatalf("got %q, %v", v, err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	want := strings.NewReplacer(`"next": "16.5.0"`, `"next": "16.6.2"`, `"eslint-config-next": "16.5.0"`, `"eslint-config-next": "16.6.2"`, `"@next/mdx": "16.5.0"`, `"@next/mdx": "16.6.2"`).Replace(starterPkg)
	if string(got) != want {
		t.Errorf("package.json:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "bun.lock")); !os.IsNotExist(err) {
		t.Error("a stale bun.lock stays: a frozen install would refuse it")
	}
}

// Not newer, or a new major (that comes with a tested release).
func TestUseLatestNextKeepsWhenNotNewer(t *testing.T) {
	for _, latest := range []string{"16.5.0", "16.4.9", "15.9.9", "17.0.0"} {
		registry(t, latest, 200)
		dir := nextDir(t, starterPkg)
		if v, err := UseLatestNext(context.Background(), dir); err != nil || v != "" {
			t.Errorf("latest %s: %q, %v", latest, v, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "package.json")); string(got) != starterPkg {
			t.Errorf("latest %s changed package.json", latest)
		}
		if _, err := os.Stat(filepath.Join(dir, "bun.lock")); err != nil {
			t.Errorf("latest %s removed bun.lock", latest)
		}
	}
}

func TestUseLatestNextKeepsPinOnFailure(t *testing.T) {
	for name, c := range map[string]struct {
		version string
		status  int
	}{"500": {"16.6.0", 500}, "prerelease": {"17.0.0-canary.1", 200}, "junk": {"latest", 200}} {
		registry(t, c.version, c.status)
		dir := nextDir(t, starterPkg)
		v, err := UseLatestNext(context.Background(), dir)
		if v != "" || err == nil {
			t.Errorf("%s: %q, %v", name, v, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "package.json")); string(got) != starterPkg {
			t.Errorf("%s changed package.json", name)
		}
	}
	// Nothing listening: the error comes back, the files stay.
	old := Registry
	Registry = "http://127.0.0.1:1"
	t.Cleanup(func() { Registry = old })
	dir := nextDir(t, starterPkg)
	if v, err := UseLatestNext(context.Background(), dir); v != "" || err == nil {
		t.Errorf("unreachable: %q, %v", v, err)
	}
}

// Starters without next, and a next that is a range, never reach the network.
func TestUseLatestNextIgnoresOthers(t *testing.T) {
	old := Registry
	Registry = "http://127.0.0.1:1"
	t.Cleanup(func() { Registry = old })
	for _, pkg := range []string{`{"dependencies":{"hono":"4.0.0"}}`, `{"dependencies":{"next":"^16.0.0"}}`, `not json`} {
		if v, err := UseLatestNext(context.Background(), nextDir(t, pkg)); v != "" || err != nil {
			t.Errorf("%s: %q, %v", pkg, v, err)
		}
	}
}
