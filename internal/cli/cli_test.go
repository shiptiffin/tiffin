package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/install"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// run executes the CLI like an agent would: no TTY, env from the map.
func run(t *testing.T, env map[string]string, args ...string) (int, []byte, string) {
	t.Helper()
	var out, errb bytes.Buffer
	no := false
	code := Execute(context.Background(), args, IO{Out: &out, Err: &errb, TTY: &no, In: strings.NewReader(""),
		Env: func(k string) string { return env[k] }})
	return code, out.Bytes(), errb.String()
}

func newEnv(t *testing.T) map[string]string {
	return map[string]string{"TIFFIN_HOME": filepath.Join(t.TempDir(), "box"), "HOME": t.TempDir()}
}

func decode(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, raw)
	}
	return m
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (UPDATE_GOLDEN=1 to create): %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("golden %s differs:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// The core acceptance path: config → JSON → plan → apply → state, all golden.
func TestGoldenConfigToState(t *testing.T) {
	env := newEnv(t)
	code, out, _ := run(t, env, "plan", "testdata")
	if code != ExitOK {
		t.Fatalf("plan exit %d: %s", code, out)
	}
	golden(t, "plan.json", out)
	plan := decode(t, out)
	hash := plan["hash"].(string)

	code, out, _ = run(t, env, "apply", "testdata", "--confirm", hash[:12], "-m", "golden")
	if code != ExitOK || decode(t, out)["applied"] != true {
		t.Fatalf("apply exit %d: %s", code, out)
	}
	code, out, _ = run(t, env, "projects", "get", "hello")
	if code != ExitOK {
		t.Fatalf("projects get: %d %s", code, out)
	}
	golden(t, "state.json", out)

	// Re-planning the same config is a no-op.
	_, out, _ = run(t, env, "plan", "testdata")
	if p := decode(t, out); len(p["ops"].([]any)) != 0 || p["summary"] != "no changes" {
		t.Fatalf("replan: %s", out)
	}
}

func TestExitCodes(t *testing.T) {
	env := newEnv(t)
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "tiffin.config.ts"), []byte(`export default { project: "Bad Name!" }`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := run(t, env, "plan", "testdata")
	hash := decode(t, out)["hash"].(string)

	cases := []struct {
		name string
		env  map[string]string
		args []string
		want int
	}{
		{"version", nil, []string{"version"}, ExitOK},
		{"apply needs confirm", nil, []string{"apply", "testdata"}, ExitConfirm},
		{"apply wrong hash", nil, []string{"apply", "testdata", "--confirm", "deadbeefdead"}, ExitConfirm},
		{"apply short hash", nil, []string{"apply", "testdata", "--confirm", hash[:6]}, ExitConfirm},
		{"invalid config", nil, []string{"plan", bad}, ExitInvalid},
		{"missing config", nil, []string{"plan", t.TempDir()}, ExitInvalid},
		{"unknown command", nil, []string{"frobnicate"}, ExitInvalid},
		{"bad flag", nil, []string{"plan", "--nope"}, ExitInvalid},
		{"bad token", map[string]string{"TIFFIN_TOKEN": "tfn_wrong"}, []string{"whoami"}, ExitAuth},
		{"bad id", nil, []string{"changes", "get", "nope"}, ExitInvalid},
		{"missing change", nil, []string{"changes", "get", "chg_01M3ZEFRQ7TQDNS6CY55958PN7"}, ExitError},
		{"remote without token", map[string]string{"TIFFIN_URL": "http://127.0.0.1:1", "TIFFIN_TOKEN": ""}, []string{"whoami"}, ExitAuth},
		{"remote unreachable", map[string]string{"TIFFIN_URL": "http://127.0.0.1:1", "TIFFIN_TOKEN": "tfn_x"}, []string{"whoami"}, ExitError},
		{"wrong arg count", nil, []string{"undo"}, ExitInvalid},
		{"boolean query flag without a value", nil, []string{"tokens", "list", "--revoked"}, ExitOK},
		{"unusable home is an error, not invalid input", map[string]string{"TIFFIN_HOME": filepath.Join(bad, "tiffin.config.ts", "box")}, []string{"whoami"}, ExitError},
		{"apply ok", nil, []string{"apply", "testdata", "--confirm", hash}, ExitOK},
		{"stale confirm after apply", nil, []string{"apply", "testdata", "--confirm", hash}, ExitOK}, // empty plan: nothing to confirm
	}
	for _, c := range cases {
		e := map[string]string{}
		for k, v := range env {
			e[k] = v
		}
		for k, v := range c.env {
			e[k] = v
		}
		code, out, errOut := run(t, e, c.args...)
		if code != c.want {
			t.Errorf("%s: exit %d, want %d\nstdout: %s\nstderr: %s", c.name, code, c.want, out, errOut)
		}
		// Non-TTY output is always one JSON document on stdout.
		var v any
		if err := json.Unmarshal(out, &v); err != nil {
			t.Errorf("%s: stdout is not JSON: %q", c.name, out)
		}
	}
}

func TestReadKeyViaCLI(t *testing.T) {
	env := newEnv(t)
	_, out, _ := run(t, env, "tokens", "create", "--name", "claude", "--projects", "hello", "--access", "read", "--expires-in-days", "30")
	created := decode(t, out)
	secret, _ := created["secret"].(string)
	key, _ := created["key"].(map[string]any)
	if !strings.HasPrefix(secret, "tfn_") || key["access"] != "read" || fmt.Sprint(key["projects"]) != "[hello]" || key["expiresAt"] == nil {
		t.Fatalf("key create: %s", out)
	}
	agent := map[string]string{"TIFFIN_HOME": env["TIFFIN_HOME"], "TIFFIN_TOKEN": secret, "TIFFIN_SESSION": "s1"}
	code, out, _ := run(t, agent, "plan", "testdata")
	if code != ExitOK {
		t.Fatalf("agent plan: %d %s", code, out)
	}
	hash := decode(t, out)["hash"].(string)
	code, out, _ = run(t, agent, "apply", "testdata", "--confirm", hash)
	if p := decode(t, out); code != ExitAuth || p["code"] != "forbidden" || !strings.Contains(p["detail"].(string), "read only") {
		t.Fatalf("read key must not apply: %d %s", code, out)
	}
	// --projects all sends "all".
	_, out, _ = run(t, env, "tokens", "create", "--name", "ci", "--projects", "all", "--access", "full")
	if k, _ := decode(t, out)["key"].(map[string]any); k["projects"] != "all" || k["admin"] != true || k["expiresAt"] == nil {
		t.Fatalf("all-projects key: %s", out)
	}
	// --expires-in-days 0: never.
	_, out, _ = run(t, env, "tokens", "create", "--name", "forever", "--projects", "all", "--access", "read", "--expires-in-days", "0")
	if k, _ := decode(t, out)["key"].(map[string]any); k["name"] != "forever" || k["expiresAt"] != nil {
		t.Fatalf("never-expiring key: %s", out)
	}
	if code, _, _ := run(t, agent, "tokens", "list"); code != ExitAuth {
		t.Fatalf("agent token list: %d", code)
	}
}

func TestInitWritesAWorkingConfig(t *testing.T) {
	env := newEnv(t)
	dir := filepath.Join(t.TempDir(), "My Cool App")
	code, out, _ := run(t, env, "init", dir)
	if code != ExitOK || decode(t, out)["project"] != "my-cool-app" {
		t.Fatalf("init: %d %s", code, out)
	}
	// AGENTS.md and the skill for Claude Code (.claude) and Codex (.agents).
	for _, f := range []string{"AGENTS.md", ".claude/skills/tiffin/SKILL.md", ".agents/skills/tiffin/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("init did not write %s: %v", f, err)
		}
	}
	if code, out, _ := run(t, env, "init", dir); code != ExitInvalid {
		t.Fatalf("second init must refuse: %d %s", code, out)
	}
	if code, out, _ := run(t, env, "plan", dir); code != ExitOK {
		t.Fatalf("plan of init config: %d %s", code, out)
	}
}

func TestInitDetectsFramework(t *testing.T) {
	for _, tc := range []struct {
		name, file, contents, framework, builder string
	}{
		{"html", "index.html", "<h1>Hello</h1>", "static", ""},
		{"vite", "package.json", `{"devDependencies":{"vite":"7"},"scripts":{"build":"vite build"}}`, "static", ""},
		{"next", "package.json", `{"dependencies":{"next":"16"}}`, "next", ""},
		{"hono", "package.json", `{"dependencies":{"hono":"4"}}`, "hono", ""},
		{"fastapi", "requirements.txt", "fastapi>=0.118\n", "fastapi", ""},
		{"docker", "Dockerfile", "FROM scratch\n", "bun", "dockerfile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.contents), 0o644); err != nil {
				t.Fatal(err)
			}
			code, out, _ := run(t, newEnv(t), "init", dir)
			if code != ExitOK || decode(t, out)["framework"] != tc.framework {
				t.Fatalf("init: %d %s", code, out)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "tiffin.config.ts"))
			if err != nil {
				t.Fatal(err)
			}
			cfg := string(raw)
			if !strings.Contains(cfg, fmt.Sprintf("framework: %q", tc.framework)) || (tc.builder != "" && !strings.Contains(cfg, fmt.Sprintf("builder: %q", tc.builder))) {
				t.Fatalf("unexpected config: %s", cfg)
			}
		})
	}
}

func TestInitRequiresAChoiceForUnknownApps(t *testing.T) {
	for _, tc := range []struct{ path, contents, hint string }{
		{"main.go", "package main", "--framework"},
		{"package.json", `{"dependencies":{"@solidjs/start":"1"}}`, "SolidStart"},
		{"apps/web/index.html", "hi", "apps/web"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, tc.path)
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tc.contents), 0o644); err != nil {
				t.Fatal(err)
			}
			env := newEnv(t)
			code, out, _ := run(t, env, "init", dir)
			if code != ExitInvalid || !strings.Contains(string(out), tc.hint) {
				t.Fatalf("init: %d %s", code, out)
			}
			code, out, _ = run(t, env, "init", dir, "--framework", "bogus")
			if code != ExitInvalid || !strings.Contains(string(out), "--framework") {
				t.Fatalf("invalid framework: %d %s", code, out)
			}
			code, out, _ = run(t, env, "init", dir, "--framework", "bun")
			if code != ExitOK || decode(t, out)["framework"] != "bun" {
				t.Fatalf("init with an explicit framework: %d %s", code, out)
			}
		})
	}
}

func TestInitCanRetryAfterInvalidPackage(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "package.json")
	if err := os.WriteFile(pkg, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := newEnv(t)
	if code, out, _ := run(t, env, "init", dir); code == ExitOK || !strings.Contains(string(out), "package.json") {
		t.Fatalf("invalid package: %d %s", code, out)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("init left a partial scaffold: %v, %v", entries, err)
	}
	if err := os.WriteFile(pkg, []byte(`{"dependencies":{"hono":"4"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := run(t, env, "init", dir); code != ExitOK || decode(t, out)["framework"] != "hono" {
		t.Fatalf("retry: %d %s", code, out)
	}
}

// A project with its own CLAUDE.md gets one line importing AGENTS.md, once;
// its own files are never overwritten.
func TestInitImportsAgentsIntoClaudeMD(t *testing.T) {
	env := newEnv(t)
	dir := t.TempDir()
	write := func(name, s string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("CLAUDE.md", "# Rules\nBe kind.")
	write(".claude/skills/tiffin/SKILL.md", "mine")
	code, out, _ := run(t, env, "init", dir)
	if code != ExitOK || decode(t, out)["claudeMd"] != filepath.Join(dir, "CLAUDE.md") {
		t.Fatalf("init: %d %s", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "CLAUDE.md")); string(b) != "# Rules\nBe kind.\n@AGENTS.md\n" {
		t.Fatalf("CLAUDE.md: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".claude/skills/tiffin/SKILL.md")); string(b) != "mine" {
		t.Fatalf("the project's own skill was overwritten: %q", b)
	}
	// Already imported: left alone. In .claude/CLAUDE.md the import is relative to it.
	if path, err := importAgents(dir); err != nil || path != "" {
		t.Fatalf("second import: %q %v", path, err)
	}
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, ".claude", "CLAUDE.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if path, err := importAgents(other); err != nil || path != filepath.Join(other, ".claude", "CLAUDE.md") {
		t.Fatalf(".claude/CLAUDE.md: %q %v", path, err)
	}
	if b, _ := os.ReadFile(filepath.Join(other, ".claude", "CLAUDE.md")); string(b) != "x\n\n@../AGENTS.md\n" {
		t.Fatalf(".claude/CLAUDE.md: %q", b)
	}
}

// The edge check names the CA the certificates really come from.
func TestCAName(t *testing.T) {
	for ca, want := range map[string]string{"": "Let's Encrypt", edge.LetsEncryptStaging: "Let's Encrypt staging",
		edge.ZeroSSL: "ZeroSSL", "https://pebble:14000/dir": "pebble:14000"} {
		if got := caName(&edge.ACME{CA: ca}); got != want {
			t.Errorf("%q: %q, want %q", ca, got, want)
		}
	}
}

func TestDoctor(t *testing.T) {
	env := newEnv(t)
	code, out, _ := run(t, env, "doctor")
	d := decode(t, out)
	if code != ExitOK || d["ok"] != true {
		t.Fatalf("doctor: %d %s", code, out)
	}
	// A source build is named by its build, not as "tiffin dev"; the box's
	// own checks are included.
	if s := string(out); !strings.Contains(s, "tiffin answering (") || strings.Contains(s, "tiffin dev") || !strings.Contains(s, `"box checks"`) {
		t.Fatalf("doctor: %s", out)
	}
	// A world-readable home is flagged.
	if err := os.Chmod(env["TIFFIN_HOME"], 0o755); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := run(t, env, "doctor"); code != ExitError || decode(t, out)["ok"] != false {
		t.Fatalf("doctor should flag mode 755: %d %s", code, out)
	}
}

// The served box: CLI in remote mode and MCP over streamable HTTP.
func TestServeRemoteCLIAndMCPOverHTTP(t *testing.T) {
	home := filepath.Join(t.TempDir(), "box")
	b, owner, err := openBox(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	srv := httptest.NewServer(serveMux(b))
	defer srv.Close()

	remote := map[string]string{"TIFFIN_URL": srv.URL, "TIFFIN_TOKEN": owner, "TIFFIN_HOME": filepath.Join(t.TempDir(), "unused")}
	code, out, _ := run(t, remote, "plan", "testdata")
	if code != ExitOK {
		t.Fatalf("remote plan: %d %s", code, out)
	}
	hash := decode(t, out)["hash"].(string)
	if code, out, _ := run(t, remote, "apply", "testdata", "--confirm", hash); code != ExitOK {
		t.Fatalf("remote apply: %d %s", code, out)
	}
	if _, err := os.Stat(remote["TIFFIN_HOME"]); !os.IsNotExist(err) {
		t.Fatalf("remote mode must not create a local box")
	}

	connect := func(token string) (*sdk.ClientSession, error) {
		hc := &http.Client{Transport: headerRT{token}}
		cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).
			Connect(t.Context(), &sdk.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: hc}, nil)
		if err == nil {
			t.Cleanup(func() { cs.Close() })
		}
		return cs, err
	}
	cs, err := connect(owner)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) < 12 {
		t.Fatalf("tools over HTTP: %v %d", err, len(tools.Tools))
	}
	res, err := cs.CallTool(t.Context(), &sdk.CallToolParams{Name: "project_get", Arguments: map[string]any{"project": "hello"}})
	if err != nil || res.IsError {
		t.Fatalf("project_get over HTTP: %v %+v", err, res)
	}
	if _, err := connect(""); err == nil {
		t.Fatal("MCP without a token must not connect")
	}
}

// HTTP MCP checks the key before any tool runs: anonymous or bad-key calls
// to "run" get a 401 and the code is never evaluated.
func TestMCPOverHTTPNeedsAKey(t *testing.T) {
	b, owner, err := openBox(t.Context(), filepath.Join(t.TempDir(), "box"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	call := func(token string) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run","arguments":{"code":"return 'ran-' + (40 + 2);"}}}`
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		// As on a box: the service listens on loopback, the edge forwards the public name.
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7070}))
		req.Host = "dashboard.example.com"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		serveMux(b).ServeHTTP(rec, req)
		return rec
	}
	for _, token := range []string{"", "tfn_not-a-real-key"} {
		rec := call(token)
		if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "ran-42") {
			t.Fatalf("token %q: %d %s", token, rec.Code, rec.Body)
		}
		if rec.Header().Get("WWW-Authenticate") == "" || decode(t, rec.Body.Bytes())["code"] != "unauthenticated" {
			t.Fatalf("token %q: want a Bearer challenge and a problem body: %v %s", token, rec.Header(), rec.Body)
		}
	}
	if rec := call(owner); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ran-42") {
		t.Fatalf("with a key: %d %s", rec.Code, rec.Body)
	}
}

type headerRT struct{ token string }

func (h headerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	if h.token != "" {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+h.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{"My Cool App": "my-cool-app", "123": "app-123", "--x--": "x", "Ünïcode Ok": "n-code-ok"} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

// "tokens revoke" acts immediately; its help must not promise a dry run.
func TestOnlyConfirmableCommandsPromiseDryRun(t *testing.T) {
	env := newEnv(t)
	_, out, _ := run(t, env, "tokens", "revoke", "--help")
	if strings.Contains(string(out), "Without --confirm nothing changes") {
		t.Errorf("tokens revoke help claims a dry run:\n%s", out)
	}
	_, out, _ = run(t, env, "changes", "undo", "--help")
	if !strings.Contains(string(out), "Without --confirm nothing changes") {
		t.Errorf("changes undo help lost its dry-run note:\n%s", out)
	}
}

// Every op with an intent takes -m for it, as apply does, and destroy's help
// talks about deleting, not undoing.
func TestIntentShorthandEverywhere(t *testing.T) {
	env := newEnv(t)
	for _, args := range [][]string{{"apply"}, {"undo"}, {"changes", "undo"}, {"projects", "destroy"}} {
		_, out, _ := run(t, env, append(args, "--help")...)
		if !strings.Contains(string(out), "-m, --intent") {
			t.Errorf("%s help has no -m for --intent:\n%s", strings.Join(args, " "), out)
		}
	}
	_, out, _ := run(t, env, "projects", "destroy", "--help")
	if strings.Contains(string(out), "undo plan") || !strings.Contains(string(out), "deletes the project") {
		t.Errorf("projects destroy --confirm help is wrong:\n%s", out)
	}
}

// The local agent key has full access to all projects (Claude Code asks
// the person before destructive tools; Tiffin records and can undo), but
// it is not the owner token and it expires.
func TestLocalAgentKey(t *testing.T) {
	home := filepath.Join(t.TempDir(), "box")
	b, _, err := openBox(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s1, err := b.agentToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.tokens.Authenticate(t.Context(), s1)
	if err != nil || p.Kind != "agent" || !p.BoxAdmin() || p.Access != "full" || p.ExpiresAt == nil {
		t.Fatalf("local agent key: %+v %v", p, err)
	}
	if s1 == readOwnerToken(home) {
		t.Fatal("agent token is the owner token")
	}
	if s2, _ := b.agentToken(t.Context()); s2 != s1 {
		t.Fatal("agent token should be reused while valid")
	}
	if fi, _ := os.Stat(filepath.Join(home, agentTokenFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("agent-token mode %o", fi.Mode().Perm())
	}
	// A narrower token left by an older version is replaced.
	owner, _ := b.tokens.Authenticate(t.Context(), readOwnerToken(home))
	old, _, err := b.tokens.Create(t.Context(), owner, tokens.CreateRequest{Name: "local-agent", Kind: tokens.KindAgent})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, agentTokenFile), []byte(old+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s3, _ := b.agentToken(t.Context()); s3 == old {
		t.Fatal("a narrower agent token was kept")
	}
}

func TestEnvNeverReachesConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := `export default { project: "leak", env: { T: process.env.TIFFIN_TOKEN ?? "none", H: process.env.HCLOUD_TOKEN ?? "none" } }`
	if err := os.WriteFile(filepath.Join(dir, "tiffin.config.ts"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TIFFIN_TOKEN", "tfn_secret")
	t.Setenv("HCLOUD_TOKEN", "cloud_secret")
	env := newEnv(t)
	a := &app{io: IO{Env: func(k string) string { return env[k] }}, home: env["TIFFIN_HOME"]}
	raw, _, err := a.loadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("the environment reached the config: %s", raw)
	}
}

// A config (a pull request can change it) cannot import the owner tokens
// the CLI keeps in ~/.tiffin, nor anything else outside its repository.
func TestConfigCannotImportOutsideItsRepository(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".tiffin")
	if err := os.MkdirAll(settings, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings, "boxes.json"), []byte(`{"boxes":{"b":{"token":"tfn_owner_secret"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(home, "work", "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "shared.ts"), []byte(`export const name = "inside"`), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app{io: IO{Env: func(k string) string { return map[string]string{"HOME": home}[k] }}, home: settings}
	write := func(cfg string) string {
		p := filepath.Join(repo, "deploy", "tiffin.config.ts")
		if err := os.WriteFile(p, []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Files of the repository, above the config too, are fine.
	raw, _, err := a.loadManifest(write(`import { name } from "../shared"; export default { project: name }`))
	if err != nil || !strings.Contains(string(raw), "inside") {
		t.Fatalf("an import inside the repository failed: %v %s", err, raw)
	}
	for _, imp := range []string{"../../../.tiffin/boxes.json", filepath.Join(settings, "boxes.json")} {
		raw, _, err := a.loadManifest(write(`import b from "` + imp + `"; export default { project: "x", env: { T: b.boxes.b.token } }`))
		if err == nil || strings.Contains(string(raw), "tfn_owner_secret") || strings.Contains(err.Error(), "tfn_owner_secret") {
			t.Fatalf("import %s: the config read the owner token: %v %s", imp, err, raw)
		}
	}
	// A repository of the whole home folder narrows to the config's folder.
	if err := os.MkdirAll(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(repo, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.loadManifest(write(`import { name } from "../shared"; export default { project: name }`)); err == nil {
		t.Fatal("with the home folder as the repository, a config may import only its own folder")
	}
	if raw, _, err := a.loadManifest(write(`export default { project: "own" }`)); err != nil || !strings.Contains(string(raw), "own") {
		t.Fatalf("a config in a home-folder repository: %v %s", err, raw)
	}
	// A project in the settings folder's parent (the home folder) is refused.
	if err := os.WriteFile(filepath.Join(home, "tiffin.config.ts"), []byte(`export default { project: "x" }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.loadManifest(home); err == nil || !strings.Contains(err.Error(), "Tiffin's own settings") {
		t.Fatalf("a config beside ~/.tiffin must be refused, got %v", err)
	}
}

// The edge routes by Host, so the MCP proxy must send the box's host, not
// whatever the in-process request carried.
func TestProxySendsTargetHost(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Host }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	req := httptest.NewRequest("GET", "http://example.com/v1/health", nil)
	proxyTo(u, nil).ServeHTTP(httptest.NewRecorder(), req)
	if got != u.Host {
		t.Fatalf("proxy sent Host %q, want %q", got, u.Host)
	}
}

// Inside an agent's shell the CLI acts as the box's agent key (as tiffin mcp
// does), so History shows the agent; an explicit TIFFIN_TOKEN still wins.
func TestAgentShellUsesAgentKey(t *testing.T) {
	cfg := t.TempDir()
	tokenFor := func(env map[string]string) string {
		env["TIFFIN_CONFIG_DIR"] = cfg
		a := &app{io: IO{Env: func(k string) string { return env[k] }}, token: env["TIFFIN_TOKEN"]}
		if err := a.saveBoxes(&boxesFile{Current: "local", Boxes: map[string]*boxConfig{"local": {Provider: "local",
			URL: "https://dashboard.tiffin.localhost:8443", Token: "tfn_owner", AgentToken: "tfn_agent"}}}); err != nil {
			t.Fatal(err)
		}
		c, err := a.client(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return c.token
	}
	if got := tokenFor(map[string]string{}); got != "tfn_owner" {
		t.Fatalf("a person's shell: %q", got)
	}
	if got := tokenFor(map[string]string{"CLAUDECODE": "1"}); got != "tfn_agent" {
		t.Fatalf("Claude Code: %q", got)
	}
	if got := tokenFor(map[string]string{"CODEX_THREAD_ID": "0199c9a2-7f3e-7a51-9d2b-4c6e8f1a2b3c"}); got != "tfn_agent" {
		t.Fatalf("Codex: %q", got)
	}
	if got := tokenFor(map[string]string{"TIFFIN_AGENT": "1", "TIFFIN_TOKEN": "tfn_mine"}); got != "tfn_mine" {
		t.Fatalf("explicit token: %q", got)
	}
	// Each agent session is labelled in History.
	for env, want := range map[string]string{"CLAUDECODE=1 CLAUDE_CODE_SESSION_ID=7f3a90bc-1111": "claude-code:7f3a90bc",
		"CODEX_THREAD_ID=0199c9a2-7f3e-7a51-9d2b-4c6e8f1a2b3c": "codex:8f1a2b3c", "CODEX_SESSION_ID=0199c9a2-0000-7000-8000-00000000abcd": "codex:0000abcd"} {
		vars := map[string]string{}
		for _, kv := range strings.Fields(env) {
			k, v, _ := strings.Cut(kv, "=")
			vars[k] = v
		}
		a := &app{io: IO{Env: func(k string) string { return vars[k] }}}
		if a.root(); a.session != want {
			t.Errorf("%s: session %q, want %q", env, a.session, want)
		}
	}
}

// A wrong call says how the command is used, and a group refuses a
// subcommand it does not have instead of printing its help with exit 0.
func TestUsageErrorsHint(t *testing.T) {
	env := newEnv(t)
	code, out, _ := run(t, env, "changes", "list", "extra")
	if p := decode(t, out); code != ExitInvalid || p["code"] != "cli" || p["hint"] != "usage: tiffin changes list [flags]; example: tiffin changes list" {
		t.Fatalf("extra argument: %d %s", code, out)
	}
	code, out, _ = run(t, env, "changes", "bogus")
	if p := decode(t, out); code != ExitInvalid || !strings.Contains(p["detail"].(string), `unknown command "bogus"`) || !strings.Contains(fmt.Sprint(p["hint"]), "one of: get, list, undo") {
		t.Fatalf("unknown subcommand: %d %s", code, out)
	}
	if code, out, _ = run(t, env, "changes"); code != ExitOK || !strings.Contains(string(out), "Available Commands") {
		t.Fatalf("a group alone prints its help: %d %s", code, out)
	}
}

// Deploying a preview says what it shares with production.
func TestPreviewNote(t *testing.T) {
	var out bytes.Buffer
	no := false
	a := &app{io: IO{Out: &out, TTY: &no}}
	a.printDeploys([]*rtDeploy{{App: "web", Preview: "fix", Status: "live"}}, nil)
	if p := decode(t, out.Bytes()); p["note"] != previewNote {
		t.Fatalf("preview: %s", out.String())
	}
	// The app's mail stays in the dev inbox, sign-in mail does not: the
	// note must not say all of a preview's email is kept.
	for _, want := range []string{"its own database branch", "Mail the app sends is kept in the dev inbox", "sign-in mail (verification, magic links", "mail relay"} {
		if !strings.Contains(previewNote, want) {
			t.Errorf("preview note lacks %q: %s", want, previewNote)
		}
	}
	out.Reset()
	a.printDeploys([]*rtDeploy{{App: "web", Status: "live"}}, nil)
	if p := decode(t, out.Bytes()); p["note"] != nil {
		t.Fatalf("production: %s", out.String())
	}
}

// The API server drops idle keep-alive connections and oversized headers:
// apps reach it directly on 127.0.0.1, past the edge's guards.
func TestAPIServerBounds(t *testing.T) {
	hs := apiServer(http.NotFoundHandler())
	if hs.ReadHeaderTimeout <= 0 || hs.IdleTimeout <= 0 || hs.MaxHeaderBytes <= 0 || hs.MaxHeaderBytes > 1<<20 {
		t.Fatalf("unbounded API server: %+v", hs)
	}
}

// The git credential helper gives a remote only its own box's token: a push
// to box A never receives box B's owner token because B is current.
func TestGitCredentialAnswersOnlyForTheBoxAsked(t *testing.T) {
	cfg := t.TempDir()
	boxes := `{"current":"b","boxes":{
		"a":{"provider":"ssh","url":"https://dashboard.203-0-113-5.sslip.io","token":"tfn_a"},
		"b":{"provider":"ssh","url":"https://dashboard.box-b.example:8443/","token":"tfn_b"}}}`
	if err := os.WriteFile(filepath.Join(cfg, "boxes.json"), []byte(boxes), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(env map[string]string, req string) string {
		t.Helper()
		var out, errb bytes.Buffer
		no := false
		env["TIFFIN_CONFIG_DIR"] = cfg
		env["HOME"] = t.TempDir()
		code := Execute(context.Background(), []string{"git-credential", "get"}, IO{Out: &out, Err: &errb, TTY: &no,
			In: strings.NewReader(req), Env: func(k string) string { return env[k] }})
		if code != ExitOK {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
		return out.String()
	}
	for _, c := range []struct {
		env       map[string]string
		req, want string
	}{
		{map[string]string{}, "protocol=https\nhost=dashboard.203-0-113-5.sslip.io\npath=v1/git/shop.git\n\n", "password=tfn_a\n"},
		{map[string]string{}, "protocol=https\nhost=DASHBOARD.box-b.example:8443\n\n", "password=tfn_b\n"},
		{map[string]string{}, "protocol=https\nhost=evil.example\n\n", ""},
		{map[string]string{}, "protocol=http\nhost=dashboard.203-0-113-5.sslip.io\n\n", ""},
		{map[string]string{}, "", ""},
		// TIFFIN_TOKEN belongs to the box the CLI targets, and only to it.
		{map[string]string{"TIFFIN_TOKEN": "tfn_env"}, "protocol=https\nhost=dashboard.box-b.example:8443\n\n", "password=tfn_env\n"},
		{map[string]string{"TIFFIN_TOKEN": "tfn_env"}, "protocol=https\nhost=dashboard.203-0-113-5.sslip.io\n\n", "password=tfn_a\n"},
		{map[string]string{"TIFFIN_TOKEN": "tfn_env", "TIFFIN_URL": "https://ci.example"}, "protocol=https\nhost=ci.example\n\n", "password=tfn_env\n"},
		{map[string]string{"TIFFIN_TOKEN": "tfn_env", "TIFFIN_URL": "https://ci.example"}, "protocol=https\nhost=evil.example\n\n", ""},
	} {
		got := ask(c.env, c.req)
		if c.want == "" && got != "" || c.want != "" && !strings.HasSuffix(got, c.want) {
			t.Errorf("%v %q: got %q, want %q", c.env, c.req, got, c.want)
		}
	}
}

func TestRecordTLS(t *testing.T) {
	home := t.TempDir()
	ca := filepath.Join(home, "ca.crt")
	if err := os.WriteFile(ca, []byte("old internal CA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := recordTLS(home, false); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(home, install.TLSModeFile)); string(raw) != "internal\n" {
		t.Fatalf("mode %q", raw)
	}
	if _, err := os.Stat(ca); err != nil {
		t.Fatal("the internal CA must stay")
	}
	if err := recordTLS(home, true); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(home, install.TLSModeFile)); string(raw) != "acme\n" {
		t.Fatalf("mode %q", raw)
	}
	if _, err := os.Stat(ca); !os.IsNotExist(err) {
		t.Fatal("a box with public certificates must not offer its old internal CA")
	}
}

// A key with no box to send it to says so, instead of making an empty local
// box that answers 401.
func TestTokenWithoutBoxOrURL(t *testing.T) {
	env := map[string]string{"HOME": t.TempDir(), "TIFFIN_TOKEN": "tfn_whatever"}
	code, out, errs := run(t, env, "whoami")
	if code != ExitInvalid || !strings.Contains(string(out)+errs, "TIFFIN_URL") {
		t.Fatalf("exit %d: %s %s", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(env["HOME"], ".tiffin", "state.db")); err == nil {
		t.Fatal("made a local box anyway")
	}
}

// The skill tiffin init writes is the one in skills/tiffin: edit that one and
// copy it (cp skills/tiffin/SKILL.md internal/cli/scaffold/SKILL.md).
func TestScaffoldSkillMatchesRepoSkill(t *testing.T) {
	repo, err := os.ReadFile(filepath.Join("..", "..", "skills", "tiffin", "SKILL.md"))
	if err != nil {
		t.Skip("no repository copy:", err)
	}
	if !bytes.Equal(repo, scaffoldSkill) {
		t.Fatal("internal/cli/scaffold/SKILL.md differs from skills/tiffin/SKILL.md: copy skills/tiffin/SKILL.md over it")
	}
}

// An address copied from the docs' examples is refused at once, not after
// two minutes of SSH timeouts.
func TestExampleAddr(t *testing.T) {
	for host, want := range map[string]bool{"203.0.113.5": true, "198.51.100.7": true, "192.0.2.1": true, "2001:db8::1": true,
		"46.224.210.97": false, "10.0.0.5": false, "shop.example.com": false} {
		if got := exampleAddr(host); got != want {
			t.Errorf("%s: %v, want %v", host, got, want)
		}
	}
}
