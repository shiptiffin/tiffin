package starters

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"

	"github.com/shiptiffin/tiffin/internal/version"
)

// A new Next.js app starts on the Next.js that npm calls latest, not on the
// version the starter was last tested with: the starter's pin only decides
// what an offline box (or a registry that does not answer) writes.

// Registry is npm's registry. Tests point it at their own server.
var Registry = "https://registry.npmjs.org"

// LatestTimeout is how long a new app waits for the registry before it keeps
// the starter's pin.
const LatestTimeout = 3 * time.Second

// NPMLatest is the version npm's latest tag points at for package pkg.
// client may be nil (a plain client is used); the caller's ctx bounds it.
func NPMLatest(ctx context.Context, client *http.Client, registry, pkg string) (string, error) {
	if client == nil {
		client = &http.Client{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(registry, "/")+"/"+pkg+"/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "tiffin/"+version.Version)
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry answered %s", res.Status)
	}
	var doc struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&doc); err != nil {
		return "", err
	}
	v, err := semver.StrictNewVersion(doc.Version)
	if err != nil || v.Prerelease() != "" {
		return "", fmt.Errorf("registry gave %q as the latest version", doc.Version)
	}
	return doc.Version, nil
}

// nextDepRe matches an exact-version dependency on next, eslint-config-next
// or an @next/* package in a package.json.
var nextDepRe = regexp.MustCompile(`("(?:next|eslint-config-next|@next/[^"]+)"\s*:\s*")(\d+\.\d+\.\d+)(")`)

// UseLatestNext rewrites the pinned next in dir's package.json (and
// eslint-config-next and @next/* packages) to the latest next on npm, when
// that is newer within the same major. It returns the version it wrote, "" when it changed
// nothing. A bump removes dir's bun.lock: the box installs with
// `bun install --frozen-lockfile`, which refuses a lockfile that does not
// match package.json, while without a lockfile it resolves afresh. The
// error says why nothing changed; callers log it and carry on.
func UseLatestNext(ctx context.Context, dir string) (string, error) {
	pj := filepath.Join(dir, "package.json")
	raw, err := os.ReadFile(pj)
	if err != nil {
		return "", err
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return "", nil
	}
	pinned, err := semver.StrictNewVersion(pkg.Dependencies["next"])
	if err != nil {
		return "", nil // no next, or a range: not the starter's pin
	}
	ctx, cancel := context.WithTimeout(ctx, LatestTimeout)
	defer cancel()
	latest, err := NPMLatest(ctx, nil, Registry, "next")
	if err != nil {
		return "", err
	}
	lv := semver.MustParse(latest)
	// Only within the pinned major: a new major can need a newer React or
	// break the starter, so it reaches new apps through a tested release.
	if lv.Major() != pinned.Major() || !lv.GreaterThan(pinned) {
		return "", nil
	}
	out := nextDepRe.ReplaceAllStringFunc(string(raw), func(m string) string {
		p := nextDepRe.FindStringSubmatch(m)
		if old, err := semver.StrictNewVersion(p[2]); err != nil || !old.LessThan(lv) {
			return m
		}
		return p[1] + latest + p[3]
	})
	if err := os.WriteFile(pj, []byte(out), 0o644); err != nil {
		return "", err
	}
	if err := os.Remove(filepath.Join(dir, "bun.lock")); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return latest, nil
}
