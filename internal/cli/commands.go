package cli

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	tiffin "github.com/shiptiffin/tiffin"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/dashboard"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/edge/switchboard"
	"github.com/shiptiffin/tiffin/internal/install"
	"github.com/shiptiffin/tiffin/internal/manifest"
	tmcp "github.com/shiptiffin/tiffin/internal/mcp"
	authmod "github.com/shiptiffin/tiffin/internal/mod/auth"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/runtime"
	"github.com/shiptiffin/tiffin/internal/mod/runtime/vercelcfg"
	"github.com/shiptiffin/tiffin/internal/passkeys"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/sdkpkg"
	"github.com/shiptiffin/tiffin/internal/version"
	"github.com/spf13/cobra"
)

func (a *app) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the tiffin version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.tty() {
				fmt.Fprintln(a.io.Out, version.String())
				fmt.Fprintln(a.io.Out, "AGPL-3.0-only. Source: "+version.SourceURL()+" (tiffin licenses for the details)")
				return nil
			}
			writeJSON(a.io.Out, map[string]string{"name": "tiffin", "version": version.Version, "commit": version.Commit, "date": version.Date,
				"license": "AGPL-3.0-only", "source": version.SourceURL()})
			return nil
		},
	}
}

func (a *app) licensesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "licenses",
		Short: "Print Tiffin's licence and the third-party notices",
		Long: "Prints the licence Tiffin is under (AGPL-3.0-only), where the source of this version is, and the " +
			"third-party software inside the binary with its licences, NOTICE files and licence texts. " +
			"The dashboard shows the same at /licenses.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(a.io.Out, tiffin.Licenses(version.Version, version.SourceURL()))
			return err
		},
	}
}

// loadManifest evaluates the config at target (a file, a directory, or "" for
// the current directory) and returns the raw manifest JSON for the API.
func (a *app) loadManifest(target string) (json.RawMessage, string, error) {
	if target == "" {
		target = "."
	}
	path := target
	if fi, err := os.Stat(target); err == nil && fi.IsDir() {
		p, err := manifest.FindConfig(target)
		if err != nil {
			return nil, "", &exitError{ExitInvalid, err.Error()}
		}
		path = p
	}
	// The config is code from the repository, which anyone who can open a
	// pull request can change. It runs as a push deploys it: with no
	// environment (where tokens and cloud keys live) and importing only files
	// of its repository, never the CLI's settings (owner tokens).
	root, err := configRoot(path)
	if err != nil {
		return nil, path, &exitError{ExitInvalid, err.Error()}
	}
	holdsSettings := func(root string) string {
		for _, d := range []string{a.configDir(), a.home} {
			if filepath.IsAbs(d) && within(root, d) {
				return d
			}
		}
		return ""
	}
	if holdsSettings(root) != "" {
		// A repository of the whole home folder (dotfiles): the config's own folder only.
		abs, _ := filepath.Abs(path)
		root = filepath.Dir(abs)
	}
	if d := holdsSettings(root); d != "" {
		// The config runs as repository code: it must never be able to read these.
		return nil, path, &exitError{ExitInvalid, fmt.Sprintf("%s is in %s, which holds Tiffin's own settings (%s), and a config may read any file in its folder. "+
			"Move the project to a folder of its own, such as %s, and run tiffin there", filepath.Base(path), root, d, filepath.Join(root, "my-project"))}
	}
	raw, err := manifest.EvaluateJSONWithin(path, root, map[string]string{})
	if err != nil {
		return nil, path, &exitError{ExitInvalid, err.Error()}
	}
	return raw, path, nil
}

// configRoot is the folder a config may import from: its git repository
// (the nearest folder above it with a .git), else its own folder.
func configRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(abs)
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d, nil
		}
		up := filepath.Dir(d)
		if up == d {
			return dir, nil
		}
		d = up
	}
}

// within reports whether path is root or inside it, after resolving links.
func within(root, path string) bool {
	real := func(p string) string {
		p, _ = filepath.Abs(p)
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	r, p := real(root), real(path)
	return p == r || strings.HasPrefix(p, strings.TrimSuffix(r, string(filepath.Separator))+string(filepath.Separator))
}

func (a *app) planCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "plan [dir|file]",
		Short: "Show what applying tiffin.config.ts would change",
		Long: "Evaluates tiffin.config.ts and shows the plan: every create, update and delete, its risk tier and why, " +
			"and the plan hash to confirm. Never changes anything. Steps that would delete or revert changes made outside " +
			"the file (a domain added with `tiffin domains add`, a dashboard edit) are marked: run `tiffin pull` to keep them.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, path, err := a.loadManifest(first(args))
			if err != nil {
				return err
			}
			if err := a.call(cmd.Context(), http.MethodPost, "/v1/plan", nil, map[string]any{"manifest": raw}); err != nil {
				return err
			}
			a.vercelNotes(raw, filepath.Dir(path))
			return nil
		},
	}
}

// vercelNotes says, on a terminal, what deploys take from each app's
// vercel.json, so nothing it changes comes as a surprise.
func (a *app) vercelNotes(raw []byte, dir string) {
	var m struct {
		Apps map[string]struct {
			Path string `json:"path"`
		} `json:"apps"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	names := make([]string, 0, len(m.Apps))
	for n := range m.Apps {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v, err := vercelcfg.Read(filepath.Join(dir, filepath.FromSlash(orDefault(m.Apps[n].Path, "."))))
		switch {
		case err != nil:
			a.say("apps.%s: %v (its deploys fail until that is fixed)", n, err)
		case v != nil:
			a.say("apps.%s: vercel.json, read at each deploy: %s", n, orDefault(v.Summary(), "nothing the box uses"))
			if len(v.Ignored) > 0 {
				a.say("  not used by the box: %s", strings.Join(v.Ignored, ", "))
			}
		}
	}
}

func (a *app) applyCmd() *cobra.Command {
	var confirm, intent string
	var discardDrift bool
	cmd := &cobra.Command{
		Use:   "apply [dir|file]",
		Short: "Apply tiffin.config.ts (needs --confirm <plan hash>)",
		Long: "Plans tiffin.config.ts and applies it if --confirm matches the plan hash. Without --confirm, or if the plan " +
			"changed since you looked, nothing is applied: the plan is printed and the exit code is 4. " +
			"A plan that deletes or reverts changes made outside the file (a domain added with `tiffin domains add`, a dashboard edit) " +
			"also needs --discard-drift; run `tiffin pull` instead to keep them.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, _, err := a.loadManifest(first(args))
			if err != nil {
				return err
			}
			body := map[string]any{"manifest": raw}
			if confirm != "" {
				body["confirm"] = confirm
			}
			if intent != "" {
				body["intent"] = intent
			}
			if discardDrift {
				body["discardDrift"] = true
			}
			return a.call(cmd.Context(), http.MethodPost, "/v1/apply", nil, body)
		},
	}
	cmd.Flags().StringVar(&confirm, "confirm", "", "the plan hash (or first 8+ characters) you reviewed")
	cmd.Flags().BoolVar(&discardDrift, "discard-drift", false, "also remove changes made outside tiffin.config.ts that the plan marks (instead of tiffin pull)")
	cmd.Flags().StringVarP(&intent, "intent", "m", "", "why you are making this change, in one sentence")
	return cmd
}

func (a *app) undoCmd() *cobra.Command {
	var confirm, intent string
	cmd := &cobra.Command{
		Use:   "undo <change-id>",
		Short: "Undo a change (needs --confirm <undo plan hash>)",
		Long:  "Same as `tiffin changes undo`. Without --confirm the undo plan is printed and the exit code is 4.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if confirm != "" {
				body["confirm"] = confirm
			}
			if intent != "" {
				body["intent"] = intent
			}
			return a.call(cmd.Context(), http.MethodPost, "/v1/changes/"+url.PathEscape(args[0])+"/undo", nil, body)
		},
	}
	cmd.Flags().StringVar(&confirm, "confirm", "", "the undo plan's hash (or first 8+ characters)")
	cmd.Flags().StringVarP(&intent, "intent", "m", "", "why you are undoing, in one sentence")
	return cmd
}

//go:embed scaffold/AGENTS.md
var scaffoldAgents []byte

//go:embed scaffold/SKILL.md
var scaffoldSkill []byte

const configTemplate = `import { defineConfig } from "@shiptiffin/sdk";

// Your app in a box. Run "tiffin plan" to see what this would set up.
export default defineConfig({
  project: %q,
  sleepAfter: "24h", // unused for a day: its apps stop, and the next request wakes them
  apps: {
    web: { %s },
  },
  services: {
    postgres: {},
  },
});
`

func (a *app) initCmd() *cobra.Command {
	var project, framework string
	cmd := &cobra.Command{
		Use:   "init [dir]",
		Short: "Write a starter tiffin.config.ts",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := orDefault(first(args), ".")
			if p, err := manifest.FindConfig(dir); err == nil {
				return &exitError{ExitInvalid, "a config already exists: " + p}
			}
			if project == "" {
				abs, _ := filepath.Abs(dir)
				project = slugify(filepath.Base(abs))
			}
			path := filepath.Join(dir, "tiffin.config.ts")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			app, err := initApp(dir, framework)
			if err != nil {
				return err
			}
			// Check the package before writing the scaffold so a failed init can
			// be retried after correcting package.json.
			sdk, err := sdkpkg.Add(dir)
			switch {
			case errors.Is(err, sdkpkg.ErrNoPackageJSON):
				sdk = nil
			case err != nil:
				return err
			}
			settings := fmt.Sprintf("framework: %q", app.Framework)
			if app.Builder != "" {
				settings += fmt.Sprintf(", builder: %q", app.Builder)
			}
			if err := os.WriteFile(path, fmt.Appendf(nil, configTemplate, project, settings), 0o644); err != nil {
				return err
			}
			// Teach the agents that will work here how to work here: Claude Code
			// reads .claude/skills, Codex .agents/skills.
			extra := map[string][]byte{
				filepath.Join(dir, "AGENTS.md"):                               scaffoldAgents,
				filepath.Join(dir, ".claude", "skills", "tiffin", "SKILL.md"): scaffoldSkill,
				filepath.Join(dir, ".agents", "skills", "tiffin", "SKILL.md"): scaffoldSkill,
			}
			for p, b := range extra {
				if _, err := os.Stat(p); err == nil {
					continue // never overwrite the project's own files
				}
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(p, b, 0o644); err != nil {
					return err
				}
			}
			claudeMD, err := importAgents(dir)
			if err != nil {
				return err
			}
			if a.tty() {
				fmt.Fprintln(a.io.Out, app.Why)
				fmt.Fprintf(a.io.Out, "Wrote %s, AGENTS.md and the Tiffin agent skill for project %q.\n", path, project)
				if claudeMD != "" {
					fmt.Fprintf(a.io.Out, "Added @AGENTS.md to %s, so Claude Code reads AGENTS.md too.\n", claudeMD)
				}
				switch {
				case sdk != nil && sdk.FromNPM != "":
					fmt.Fprintf(a.io.Out, "@shiptiffin/sdk is installed from npm (%s).\n", sdk.FromNPM)
				case sdk != nil:
					fmt.Fprintf(a.io.Out, "Added @shiptiffin/sdk (%s, vendored: commit it). Run bun install.\n", strings.Join(sdk.Files, ", "))
				default:
					fmt.Fprintln(a.io.Out, "No package.json yet: once the app has one, `tiffin sdk add` vendors @shiptiffin/sdk into it.")
				}
				fmt.Fprintln(a.io.Out, "Next: tiffin plan")
			} else {
				out := map[string]any{"path": path, "project": project, "framework": app.Framework}
				if claudeMD != "" {
					out["claudeMd"] = claudeMD
				}
				if sdk != nil {
					out["sdk"] = sdk
				}
				writeJSON(a.io.Out, out)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project slug (default: the directory name)")
	cmd.Flags().StringVar(&framework, "framework", "", "framework to use instead of detecting it ("+strings.Join(initFrameworks, ", ")+")")
	return cmd
}

var initFrameworks = []string{"next", "hono", "bun", "static", "astro", "fastapi", "python"}

func initApp(dir, framework string) (runtime.RepoRoot, error) {
	if framework != "" {
		if !slices.Contains(initFrameworks, framework) {
			return runtime.RepoRoot{}, &exitError{ExitInvalid, "choose a --framework from: " + strings.Join(initFrameworks, ", ")}
		}
		return runtime.RepoRoot{Framework: framework, Why: "Using framework " + framework + "."}, nil
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return runtime.RepoRoot{}, err
	}
	roots, err := runtime.DetectAppRoots(dir)
	if err != nil {
		return runtime.RepoRoot{}, err
	}
	var folders []string
	for _, root := range roots {
		switch {
		case root.Path != "":
			if !root.Workspace {
				folders = append(folders, root.Path)
			}
		case root.Workspace:
			continue
		case root.Unsupported != "":
			return runtime.RepoRoot{}, &exitError{ExitInvalid, root.Why + ". To configure a custom build, choose --framework explicitly."}
		default:
			return root, nil
		}
	}
	if len(folders) > 0 {
		return runtime.RepoRoot{}, &exitError{ExitInvalid, "run tiffin init in an app folder: " + strings.Join(folders, ", ")}
	}
	// Empty or documentation-only repositories can still scaffold a Next.js
	// starter. For an unrecognized app, ask before writing a config for it.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return runtime.RepoRoot{}, err
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, ".md") && name != "license" && name != "readme" {
			return runtime.RepoRoot{}, &exitError{ExitInvalid, "could not detect an app in this folder. Run tiffin init in the app's folder or choose --framework (" + strings.Join(initFrameworks, ", ") + ")."}
		}
	}
	return runtime.RepoRoot{Framework: string(manifest.FrameworkNext), Why: "Starting a new Next.js app in this folder."}, nil
}

// importAgents makes the project's CLAUDE.md import AGENTS.md: Claude Code
// reads AGENTS.md by itself only when there is no CLAUDE.md. It appends one
// line and returns the file it changed ("" when there is none, or it already
// imports AGENTS.md).
func importAgents(dir string) (string, error) {
	var path, line string
	for _, f := range []struct{ path, line string }{
		{filepath.Join(dir, "CLAUDE.md"), "@AGENTS.md"},
		{filepath.Join(dir, ".claude", "CLAUDE.md"), "@../AGENTS.md"}, // imports are relative to the file
	} {
		b, err := os.ReadFile(f.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return "", err
		}
		if s := string(b); strings.Contains(s, "@AGENTS.md") || strings.Contains(s, "@../AGENTS.md") || strings.Contains(s, "@./AGENTS.md") {
			return "", nil
		}
		if path == "" {
			path, line = f.path, f.line
		}
	}
	if path == "" {
		return "", nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString("\n" + line + "\n"); err != nil {
		f.Close()
		return "", err
	}
	return path, f.Close()
}

func slugify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" || out[0] < 'a' || out[0] > 'z' {
		out = "app-" + out
	}
	if len(out) > 40 {
		out = strings.TrimRight(out[:40], "-")
	}
	return out
}

func (a *app) serveCmd() *cobra.Command {
	var addr, domain, publicURL, publicIPv6 string
	var withEdge, edgeExternal, onBox bool
	var httpsPort, httpPort int
	var tlsMode, acmeCA, acmeRoots, acmeEmail string
	var publicIPs, resolvers []string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the box API and MCP endpoint",
		Long: "Serves the Tiffin API at /v1, MCP (streamable HTTP, stateless, API key required) at /mcp and the dashboard at /. " +
			"With --edge it also runs the embedded HTTPS edge for dashboard.<domain>; with --edge-external it drives the one `tiffin edge` runs. " +
			"On first start it creates the owner token and prints it once.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			started := time.Now()
			envDefault(cmd, a.io.Env, map[string]string{"tls": "TIFFIN_TLS", "public-ip": "TIFFIN_PUBLIC_IP",
				"acme-ca": "TIFFIN_ACME_CA", "acme-ca-roots": "TIFFIN_ACME_CA_ROOTS", "acme-email": "TIFFIN_ACME_EMAIL", "dns-resolver": "TIFFIN_DNS_RESOLVER"})
			var reach platform.Reach
			var ecl *edge.Client
			var plat *platform.Platform
			var openErr error
			if onBox {
				// A box import swaps in its state while nothing holds it open.
				if _, err := platform.ApplyPendingImport(filepath.Dir(a.home), func(s string) { fmt.Fprintln(a.io.Err, s) }); err != nil {
					fmt.Fprintln(a.io.Err, "box import:", err)
				}
			}
			b, fresh, err := openBox(ctx, a.home, func(d *api.Deps) {
				d.Checks = func(ctx context.Context) []api.Check { return boxChecks(a.home, ecl, started) }
				if onBox {
					var err error
					reach, domain, publicURL, err = boxReach(ctx, d.DB, reachFlags{domain: domain, publicURL: publicURL, httpsPort: httpsPort,
						tls: tlsMode, ips: append(publicIPs, nonEmpty(publicIPv6)...), acmeCA: acmeCA, acmeRoots: acmeRoots, acmeEmail: acmeEmail, resolvers: resolvers})
					if err != nil {
						openErr = err
						return
					}
				}
				d.PublicURL = publicURL
				if onBox {
					sec, err := platform.OpenSecrets(d.DB, a.home)
					if err != nil {
						openErr = err
						return
					}
					plat = &platform.Platform{DB: d.DB, Engine: d.Engine, Tokens: d.Tokens, Secrets: sec, Home: a.home,
						DataRoot: filepath.Dir(a.home), Domain: domain, PublicURL: publicURL, Version: version.Version,
						Log: slog.New(slog.NewJSONHandler(a.io.Err, nil)), Reach: reach}
					plat.Restart = func(reason string) {
						plat.Log.Info("restarting the service", "reason", reason)
						// After the answer that asked for it is sent; systemd
						// (Restart=always) starts the service again.
						time.AfterFunc(time.Second, stop)
					}
					d.Platform = plat
					d.Engine.Estimate = plat.EstimateLoss
					if u, err := url.Parse(publicURL); err == nil && u.Hostname() != "" {
						am, err := passkeys.New(d.DB, u.Hostname(), strings.TrimRight(publicURL, "/"))
						if err != nil {
							openErr = err
							return
						}
						d.Passkeys = am
					}
				}
			})
			if err != nil {
				return err
			}
			defer b.Close()
			if openErr != nil {
				return openErr
			}
			if plat != nil {
				plat.BoxChecks = func(ctx context.Context) []platform.Check { return b.api.Status(ctx, started).Checks }
			}
			if onBox {
				nameOwner(ctx, b.tokens, a.io.Err)
			}
			if withEdge || edgeExternal {
				// Before the API answers: the installer reads it once the
				// new build is healthy.
				if err := recordTLS(a.home, reach.ACME); err != nil {
					return err
				}
			}
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return err
			}
			hs := apiServer(serveMux(b))
			errc := make(chan error, 2)
			go func() { errc <- hs.Serve(ln) }()
			upstream := ln.Addr().String()
			if onBox && edgeExternal {
				// The edge reaches the API on a socket in the box's home: apps
				// share the host network, and one could take the TCP port while
				// this service restarts and receive the dashboard's requests.
				sock := filepath.Join(a.home, apiSocket)
				_ = os.Remove(sock)
				uln, err := net.Listen("unix", sock)
				if err != nil {
					return err
				}
				_ = os.Chmod(sock, 0o600)
				go func() { errc <- hs.Serve(edgeListener{uln}) }()
				upstream = "unix/" + sock
			}
			base := "http://" + ln.Addr().String()
			withEdge = withEdge || edgeExternal
			if withEdge {
				// The edge proves itself to the API with a key only this process
				// and the edge know, so apps on the host's network can't forge
				// X-Forwarded-For (see api.SetEdgeKey).
				var k [24]byte
				_, _ = rand.Read(k[:])
				edgeKey := base64.RawURLEncoding.EncodeToString(k[:])
				api.SetEdgeKey(edgeKey)
				ecfg := edge.Config{Domain: domain, Apps: reach.AppsDomain, Dashboard: reach.Dashboard, DashboardURL: publicURL, Upstream: upstream, UpstreamKey: edgeKey, DataDir: filepath.Join(a.home, "edge"),
					HTTPPort: httpPort, HTTPSPort: httpsPort, Internal: !reach.ACME, AccessLog: accessLog(onBox)}
				if reach.ACME {
					ecfg.ACME = &edge.ACME{CA: reach.ACMEDirectory, Email: reach.ACMEEmail, TrustedRoots: reach.ACMERoots}
				}
				ecl, err = a.startEdge(ctx, ecfg, edgeExternal)
				if err != nil {
					return fmt.Errorf("start the HTTPS edge: %w", err)
				}
				if plat != nil {
					plat.Edge = ecl
					ecl.OnSwitchboardMoved(func() {
						if err := plat.RefreshRoutes(ctx); err != nil {
							plat.Log.Warn("routes after the switchboard moved", "err", err)
						}
					})
				}
				if publicURL != "" {
					base = publicURL
				}
			}
			if plat != nil {
				if err := plat.Start(ctx); err != nil {
					return fmt.Errorf("start platform: %w", err)
				}
				if err := plat.RefreshRoutes(ctx); err != nil {
					plat.Log.Error("routes", "err", err)
				}
			} else if ecl != nil {
				if err := ecl.SetRoutes(nil); err != nil {
					fmt.Fprintln(a.io.Err, "edge:", err)
				}
			}
			if withEdge && !reach.ACME {
				// Public: clients fetch it to trust the box's HTTPS (a local
				// box; with public certificates nobody needs it). The edge
				// makes it when it loads its first config.
				go writeCA(ctx, filepath.Join(a.home, "edge"), filepath.Join(a.home, "ca.crt"))
			}
			fmt.Fprintf(a.io.Err, "tiffin %s serving %s (API %s/v1, MCP %s/mcp, data %s)\n", version.Version, base, base, base, a.home)
			if fresh != "" && !isTerminal(a.io.Err) {
				// Never write a secret into a service log (journald keeps it).
				fmt.Fprintf(a.io.Err, "owner token created and saved to %s\n", filepath.Join(a.home, ownerTokenFile))
			} else if fresh != "" {
				fmt.Fprintf(a.io.Err, "\nOwner token (shown once, also saved to %s):\n  %s\n\n"+
					"Give agents their own API key, never this token, so History shows who did what:\n"+
					"  TIFFIN_TOKEN=<owner token> tiffin --url %s tokens create --name claude-code --projects all --access full\n"+
					"  claude mcp add --transport http tiffin %s/mcp --header \"Authorization: Bearer <key>\"\n\n",
					filepath.Join(a.home, ownerTokenFile), fresh, base, base)
			}
			select {
			case <-ctx.Done():
				sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				return hs.Shutdown(sctx)
			case err := <-errc:
				if errors.Is(err, http.ErrServerClosed) {
					return nil
				}
				return err
			}
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:7070", "API listen address (the edge proxies to it)")
	cmd.Flags().BoolVar(&withEdge, "edge", false, "also run the HTTPS edge (embedded Caddy, internal CA)")
	cmd.Flags().BoolVar(&edgeExternal, "edge-external", false, "drive the HTTPS edge `tiffin edge` runs (its own process, sockets in --home) instead")
	cmd.Flags().BoolVar(&onBox, "box", false, "run as a box: start platform modules (services, apps, reconcilers)")
	cmd.Flags().StringVar(&domain, "domain", "tiffin.localhost", "edge domain; the dashboard is dashboard.<domain>")
	cmd.Flags().IntVar(&httpsPort, "https-port", 443, "edge HTTPS port")
	cmd.Flags().IntVar(&httpPort, "http-port", 80, "edge HTTP port (redirects to HTTPS)")
	cmd.Flags().StringVar(&publicURL, "public-url", "", "the dashboard URL people use, for login links")
	cmd.Flags().StringVar(&tlsMode, "tls", "auto", "certificates: auto (public ACME on a server with a public IP, the internal CA otherwise), acme or internal [TIFFIN_TLS]")
	cmd.Flags().StringVar(&publicIPv6, "public-ipv6", "", "the server's public IPv6 address (same as adding it to --public-ip)")
	cmd.Flags().StringSliceVar(&publicIPs, "public-ip", nil, "the server's public address(es); default: the global addresses on its interfaces [TIFFIN_PUBLIC_IP]")
	cmd.Flags().StringVar(&acmeCA, "acme-ca", "", "ACME directory URL; default Let's Encrypt (tests: Pebble, or "+edge.LetsEncryptStaging+") [TIFFIN_ACME_CA]")
	cmd.Flags().StringVar(&acmeRoots, "acme-ca-roots", "", "PEM file of roots to trust for the ACME directory itself (a test CA) [TIFFIN_ACME_CA_ROOTS]")
	cmd.Flags().StringVar(&acmeEmail, "acme-email", "", "ACME account contact; also enables the ZeroSSL fallback [TIFFIN_ACME_EMAIL]")
	cmd.Flags().StringSliceVar(&resolvers, "dns-resolver", nil, "DNS servers (host:port) for the box's DNS checks; default public resolvers [TIFFIN_DNS_RESOLVER]")
	return cmd
}

// apiSocket is the API's socket for the edge, in the box's home.
const apiSocket = "api.sock"

// edgeListener accepts the edge's connections on the API's socket. They
// carry the client's address in X-Forwarded-For as the edge's loopback
// connections do, so they report a loopback peer, which the API trusts
// for it.
type edgeListener struct{ net.Listener }

func (l edgeListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return edgeConn{c}, nil
}

type edgeConn struct{ net.Conn }

func (edgeConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

// AccessLogPath is where the box's edge writes JSON access logs (analytics reads them).
const AccessLogPath = "/var/lib/tiffin/logs/access.log"

func accessLog(onBox bool) string {
	if onBox {
		return AccessLogPath
	}
	return ""
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// startEdge connects to the box's edge: the one `tiffin edge` runs
// (external), or one started in this process. Either way the control plane
// drives it over its socket, the same way.
func (a *app) startEdge(ctx context.Context, cfg edge.Config, external bool) (*edge.Client, error) {
	log := slog.New(slog.NewJSONHandler(a.io.Err, nil))
	sock, sb := filepath.Join(a.home, edge.EdgeSocket), "unix/"+filepath.Join(a.home, edge.SwitchboardSocket)
	if !external {
		srv := &edge.Server{Socket: sock, Control: filepath.Join(a.home, edge.ControlSocket), State: filepath.Join(a.home, edge.SnapshotFile),
			Switchboard: "127.0.0.1:0", Build: version.Version, Log: log}
		if err := srv.Start(ctx); err != nil {
			return nil, err
		}
		sb = srv.SwitchboardAddr()
	}
	var ctl switchboard.Control
	for _, m := range platform.Modules() {
		if c, ok := m.(switchboard.Control); ok {
			ctl = c
		}
	}
	if err := edge.ServeControl(ctx, filepath.Join(a.home, edge.ControlSocket), ctl); err != nil {
		return nil, err
	}
	o := edge.ClientOptions{Socket: sock, Base: cfg, Switchboard: sb, Local: !external, Log: log}
	if external {
		o.RestartEdge = func() { _ = exec.Command("systemctl", "restart", "tiffin-edge").Run() }
	}
	cl := edge.NewClient(o)
	cl.Start(ctx, 30*time.Second)
	return cl, nil
}

// recordTLS writes where the box's certificates come from (home/tls-mode:
// "acme" or "internal") for the installer, which fetches the box's CA only
// for internal certificates. With public certificates an internal CA from
// before is removed, so nobody is told to trust it.
func recordTLS(home string, acme bool) error {
	mode := "internal"
	if acme {
		mode = "acme"
		if err := os.Remove(filepath.Join(home, "ca.crt")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.WriteFile(filepath.Join(home, install.TLSModeFile), []byte(mode+"\n"), 0o644)
}

// writeCA copies the edge's internal CA root to dst once the edge made it.
func writeCA(ctx context.Context, dataDir, dst string) {
	for ctx.Err() == nil {
		if pem, err := edge.RootCAPEM(dataDir); err == nil {
			if old, err := os.ReadFile(dst); err != nil || string(old) != string(pem) {
				_ = os.WriteFile(dst, pem, 0o644)
			}
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// edgeCmd runs the box's edge process (unit tiffin-edge): Caddy and the
// switchboard, driven by `tiffin serve --edge-external`.
func (a *app) edgeCmd() *cobra.Command {
	var sb string
	cmd := &cobra.Command{
		Use:   "edge",
		Short: "Run the box's HTTPS edge (Caddy and the switchboard) for `tiffin serve`",
		Long: "Serves every site on the box from the last configuration `tiffin serve --edge-external` sent (kept in --home), " +
			"so restarting or updating the rest of Tiffin interrupts no app. Ports come from systemd (tiffin-edge.socket) when it passes them.",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if sb == "" {
				sb = "unix/" + filepath.Join(a.home, edge.SwitchboardSocket)
			}
			srv := &edge.Server{Socket: filepath.Join(a.home, edge.EdgeSocket), Control: filepath.Join(a.home, edge.ControlSocket),
				State: filepath.Join(a.home, edge.SnapshotFile), Switchboard: sb, Build: version.Version, Log: slog.New(slog.NewJSONHandler(a.io.Err, nil))}
			if err := srv.Start(ctx); err != nil {
				return err
			}
			fmt.Fprintf(a.io.Err, "tiffin %s edge: switchboard %s, socket %s\n", version.Version, srv.SwitchboardAddr(), srv.Socket)
			srv.Wait()
			return nil
		},
	}
	cmd.Flags().StringVar(&sb, "switchboard", "", "where the switchboard listens: unix/<path> or a loopback host:port (default: a socket in --home)")
	return cmd
}

func (a *app) provisionCmd() *cobra.Command {
	var strict bool
	cmd := &cobra.Command{
		Use:    "provision",
		Short:  "Install and update the box's system services (root, idempotent)",
		Long:   "Runs every module's provisioner: system packages, pinned downloads and systemd units. `tiffin up` runs it for you.",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if os.Geteuid() != 0 {
				return &exitError{ExitAuth, "provision must run as root on the box"}
			}
			// One run at a time: the box runs it again after a failure while
			// `tiffin up` may start one.
			if lock, err := os.OpenFile(platform.ProvisionReportPath+".lock", os.O_CREATE|os.O_RDWR, 0o600); err == nil {
				defer lock.Close()
				_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
			}
			sys := platform.NewSystem(func(s string) { fmt.Fprintln(a.io.Err, s) })
			// One broken service must not block updating Tiffin itself (the
			// update may be the fix): provision every module, record failures
			// for /v1/status, and fail only with --strict.
			started := time.Now()
			report := platform.ProvisionAll(cmd.Context(), sys, func(line string) { fmt.Fprintln(a.io.Err, line) })
			fmt.Fprintf(a.io.Err, "provisioned in %s\n", time.Since(started).Round(time.Second))
			if err := platform.SaveProvisionReport(report); err != nil {
				fmt.Fprintln(a.io.Err, "could not save the provision report:", err)
			}
			if failed := report.Failed(); len(failed) > 0 && strict {
				return &exitError{ExitError, "provisioning failed for: " + strings.Join(failed, ", ")}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&strict, "strict", false, "fail if any module fails to provision")
	return cmd
}

// serveMux routes the box's HTTP surface: the API under /v1, MCP at /mcp
// and the webhook inbox at /_tiffin/hooks/.
// apiServer is the API's HTTP server. Header reads and idle keep-alive
// connections are bounded (apps on the box reach 127.0.0.1:7070 directly,
// not through the edge's guards); whole-request read and write deadlines
// are not, as uploads of gigabytes and event streams legitimately run long:
// regular bodies have huma's 5-second read deadline per operation, and raw
// uploads must keep moving (api.UploadBody).
func apiServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
}

func serveMux(b *box) http.Handler {
	// /mcp lists the core tools; /mcp?tools=all lists every one.
	core := tmcp.NewServer(b.api, b.api.Handler(), version.Version, tmcp.FromHeader, tmcp.GroupCore)
	all := tmcp.NewServer(b.api, b.api.Handler(), version.Version, tmcp.FromHeader, tmcp.GroupAll)
	mux := http.NewServeMux()
	mux.Handle("/v1/", b.api.Handler())
	authmod.DashboardSignIn = b.api.DashboardOAuthCallback // the dashboard's own Google and GitHub sign-in
	mux.Handle("/api/auth/", authmod.DashboardHandler())   // sign-in callbacks for the box's keys
	mux.Handle(hooks.IngressPath, hooks.Handler())         // inbound webhooks on the box's own domain
	mux.Handle("/", dashboard.Handler())
	mux.Handle("/mcp", requireKey(b, sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		if r.URL.Query().Get("tools") == tmcp.GroupAll {
			return all
		}
		return core
	},
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
			// The box serves /mcp behind its edge under its public name, and every
			// request needs an API key (requireKey), so the SDK's loopback Host check
			// only refuses legitimate callers.
			DisableLocalhostProtection: true})))
	return mux
}

// requireKey refuses MCP requests without a valid key before any tool is
// listed or called: "run" executes its code before the API checks anything.
// Each tool call is still authorized by the API as that key.
func requireKey(b *box, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := b.tokens.Authenticate(r.Context(), r.Header.Get("Authorization")); err != nil {
			msg := "MCP needs an API key in the Authorization header."
			if r.Header.Get("Authorization") != "" {
				msg = "This API key is not valid: it was revoked, has expired, or is mistyped."
			}
			p := api.NewProblem(http.StatusUnauthorized, "unauthenticated", msg)
			p.Hint = `Create a key in the dashboard (Settings › API keys) or with tiffin tokens create, and connect with --header "Authorization: Bearer <key>".`
			w.Header().Set("WWW-Authenticate", `Bearer realm="tiffin"`)
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(p)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (a *app) mcpCmd() *cobra.Command {
	var tools string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run an MCP server on stdio",
		Long: "Speaks MCP over stdin/stdout, for agents that launch tools as subprocesses:\n" +
			"  claude mcp add tiffin -- tiffin mcp\n" +
			"It talks to the box from `tiffin up` as that box's agent API key: full access to every project,\n" +
			"recorded in History as an agent, never the owner. TIFFIN_URL and TIFFIN_TOKEN point it at another\n" +
			"box or key (a box in --home gets its own local agent key, also with full access to every project).\n" +
			"History labels each change with TIFFIN_SESSION if set (else mcp:stdio-<random>) and TIFFIN_MODEL.\n" +
			"--tools core (the default) lists the ~40 most-used tools plus run, which calls any other operation by name;\n" +
			"--tools all lists every operation as its own tool.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			group, err := tmcp.ParseGroup(tools)
			if err != nil {
				return &exitError{ExitInvalid, "--tools: " + err.Error()}
			}
			spec := api.New(api.Deps{Version: version.Version})
			var h http.Handler
			token := a.token
			_, bx := a.currentBox()
			switch {
			case a.url != "":
				u, err := url.Parse(a.url)
				if err != nil {
					return &exitError{ExitInvalid, "--url: " + err.Error()}
				}
				h = proxyTo(u, nil)
			case bx != nil && !a.homeExplicit:
				// The box from `tiffin up`: proxy over HTTPS, as its agent token.
				u, err := url.Parse(bx.URL)
				if err != nil {
					return &exitError{ExitInvalid, "box url: " + err.Error()}
				}
				tr, err := boxTransport(bx.CAFile)
				if err != nil {
					return err
				}
				h = proxyTo(u, tr)
				if token == "" {
					token = bx.AgentToken
				}
			default:
				b, _, err := openBox(ctx, a.home)
				if err != nil {
					return err
				}
				defer b.Close()
				h = b.api.Handler()
				if token == "" {
					// Agents never get the owner token implicitly: they get a
					// local agent key (full access to every project, recorded as an agent).
					t, err := b.agentToken(ctx)
					if err != nil {
						return err
					}
					token = t
				}
			}
			if token == "" {
				return &exitError{ExitAuth, "no token: set TIFFIN_TOKEN"}
			}
			srv := tmcp.NewServer(spec, h, version.Version, tmcp.Static(token), group)
			if a.url == "" && bx != nil && !a.homeExplicit && a.token == "" {
				name, _ := a.currentBox()
				a.addMoveTool(srv, name, bx) // a move spans two of the CLI's boxes
			}
			return srv.Run(ctx, &sdk.StdioTransport{})
		},
	}
	cmd.Flags().StringVar(&tools, "tools", tmcp.GroupCore, "which tools to list: core (most-used, plus run for the rest) or all")
	return cmd
}

// proxyTo forwards requests to u, with u's Host header (the edge routes by
// host, so the incoming request's Host must not leak through). A request cut
// off by the box reloading its edge is sent again when that is safe.
func proxyTo(u *url.URL, tr http.RoundTripper) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(u)
			r.Out.Host = u.Host
		},
		Transport: newRetryTransport(tr, nil),
	}
}

func (a *app) ownerCmd() *cobra.Command {
	owner := &cobra.Command{Use: "owner", Short: "Manage the box owner token (local access only)"}
	owner.AddCommand(&cobra.Command{
		Use:   "rotate",
		Short: "Revoke the owner token and issue a new one",
		Long:  "Needs local access to the box's data directory. Every token minted by the old owner keeps working until revoked.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.url != "" {
				return &exitError{ExitInvalid, "owner rotate runs on the box itself, not over TIFFIN_URL"}
			}
			b, _, err := openBox(cmd.Context(), a.home)
			if err != nil {
				return err
			}
			defer b.Close()
			secret, err := b.tokens.RotateOwner(cmd.Context())
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(a.home, ownerTokenFile), []byte(secret+"\n"), 0o600); err != nil {
				return err
			}
			if a.tty() {
				fmt.Fprintf(a.io.Out, "New owner token (also saved to %s):\n  %s\n", filepath.Join(a.home, ownerTokenFile), secret)
			} else {
				writeJSON(a.io.Out, map[string]string{"secret": secret})
			}
			return nil
		},
	})
	return owner
}

// quotaGetCmd shows a project's storage limit and what counts toward it:
// the storage part of the project's usage.
func (a *app) quotaGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <project>",
		Short: "Show a project's storage limit and what counts toward it",
		Long: "The project's storage limit (limitBytes: its own, or the box default; 0 means none), what it uses (usedBytes: its databases " +
			"and files together, and each part) and why it is read-only, if it is. The storage part of tiffin projects usage.",
		Example: "  tiffin storage quota get shop",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.client(ctx)
			if err != nil {
				return err
			}
			defer c.close()
			status, raw, err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(args[0])+"/usage", nil, nil)
			if err != nil {
				return &exitError{ExitError, err.Error()}
			}
			if status == http.StatusOK {
				var u struct {
					Storage map[string]any `json:"storage"`
				}
				if json.Unmarshal(raw, &u) != nil || u.Storage == nil {
					return &exitError{ExitError, "the box has not measured " + args[0] + "'s storage yet (it does every 30 seconds): try again shortly"}
				}
				u.Storage["project"] = args[0]
				raw, _ = json.Marshal(u.Storage)
			}
			a.emit(status, raw)
			a.code = exitFor(status, raw)
			return nil
		},
	}
}

func first(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

// nonEmpty returns s as a one-element list, or nothing when it is empty.
func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}
