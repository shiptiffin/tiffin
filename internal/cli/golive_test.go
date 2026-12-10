package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testCode = "tfe_0123456789abcdef0123456789abcdef01234567"

// cannedServer answers a script with canned output.
type cannedServer struct {
	out, stderr string
	err         error
	scripts     []string
}

func (f *cannedServer) Exec(_ context.Context, script string) (string, string, error) {
	f.scripts = append(f.scripts, script)
	return f.out, f.stderr, f.err
}

const readyAnswer = `{"state":"ready","name":"shop","domain":"shop.shiptiffin.app","managed":{"controlPlane":"https://shiptiffin.com","boxID":"box_1","licence":"tl1.a.b","publicKey":"cHVi","ownerName":"Sam"}}`

func TestEnrollServer(t *testing.T) {
	ctx := context.Background()
	f := &cannedServer{out: readyAnswer}
	en, err := enrollServer(ctx, f, "https://shiptiffin.com/", testCode)
	if err != nil {
		t.Fatal(err)
	}
	if en.Name != "shop" || en.Domain != "shop.shiptiffin.app" || en.Managed.BoxID != "box_1" || en.Managed.Licence != "tl1.a.b" || en.Managed.OwnerName != "Sam" {
		t.Fatalf("enrolment: %+v", en)
	}
	// The server asks, over IPv4, with the code: first to start, then how far it is.
	s := f.scripts[0]
	for _, want := range []string{"'https://shiptiffin.com/api/box/enroll'", "curl -4 ", "wget -4 ", `{"code":"` + testCode + `","op":"start"}`, `{"code":"` + testCode + `","op":"poll"}`} {
		if !strings.Contains(s, want) {
			t.Errorf("the script lacks %s:\n%s", want, s)
		}
	}

	for name, tc := range map[string]struct {
		srv  cannedServer
		want string
	}{
		"refused":        {cannedServer{out: `{"state":"refused","error":"This code is not valid, or it ran out. Get a new command at shiptiffin.com/start."}`}, "ran out"},
		"failed":         {cannedServer{out: `{"state":"failed","error":"set the DNS records: timeout"}`}, "set the DNS records"},
		"still pending":  {cannedServer{out: `{"state":"pending"}`}, "again in a minute"},
		"not JSON":       {cannedServer{out: "<html>502 Bad Gateway</html>"}, "does not understand: <html>502"},
		"nothing":        {cannedServer{out: ""}, "(nothing)"},
		"no licence":     {cannedServer{out: `{"state":"ready","name":"shop","domain":"shop.shiptiffin.app","managed":{"boxID":"box_1"}}`}, "incomplete"},
		"cannot reach":   {cannedServer{err: errors.New("exit status 7"), stderr: "curl: (7) Failed to connect"}, "could not reach shiptiffin.com over IPv4: curl: (7)"},
		"another state":  {cannedServer{out: `{"state":"later"}`}, "does not understand"},
		"an empty error": {cannedServer{out: `{"state":"refused"}`}, "refused the server"},
	} {
		if _, err := enrollServer(ctx, &tc.srv, "https://shiptiffin.com", testCode); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Nothing runs on the server for a code or an address that could not be real.
	for _, bad := range [][2]string{{"https://shiptiffin.com", "tfe_'; rm -rf /"}, {"https://shiptiffin.com", "tfe_short"}, {"shiptiffin.com", testCode}, {"file:///etc/passwd", testCode}} {
		f := &cannedServer{out: readyAnswer}
		if _, err := enrollServer(ctx, f, bad[0], bad[1]); err == nil || len(f.scripts) != 0 {
			t.Errorf("%v: ran %d scripts, err %v", bad, len(f.scripts), err)
		}
	}
}

// localShell runs the script here, as the server would.
type localShell struct{}

func (localShell) Exec(ctx context.Context, script string) (string, string, error) {
	cmd := exec.CommandContext(ctx, "bash", "-s")
	cmd.Stdin = strings.NewReader(script)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// The script for real, against a control plane that says pending once.
func TestEnrollScriptRuns(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl here")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash here")
	}
	var mu sync.Mutex
	var ops []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]string
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		ops = append(ops, r.Method+" "+r.URL.Path+" "+b["op"]+" "+b["code"]+" "+r.Header.Get("Content-Type")+" "+strings.SplitN(r.Header.Get("User-Agent"), "/", 2)[0])
		n := len(ops)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"state":"pending"}`))
			return
		}
		_, _ = w.Write([]byte(readyAnswer))
	}))
	defer srv.Close()
	en, err := enrollServer(context.Background(), localShell{}, srv.URL, testCode)
	if err != nil {
		t.Fatal(err)
	}
	if en.Name != "shop" || en.Managed.Licence != "tl1.a.b" {
		t.Fatalf("enrolment: %+v", en)
	}
	want := []string{"POST /api/box/enroll start " + testCode + " application/json tiffin", "POST /api/box/enroll poll " + testCode + " application/json tiffin"}
	if strings.Join(ops, "\n") != strings.Join(want, "\n") {
		t.Fatalf("asked:\n%s", strings.Join(ops, "\n"))
	}

	// A refusal comes back with its words, whatever the HTTP status.
	no := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"state":"refused","error":"This code is not valid, or it ran out."}`))
	}))
	defer no.Close()
	if _, err := enrollServer(context.Background(), localShell{}, no.URL, testCode); err == nil || !strings.Contains(err.Error(), "ran out") {
		t.Fatalf("a refusal: %v", err)
	}
	// Nothing answers.
	no.Close()
	if _, err := enrollServer(context.Background(), localShell{}, no.URL, testCode); err == nil || !strings.Contains(err.Error(), "could not reach") {
		t.Fatalf("nothing answers: %v", err)
	}
}

func TestMemoryWarning(t *testing.T) {
	for mb, warn := range map[int]bool{0: false, 957: true, 1963: true, 3499: true, 3500: false, 3814: false, 16000: false} {
		if got := memoryWarning(mb) != ""; got != warn {
			t.Errorf("%d MB: warning %v, want %v", mb, got, warn)
		}
	}
	if w := memoryWarning(957); !strings.Contains(w, "0.9 GB") {
		t.Errorf("warning: %s", w)
	}
	if n := serverMemoryMB(context.Background(), &cannedServer{out: "3814\n"}); n != 3814 {
		t.Errorf("memory: %d", n)
	}
	if n := serverMemoryMB(context.Background(), &cannedServer{err: errors.New("x")}); n != 0 {
		t.Errorf("memory after an error: %d", n)
	}
}

func TestGoLiveNeedsNameAndCode(t *testing.T) {
	env := newEnv(t)
	env["TIFFIN_CONFIG_DIR"] = filepath.Join(t.TempDir(), "cfg")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"go-live", "root@5.161.20.7", "--code", testCode}, "--name is required"},
		{[]string{"go-live", "root@5.161.20.7", "--name", "shop"}, "--code is required"},
		{[]string{"go-live", "root@5.161.20.7", "--name", "shop", "--code", "tfe_nope"}, "--code is required"},
		{[]string{"go-live", "root@203.0.113.5", "--name", "shop", "--code", testCode}, "example address"},
	} {
		code, out, stderr := run(t, env, tc.args...)
		if code != ExitInvalid || !strings.Contains(stderr+string(out), tc.want) {
			t.Errorf("%v: exit %d: %s %s", tc.args, code, stderr, out)
		}
	}
	if code, _, stderr := run(t, env, "go-live"); code == ExitOK {
		t.Errorf("no server: %s", stderr)
	}
	if _, err := os.Stat(filepath.Join(env["TIFFIN_CONFIG_DIR"], "boxes.json")); err == nil {
		t.Error("a refused go-live remembered a box")
	}
}

// A move names the box it starts from, so a project can leave the local box
// after tiffin up or go-live made the new server the current one.
func TestMoveFrom(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg")
	env := map[string]string{"HOME": t.TempDir(), "TIFFIN_CONFIG_DIR": cfg}
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	boxes := `{"current":"shop","boxes":{"local":{"provider":"local","url":"https://dashboard.tiffin.localhost:8443","token":"tfn_a"},"shop":{"provider":"ssh","url":"https://dashboard.shop.shiptiffin.app","token":"tfn_b"}}}`
	if err := os.WriteFile(filepath.Join(cfg, "boxes.json"), []byte(boxes), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"projects", "move", "hello", "--to", "shop"}, "tiffin projects move <project> --from <box> --to shop"},
		{[]string{"projects", "move", "hello", "--from", "shop", "--to", "shop"}, "the same box"},
		{[]string{"projects", "move", "hello", "--from", "nope", "--to", "shop"}, "no box named nope"},
		{[]string{"projects", "move", "hello", "--from", "local", "--to", "nope"}, "no box named nope"},
	} {
		code, out, stderr := run(t, env, tc.args...)
		if code != ExitInvalid || !strings.Contains(stderr+string(out), tc.want) {
			t.Errorf("%v: exit %d: %s %s", tc.args, code, stderr, out)
		}
	}
}
