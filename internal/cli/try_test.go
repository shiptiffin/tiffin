package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/provider"
)

// fakeLima is a machine where Lima may be missing and Homebrew may install it.
type fakeLima struct {
	installed  bool
	brew       bool
	installs   int
	installErr error
}

func (f *fakeLima) deps(goos, in string) (limaDeps, *bytes.Buffer) {
	out := &bytes.Buffer{}
	return limaDeps{
		goos: goos,
		in:   strings.NewReader(in),
		out:  out,
		available: func() error {
			if f.installed {
				return nil
			}
			return errors.New("limactl not found")
		},
		brewFound: func() bool { return f.brew },
		installBrew: func(context.Context) error {
			f.installs++
			if f.installErr != nil {
				return f.installErr
			}
			f.installed = true
			return nil
		},
	}, out
}

func TestEnsureLima(t *testing.T) {
	cases := []struct {
		name      string
		goos      string
		installed bool
		brew      bool
		input     string
		yes       bool
		wantErr   string // substring; "" means no error
		wantCode  int
		installs  int
		prompted  bool
	}{
		{name: "already installed", goos: "darwin", installed: true, brew: true, installs: 0},
		{name: "linux without lima stops with the page", goos: "linux", wantErr: limaPage, wantCode: ExitError},
		{name: "mac without homebrew names the page", goos: "darwin", wantErr: "Homebrew is not installed", wantCode: ExitError},
		{name: "yes installs without asking", goos: "darwin", brew: true, yes: true, input: "n\n", installs: 1},
		{name: "enter means yes", goos: "darwin", brew: true, input: "\n", installs: 1, prompted: true},
		{name: "y means yes", goos: "darwin", brew: true, input: "y\n", installs: 1, prompted: true},
		{name: "n refuses", goos: "darwin", brew: true, input: "n\n", wantErr: "not installed", wantCode: ExitError, prompted: true},
		{name: "closed input refuses and says how to say yes", goos: "darwin", brew: true, input: "", wantErr: "--yes", wantCode: ExitInvalid, prompted: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeLima{installed: tc.installed, brew: tc.brew}
			d, out := f.deps(tc.goos, tc.input)
			err := ensureLima(context.Background(), d, tc.yes)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				var ee *exitError
				if !errors.As(err, &ee) || !strings.Contains(ee.msg, tc.wantErr) {
					t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
				}
				if ee.code != tc.wantCode {
					t.Errorf("exit code = %d, want %d", ee.code, tc.wantCode)
				}
			}
			if f.installs != tc.installs {
				t.Errorf("installs = %d, want %d", f.installs, tc.installs)
			}
			if got := strings.Contains(out.String(), "Install it with Homebrew now? [Y/n]"); got != tc.prompted {
				t.Errorf("prompted = %v, want %v (output %q)", got, tc.prompted, out.String())
			}
		})
	}
}

func TestAskYesNo(t *testing.T) {
	for in, want := range map[string]bool{"\n": true, "y\n": true, "YES\n": true, "n\n": false, "no\n": false, "maybe\n": false} {
		got, err := askYesNo(strings.NewReader(in), &bytes.Buffer{}, "? ")
		if err != nil || got != want {
			t.Errorf("askYesNo(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := askYesNo(strings.NewReader(""), &bytes.Buffer{}, "? "); err == nil {
		t.Error("closed input should be an error, not a yes")
	}
}

func TestCheckStarterDir(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "new")
	empty := filepath.Join(root, "empty")
	project := filepath.Join(root, "project")
	other := filepath.Join(root, "other")
	file := filepath.Join(root, "file.txt")
	for _, d := range []string{empty, project, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "tiffin.config.ts"), []byte("export default {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "README.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if k, err := checkStarterDir(missing); err != nil || k != dirMissing {
		t.Errorf("missing: %v, %v", k, err)
	}
	if k, err := checkStarterDir(empty); err != nil || k != dirEmpty {
		t.Errorf("empty: %v, %v", k, err)
	}
	if k, err := checkStarterDir(project); err != nil || k != dirTiffinProject {
		t.Errorf("tiffin project: %v, %v", k, err)
	}
	for _, bad := range []string{other, file} {
		if _, err := checkStarterDir(bad); err == nil {
			t.Errorf("%s: want a refusal", bad)
		}
	}
}

func TestWriteStarter(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-site")
	if err := writeStarter(dir, "my-site"); err != nil {
		t.Fatal(err)
	}
	cfg, err := os.ReadFile(filepath.Join(dir, "tiffin.config.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), `project: "my-site",`) || strings.Contains(string(cfg), `project: "my-site-`) {
		t.Errorf("config does not name the project:\n%s", cfg)
	}
	for _, f := range []string{"public/index.html", "public/styles.css"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("starter file %s: %v", f, err)
		}
	}
	if _, err := manifest.FindConfig(dir); err != nil {
		t.Errorf("the written folder is not a Tiffin project: %v", err)
	}
}

func TestTakenName(t *testing.T) {
	list := []byte(`[{"name":"shop","version":3},{"name":"hello-tiffin","version":1}]`)
	if got, err := takenName(list, "hello-tiffin"); err != nil || !got {
		t.Errorf("existing name: %v, %v", got, err)
	}
	if got, err := takenName(list, "blog"); err != nil || got {
		t.Errorf("free name: %v, %v", got, err)
	}
	if _, err := takenName([]byte("nope"), "blog"); err == nil {
		t.Error("a bad list should be an error")
	}
}

func TestPlanHash(t *testing.T) {
	if h, n, err := planHash([]byte(`{"hash":"abc123","ops":[{"kind":"create"}]}`)); err != nil || h != "abc123" || n != 1 {
		t.Errorf("plan with a change: %q %d %v", h, n, err)
	}
	if h, n, err := planHash([]byte(`{"hash":"abc123","ops":[]}`)); err != nil || n != 0 || h != "abc123" {
		t.Errorf("plan with no change: %q %d %v", h, n, err)
	}
	if _, _, err := planHash([]byte(`{"ops":[]}`)); err == nil {
		t.Error("a plan without a hash should be an error")
	}
}

func TestAllLive(t *testing.T) {
	live := []byte(`{"deploys":[
		{"app":"site","preview":"","status":"live"},
		{"app":"site","preview":"fix","status":"live"},
		{"app":"api","preview":"","status":"failed"}]}`)
	cases := []struct {
		name string
		apps []string
		raw  []byte
		want bool
	}{
		{"production live", []string{"site"}, live, true},
		{"only a preview is live", []string{"api"}, []byte(`{"deploys":[{"app":"api","preview":"pr-1","status":"live"}]}`), false},
		{"failed deploy", []string{"api"}, live, false},
		{"one of two apps missing", []string{"site", "api"}, live, false},
		{"no apps", nil, live, false},
		{"no deploys", []string{"site"}, []byte(`{"deploys":[]}`), false},
	}
	for _, tc := range cases {
		got, err := allLive(tc.apps, tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestNeedBoxUp(t *testing.T) {
	cases := []struct {
		hasBox  bool
		st      provider.State
		answers bool
		want    bool
	}{
		{true, provider.StateRunning, true, false}, // reuse
		{true, provider.StateRunning, false, true}, // running but not answering
		{true, provider.StateStopped, true, true},  // VM stopped: start and converge
		{true, provider.StateAbsent, false, true},  // VM gone
		{false, provider.StateRunning, true, true}, // no box on this computer yet
	}
	for _, tc := range cases {
		if got := needBoxUp(tc.hasBox, tc.st, tc.answers); got != tc.want {
			t.Errorf("needBoxUp(%v, %v, %v) = %v, want %v", tc.hasBox, tc.st, tc.answers, got, tc.want)
		}
	}
}

func TestTryAppURL(t *testing.T) {
	if got := tryAppURL("https://dashboard.tiffin.localhost:8443", "my-site"); got != "https://my-site.tiffin.localhost:8443/" {
		t.Errorf("app URL = %q", got)
	}
	if got := tryAppURL("https://box.example", "my-site"); got != "https://box.example" {
		t.Errorf("unexpected box URL shape: %q", got)
	}
}

func TestTryCommandIsRegistered(t *testing.T) {
	code, out, errs := run(t, newEnv(t), "try", "--help")
	if code != ExitOK {
		t.Fatalf("try --help exit %d: %s", code, errs)
	}
	if !strings.Contains(string(out), "--yes") || !strings.Contains(string(out), "hello-tiffin") {
		t.Errorf("help does not describe try:\n%s", out)
	}
}
