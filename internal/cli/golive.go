package cli

// tiffin go-live: a server you already have, at any provider, becomes your
// ShipTiffin managed box. The command comes from shiptiffin.com/start with a
// one-time code. The server itself asks ShipTiffin with the code (so
// ShipTiffin sees the server's own address and points the box's
// shiptiffin.app name at it), gets a licence back, and Tiffin is installed
// over SSH from this computer as on any `tiffin up --provider ssh` box.
// ShipTiffin never gets a login to the server.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/version"
	"github.com/spf13/cobra"
)

// controlPlane is where a server enrols; TIFFIN_CONTROL_PLANE replaces it.
const controlPlane = "https://shiptiffin.com"

// managedWindow is when a managed box installs updates that need a restart
// (the provisioner sets the same for the servers it makes).
const managedWindow = "03:00"

// testedMemoryMB is the smallest server ShipTiffin sets up itself.
const testedMemoryMB = 3500

var enrollCode = regexp.MustCompile(`^tfe_[a-f0-9]{40}$`)

func (a *app) goLiveCmd() *cobra.Command {
	var o upOptions
	cmd := &cobra.Command{
		Use:   "go-live <user@host> --name <name> --code <code>",
		Short: "Make a server you already have your ShipTiffin managed box",
		Long: "Turns any Ubuntu 26.04 (or 24.04) server you can SSH into with sudo into your ShipTiffin managed box, at any provider. " +
			"Get the command, with its one-time code, at https://shiptiffin.com/start. In order, it:\n" +
			"  1. checks the server (Ubuntu version, sudo, memory)\n" +
			"  2. has the server ask ShipTiffin with the code; ShipTiffin points <name>.shiptiffin.app at the address it asked from\n" +
			"  3. installs Tiffin on the server over SSH, with the box's licence\n" +
			"  4. waits for https://dashboard.<name>.shiptiffin.app to answer\n\n" +
			"The server needs a public IPv4 address with ports 80 and 443 open. ShipTiffin never gets a login to it. " +
			"A server that already runs Tiffin (from tiffin up --provider ssh) keeps its projects and data. " +
			"Safe to run again while the code lasts (one hour).",
		Example: "  tiffin go-live root@5.161.20.7 --name shop --code tfe_…\n" +
			"  tiffin projects move hello-tiffin --to shop    # then bring a project over from another box",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.name == "" {
				return &exitError{ExitInvalid, "--name is required: the box's name, as on shiptiffin.com/start"}
			}
			if !enrollCode.MatchString(o.enroll) {
				return &exitError{ExitInvalid, "--code is required: the one-time code from shiptiffin.com/start (tfe_…). Copy the whole command from that page"}
			}
			o.provider, o.host = "ssh", args[0]
			return a.upServer(cmd, "ssh", o)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&o.name, "name", "", "the box's name: its address is <name>.shiptiffin.app")
	fl.StringVar(&o.enroll, "code", "", "the one-time code from shiptiffin.com/start")
	fl.StringVar(&o.identity, "identity", "", "SSH private key for the server (default: your SSH agent and keys)")
	fl.StringVar(&o.dataDisk, "data-disk", "", "an empty disk on the server for Tiffin's data, e.g. /dev/sdb (default: the system disk)")
	fl.StringVar(&o.dataDir, "data-dir", "", "a folder on the server for Tiffin's data (default: the system disk)")
	fl.StringVar(&o.binary, "binary", "", "linux tiffin binary to install (default: next to this one, or built from source)")
	return cmd
}

// execer runs a script on the server.
type execer interface {
	Exec(ctx context.Context, script string) (stdout, stderr string, err error)
}

// enrolment is what ShipTiffin answered a server that enrolled.
type enrolment struct {
	Name    string                 `json:"name"`
	Domain  string                 `json:"domain"`
	Managed platform.ManagedConfig `json:"managed"`
}

// enrollScript asks the control plane from the server, over IPv4, until the
// answer is no longer "pending" (three minutes at most), and prints the last
// answer. curl or wget: every Ubuntu server image has one.
func enrollScript(control, code string) string {
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	body := func(op string) string { return q(`{"code":"` + code + `","op":"` + op + `"}`) }
	return `set -u
url=` + q(strings.TrimRight(control, "/")+"/api/box/enroll") + `
ua=` + q("tiffin/"+version.Version) + `
ask() {
  if command -v curl >/dev/null 2>&1; then
    curl -4 -sS --max-time 20 -H 'Content-Type: application/json' -A "$ua" -d "$1" "$url"
  elif command -v wget >/dev/null 2>&1; then
    wget -4 -q -O - --timeout=20 --content-on-error --header='Content-Type: application/json' -U "$ua" --post-data="$1" "$url"
  else
    echo 'neither curl nor wget is installed on the server' >&2; return 9
  fi
}
out=$(ask ` + body("start") + `) || { [ -n "$out" ] && printf '%s' "$out" && exit 0; exit 7; }
i=0
while printf '%s' "$out" | grep -Eq '"state" *: *"pending"' && [ "$i" -lt 90 ]; do
  sleep 2
  i=$((i+1))
  out=$(ask ` + body("poll") + `) || true
done
printf '%s' "$out"
`
}

// enrollServer has the server enrol with ShipTiffin and returns its name,
// domain and managed settings.
func enrollServer(ctx context.Context, m execer, control, code string) (*enrolment, error) {
	u, err := url.Parse(control)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("TIFFIN_CONTROL_PLANE %q is not a URL", control)
	}
	if !enrollCode.MatchString(code) {
		return nil, errors.New("the code is not one from shiptiffin.com/start")
	}
	out, stderr, err := m.Exec(ctx, enrollScript(control, code))
	if err != nil {
		return nil, fmt.Errorf("the server could not reach %s over IPv4: %s", u.Host, orDefault(strings.TrimSpace(stderr), err.Error()))
	}
	var ans struct {
		State string `json:"state"`
		Error string `json:"error"`
		enrolment
	}
	if err := json.Unmarshal([]byte(out), &ans); err != nil {
		return nil, fmt.Errorf("%s gave the server an answer this tiffin does not understand: %s", u.Host, firstLineOf(out, 200))
	}
	switch ans.State {
	case "ready":
		en := ans.enrolment
		if en.Name == "" || en.Domain == "" || en.Managed.Licence == "" || en.Managed.BoxID == "" || en.Managed.PublicKey == "" {
			return nil, fmt.Errorf("%s sent incomplete settings; run the command again", u.Host)
		}
		if en.Managed.ControlPlane == "" {
			en.Managed.ControlPlane = strings.TrimRight(control, "/")
		}
		return &en, nil
	case "pending":
		return nil, fmt.Errorf("%s is still setting up the box's name. Run the command again in a minute", u.Host)
	case "failed", "refused":
		return nil, errors.New(orDefault(ans.Error, "ShipTiffin refused the server"))
	}
	return nil, fmt.Errorf("%s gave the server an answer this tiffin does not understand: %s", u.Host, firstLineOf(out, 200))
}

// serverMemoryMB reads the server's RAM (0 when it cannot be read).
func serverMemoryMB(ctx context.Context, m execer) int {
	out, _, err := m.Exec(ctx, `awk '/^MemTotal:/ {print int($2/1024)}' /proc/meminfo`)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n
}

// memoryWarning is what go-live says about a server smaller than the ones
// ShipTiffin sets up itself ("" for one that is not).
func memoryWarning(mb int) string {
	if mb <= 0 || mb >= testedMemoryMB {
		return ""
	}
	return fmt.Sprintf("this server has %.1f GB of memory. Tiffin, Postgres, Valkey and your apps share it; the servers ShipTiffin sets up itself have 4 GB", float64(mb)/1024)
}

func firstLineOf(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		s = s[:max] + "…"
	}
	return orDefault(s, "(nothing)")
}

// goLiveWait is how long go-live waits for the managed box's dashboard: its
// certificate comes over DNS, which takes longer than a plain install's.
const goLiveWait = 5 * time.Minute
