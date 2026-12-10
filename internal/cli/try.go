package cli

// tiffin try: one command from nothing to a local box with a starter site
// deployed. It calls the same code as up, deploy and trust.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/provider"
	"github.com/shiptiffin/tiffin/internal/provider/lima"
	"github.com/shiptiffin/tiffin/internal/starters"
	"github.com/spf13/cobra"
)

// tryStarter is the starter `tiffin try` makes: the static site from
// internal/starters, plain files with no container, so its first deploy is quick.
const tryStarter = "static-site"

// tryFolder is the folder `tiffin try` makes when it is given no name.
const tryFolder = "hello-tiffin"

// localBoxName is the box `tiffin try` runs on this computer.
const localBoxName = "local"

// limaPage is where to get Lima when `tiffin try` cannot install it.
const limaPage = "https://lima-vm.io/docs/installation/"

func (a *app) tryCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "try [name]",
		Short: "Run Tiffin on this computer and deploy a starter site to it",
		Long: "Gets Tiffin running on this computer, with no account, card or server. In order, it:\n" +
			"  1. installs Lima, the VM tool, if it is missing (it asks first; --yes skips the question)\n" +
			"  2. starts a box in a Lima VM (tiffin up --provider local)\n" +
			"  3. makes a starter site in ./<name> (default " + tryFolder + ") and deploys it\n" +
			"  4. trusts the box's certificate in your login keychain (tiffin trust)\n" +
			"  5. opens the dashboard\n\n" +
			"Run it again to reuse the box and the project. The box is a VM on this computer, for trying Tiffin. Custom domains " +
			"do not work on it. Move the project to a server when it is ready.",
		Example: "  tiffin try\n  tiffin try my-site --yes",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runTry(cmd.Context(), first(args), yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "install Lima with Homebrew without asking")
	return cmd
}

// runTry is `tiffin try`. Each step is safe to run again.
func (a *app) runTry(ctx context.Context, name string, yes bool) error {
	start := time.Now()
	if name == "" {
		name = tryFolder
	}
	dir, err := filepath.Abs(name)
	if err != nil {
		return &exitError{ExitInvalid, err.Error()}
	}
	// Check the folder before anything is installed or started.
	kind, err := checkStarterDir(dir)
	if err != nil {
		return err
	}
	if err := ensureLima(ctx, a.limaDeps(), yes); err != nil {
		return err
	}
	bx, err := a.tryBox(ctx)
	if err != nil {
		return err
	}
	c, err := a.client(ctx)
	if err != nil {
		return err
	}
	defer c.close()

	if kind != dirTiffinProject {
		// A new project's name must be free on this box, or its apply would
		// change someone else's project.
		want := slugify(filepath.Base(dir))
		taken, err := a.projectTaken(ctx, c, want)
		if err != nil {
			return err
		}
		if taken {
			return &exitError{ExitInvalid, fmt.Sprintf("a project named %q is already on this box, and %s is a new folder. Run tiffin try with another name", want, dir)}
		}
		a.progress("writing the starter site to " + dir)
		if err := writeStarter(dir, want); err != nil {
			return &exitError{ExitError, err.Error()}
		}
	}
	pc, err := a.readProject(dir)
	if err != nil {
		return err
	}
	project, apps := pc.Project, appNames(pc)

	a.progress("planning project " + project)
	if err := a.applyProject(ctx, c, dir); err != nil {
		return err
	}
	live, err := a.appsLive(ctx, c, project, apps)
	if err != nil {
		return err
	}
	if live {
		a.progress("the starter is already live: not deploying it again")
	} else {
		if err := a.deployTarget(ctx, dir, "", nil, "", "", false); err != nil {
			return err
		}
		if a.code != ExitOK {
			return &exitError{ExitError, "the site did not go live: see the build log above, then run tiffin deploy in " + dir}
		}
	}
	appURL := tryAppURL(bx.URL, project)
	if got := a.checkURL(ctx, c, appURL); !strings.HasPrefix(got, "HTTP 2") {
		return &exitError{ExitError, "the site does not answer yet at " + appURL + " (" + got + "). Try again in a minute"}
	}

	trusted := true
	if runtime.GOOS == "darwin" && bx.CAFile != "" && !certTrusted(bx.CAFile) {
		fmt.Fprintln(a.io.Err, "Browsers only open the box without a warning once they trust its certificate, so the next step adds it to your login keychain, and macOS then asks for your password.")
		if err := a.trustBox(ctx, localBoxName, bx, false); err != nil {
			fmt.Fprintf(a.io.Err, "The certificate was not added (%v). Run tiffin trust to try again.\n", err)
			trusted = false
		}
	}
	// A sign-in link needs the owner token: an agent's key gets 403 for it.
	owner, err := a.boxClient(bx, bx.Token)
	if err != nil {
		return err
	}
	login, _ := a.loginLink(ctx, owner)
	opened := false
	if login != "" && runtime.GOOS == "darwin" {
		opened = exec.Command("open", login).Start() == nil
	}

	next := []string{
		"tiffin up --provider ssh --name prod --host root@YOUR_SERVER_IP",
		"tiffin projects move " + project + " --from " + localBoxName + " --to prod",
	}
	if !a.tty() {
		out := map[string]any{"project": project, "app": appURL, "dashboard": bx.URL, "files": dir, "trusted": trusted,
			"seconds": int(time.Since(start).Seconds()), "next": next}
		if login != "" && !opened {
			out["login"] = login
		}
		writeJSON(a.io.Out, out)
		return nil
	}
	w := a.io.Out
	fmt.Fprintf(w, "\n%s Tiffin is running on this computer %s\n\n", a.paint("✓", green), a.paint(fmt.Sprintf("(local · %s)", time.Since(start).Round(time.Second)), dim))
	fmt.Fprintf(w, "  %-10s %s\n", "App", a.paint(appURL, bold))
	fmt.Fprintf(w, "  %-10s %s\n", "Dashboard", a.paint(bx.URL, bold))
	fmt.Fprintf(w, "  %-10s %s\n", "Files", dir)
	if login != "" && !opened {
		fmt.Fprintf(w, "  %-10s %s %s\n", "Sign in", login, a.paint("(one-time, 10 min)", dim))
	}
	if opened {
		fmt.Fprintf(w, "\nThe dashboard opened in your browser.\n")
	}
	if !trusted {
		fmt.Fprintf(w, "\n%s Browsers will warn about the box's certificate until you run %s\n", a.paint("→", amber), a.paint("tiffin trust", bold))
	}
	fmt.Fprintf(w, "\nTo run this on a real server later, get any Ubuntu 26.04 server (24.04 also works) and run:\n\n")
	fmt.Fprintf(w, "  %s\n  %s\n\n", next[0], next[1])
	fmt.Fprintf(w, "Or let ShipTiffin keep that server updated, monitored and backed up: %s\n", a.paint("https://shiptiffin.com/start", bold))
	fmt.Fprintf(w, "Custom domains work on a server, not on this computer.\n")
	fmt.Fprintf(w, "The box on this computer stays until you run %s.\n", a.paint("tiffin down --confirm local", bold))
	return nil
}

// dirKind says what is at the folder `tiffin try` was given.
type dirKind int

const (
	dirMissing       dirKind = iota // nothing there: make the starter
	dirEmpty                        // an empty folder: put the starter in it
	dirTiffinProject                // a Tiffin project already: use it as it is
)

// checkStarterDir refuses a folder that is neither missing, empty nor a
// Tiffin project, so `tiffin try` never writes into someone else's files.
func checkStarterDir(dir string) (dirKind, error) {
	fi, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return dirMissing, nil
	case err != nil:
		return 0, &exitError{ExitError, err.Error()}
	case !fi.IsDir():
		return 0, &exitError{ExitInvalid, dir + " is a file. Pick another name with tiffin try <name>"}
	}
	if _, err := manifest.FindConfig(dir); err == nil {
		return dirTiffinProject, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, &exitError{ExitError, err.Error()}
	}
	if len(entries) == 0 {
		return dirEmpty, nil
	}
	return 0, &exitError{ExitInvalid, dir + " exists, is not a Tiffin project and is not empty. Pick another name with tiffin try <name>"}
}

// projectLine is the project line of the starter's tiffin.config.ts.
var projectLine = regexp.MustCompile(`(?m)^(\s*project: )"[^"]*"`)

// writeStarter writes the starter site into dir and names its project project.
func writeStarter(dir, project string) error {
	if err := starters.WriteTo(tryStarter, dir); err != nil {
		return err
	}
	cfg := filepath.Join(dir, "tiffin.config.ts")
	raw, err := os.ReadFile(cfg)
	if err != nil {
		return err
	}
	if len(projectLine.FindAllIndex(raw, -1)) != 1 {
		return fmt.Errorf("the %s starter's tiffin.config.ts has no project line", tryStarter)
	}
	out := projectLine.ReplaceAllString(string(raw), "${1}"+strconv.Quote(project))
	return os.WriteFile(cfg, []byte(out), 0o644)
}

// limaDeps are the machine's parts of the Lima check; tests replace them.
type limaDeps struct {
	goos        string
	in          io.Reader
	out         io.Writer
	available   func() error
	brewFound   func() bool
	installBrew func(context.Context) error
}

func (a *app) limaDeps() limaDeps {
	return limaDeps{
		goos:      runtime.GOOS,
		in:        a.io.In,
		out:       a.io.Err,
		available: lima.Available,
		brewFound: func() bool { _, err := exec.LookPath("brew"); return err == nil },
		installBrew: func(ctx context.Context) error {
			cmd := exec.CommandContext(ctx, "brew", "install", "lima")
			cmd.Stdout, cmd.Stderr = a.io.Err, a.io.Err
			return cmd.Run()
		},
	}
}

// ensureLima makes sure limactl is installed. On a Mac with Homebrew it asks
// first (yes skips the question) and then runs brew install lima. Anywhere
// else it stops with the install page.
func ensureLima(ctx context.Context, d limaDeps, yes bool) error {
	if d.available() == nil {
		return nil
	}
	if d.goos != "darwin" {
		return &exitError{ExitError, "limactl not found. Install Lima (" + limaPage + "), then run tiffin try again."}
	}
	if !d.brewFound() {
		return &exitError{ExitError, "limactl not found, and Homebrew is not installed. Install Lima from " + limaPage + ", then run tiffin try again."}
	}
	if !yes {
		ok, err := askYesNo(d.in, d.out, "Lima is needed to run a server on this Mac. Install it with Homebrew now? [Y/n] ")
		if err != nil {
			return &exitError{ExitInvalid, "no answer, so Lima was not installed. Run tiffin try --yes to install it without asking, or install Lima from " + limaPage}
		}
		if !ok {
			return &exitError{ExitError, "Lima is not installed, so tiffin try cannot start a box. Install it from " + limaPage + ", then run tiffin try again."}
		}
	}
	if err := d.installBrew(ctx); err != nil {
		return &exitError{ExitError, "brew install lima failed: " + err.Error()}
	}
	if err := d.available(); err != nil {
		return &exitError{ExitError, err.Error()}
	}
	return nil
}

// askYesNo prints question and reads one line: empty or y is yes. It returns
// an error when there is no answer at all (the input is closed).
func askYesNo(in io.Reader, out io.Writer, question string) (bool, error) {
	fmt.Fprint(out, question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true, nil
	}
	return false, nil
}

// needBoxUp reports whether the local box must be brought up: it is missing,
// its VM is not running, or it does not answer.
func needBoxUp(hasBox bool, st provider.State, answers bool) bool {
	return !hasBox || st != provider.StateRunning || !answers
}

// tryBox returns the local box, reusing it when its VM runs and it answers.
// Either way it becomes the current box, as tiffin up makes it.
func (a *app) tryBox(ctx context.Context) (*boxConfig, error) {
	f, err := a.loadBoxes()
	if err != nil {
		return nil, err
	}
	bx := f.Boxes[localBoxName]
	st, err := lima.New().State(ctx)
	if err != nil {
		return nil, &exitError{ExitError, err.Error()}
	}
	if !needBoxUp(bx != nil, st, bx != nil && a.boxAnswers(ctx, bx)) {
		f.Current = localBoxName
		if err := a.saveBoxes(f); err != nil {
			return nil, err
		}
		a.progress("the local box is running: reusing it")
		return bx, nil
	}
	bx, _, _, err = a.bringUpLocal(ctx, "")
	return bx, err
}

// boxAnswers reports whether the box's health check answers over HTTPS.
func (a *app) boxAnswers(ctx context.Context, bx *boxConfig) bool {
	c, err := a.boxClient(bx, bx.Token)
	if err != nil {
		return false
	}
	status, _, err := c.do(ctx, http.MethodGet, "/v1/health", nil, nil)
	return err == nil && status == http.StatusOK
}

// projectTaken reports whether the box already has a project named project.
func (a *app) projectTaken(ctx context.Context, c *client, project string) (bool, error) {
	status, raw, err := c.do(ctx, http.MethodGet, "/v1/projects", nil, nil)
	if err != nil {
		return false, &exitError{ExitError, err.Error()}
	}
	if status != http.StatusOK {
		return false, problemOf(status, raw)
	}
	return takenName(raw, project)
}

// takenName reads the box's project list (a JSON array of {name}) and
// reports whether project is in it.
func takenName(raw []byte, project string) (bool, error) {
	var ps []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &ps); err != nil {
		return false, &exitError{ExitError, "project list: " + err.Error()}
	}
	for _, p := range ps {
		if p.Name == project {
			return true, nil
		}
	}
	return false, nil
}

// applyProject plans the config in dir and applies it, with the plan's hash
// as the confirmation. A plan that changes nothing is not applied, so a second
// run does nothing here.
func (a *app) applyProject(ctx context.Context, c *client, dir string) error {
	raw, _, err := a.loadManifest(dir)
	if err != nil {
		return err
	}
	status, body, err := c.do(ctx, http.MethodPost, "/v1/plan", nil, map[string]any{"manifest": raw})
	if err != nil {
		return &exitError{ExitError, err.Error()}
	}
	if status != http.StatusOK {
		return problemOf(status, body)
	}
	hash, changes, err := planHash(body)
	if err != nil {
		return &exitError{ExitError, "plan: " + err.Error()}
	}
	if changes == 0 {
		return nil
	}
	status, body, err = c.do(ctx, http.MethodPost, "/v1/apply", nil, map[string]any{"manifest": raw, "confirm": hash, "intent": "Set up with tiffin try"})
	if err != nil {
		return &exitError{ExitError, err.Error()}
	}
	if status/100 != 2 {
		return problemOf(status, body)
	}
	return nil
}

// planHash reads a plan's hash and how many changes it makes.
func planHash(raw []byte) (string, int, error) {
	var p struct {
		Hash string            `json:"hash"`
		Ops  []json.RawMessage `json:"ops"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", 0, err
	}
	if p.Hash == "" {
		return "", 0, errors.New("the box sent no plan hash")
	}
	return p.Hash, len(p.Ops), nil
}

// appsLive reports whether every app has a live production deploy.
func (a *app) appsLive(ctx context.Context, c *client, project string, apps []string) (bool, error) {
	status, raw, err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/deploys", nil, nil)
	if err != nil {
		return false, &exitError{ExitError, err.Error()}
	}
	if status != http.StatusOK {
		return false, problemOf(status, raw)
	}
	return allLive(apps, raw)
}

// allLive reads a deploy list and reports whether each app has a live deploy
// that is not a preview. No apps means nothing is live.
func allLive(apps []string, raw []byte) (bool, error) {
	var page struct {
		Deploys []struct {
			App     string `json:"app"`
			Preview string `json:"preview"`
			Status  string `json:"status"`
		} `json:"deploys"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return false, &exitError{ExitError, "deploy list: " + err.Error()}
	}
	if len(apps) == 0 {
		return false, nil
	}
	for _, app := range apps {
		found := false
		for _, d := range page.Deploys {
			if d.App == app && d.Preview == "" && d.Status == "live" {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// appNames lists the apps in a project's config, sorted.
func appNames(pc *projectConfig) []string {
	names := make([]string, 0, len(pc.Apps))
	for n := range pc.Apps {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// tryAppURL is where an app with no routes answers: at its project's name,
// under the box's domain and port.
func tryAppURL(boxURL, project string) string {
	const dash = "://dashboard."
	if i := strings.Index(boxURL, dash); i >= 0 {
		return boxURL[:i] + "://" + project + "." + boxURL[i+len(dash):] + "/"
	}
	return boxURL
}

// certTrusted reports whether macOS already trusts the box's certificate
// authority for SSL, so trust does not ask for the password again.
func certTrusted(caFile string) bool {
	return exec.Command("security", "verify-cert", "-c", caFile, "-p", "ssl").Run() == nil
}
