package runtime

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlannerConfinement(t *testing.T) {
	args, err := plannerArgs("/var/lib/tiffin/work/src", []net.Addr{
		&net.IPNet{IP: net.ParseIP("192.0.2.5")},
		&net.IPNet{IP: net.ParseIP("2001:db8::5")},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := strings.Join(args, " ")
	for _, want := range []string{"DynamicUser=yes", "NoNewPrivileges=yes", "PrivateTmp=yes", "BindReadOnlyPaths=/var/lib/tiffin/work/src:/tmp/source", "IPAddressDeny=", "192.0.2.5", "2001:db8::5", "MemoryMax=", "RuntimeMaxSec=", "TasksMax=", "/usr/bin/env -i", "/etc:ro", "/run:ro", "--expand-environment=no"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, arg := range args {
		if prefixes, ok := strings.CutPrefix(arg, "--property=IPAddressDeny="); ok {
			for _, entry := range strings.Fields(prefixes) {
				if _, _, err := net.ParseCIDR(entry); err != nil && net.ParseIP(entry) == nil {
					t.Fatalf("systemd-run requires a numeric address or prefix: %s", entry)
				}
			}
		}
	}
	for _, want := range []string{"127.0.0.0/8", "::1/128", "169.254.0.0/16", "fe80::/10", "224.0.0.0/4", "ff00::/8", "IPAddressAllow=127.0.0.53/32", "LimitFSIZE=536870912"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("missing %s", want)
		}
	}
	if planFileLimit != 16<<20 {
		t.Fatal("planner outputs should remain capped separately from the tool download")
	}
	for _, forbidden := range []string{"RuntimeDirectoryPreserve", "AF_UNIX"} {
		if strings.Contains(cmd, forbidden) {
			t.Errorf("unexpected %s", forbidden)
		}
	}
	for _, dir := range []string{"/foo:/etc", "/build\n/etc", "/tmp/'a", "/", "foo", "/a/../etc", "/tmp/%n"} {
		if _, err := plannerArgs(dir, nil); err == nil {
			t.Errorf("accepted unsafe bind path %q", dir)
		}
	}
}

func TestPlannerOutput(t *testing.T) {
	root := t.TempDir()
	plan, info, old := filepath.Join(root, "plan"), filepath.Join(root, "info"), filepath.Join(root, "old")
	if err := os.WriteFile(old, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(old, plan); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", "{}\x00", "{}\x00{}", "{}\x00bad\x00", "{}\x00{}\x00trailing"} {
		var out planOutput
		out.Write([]byte(raw))
		if err := out.save(plan, info); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	var out planOutput
	out.Write([]byte("{}\x00{\"ok\":true}\x00"))
	if err := out.save(plan, info); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{old: "original", plan: "{}", info: `{"ok":true}`} {
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != want {
			t.Fatalf("%s = %q, %v", path, raw, err)
		}
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v, %v", path, fi, err)
		}
	}
	if _, err := out.Write(make([]byte, 2*planFileLimit)); err == nil {
		t.Fatal("accepted oversized output")
	}
}

func TestReviewEnvironmentExcludesProductionCredentials(t *testing.T) {
	h := newHarness(t)
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY", "TIFFIN_QUEUE_KEY", "TIFFIN_AUTH_KEY", "SMTP_PASSWORD", "DATABASE_URL", "PAYMENT_TOKEN"} {
		h.mf.Env[k] = "production-only"
	}
	h.apply()
	for _, name := range []string{"pr-9", versionEnv("dep_01234567890123456789012345")} {
		e, err := h.r.environment(t.Context(), "shop", "api", name)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range e {
			if v == "production-only" {
				t.Errorf("%s inherited %s", name, k)
			}
		}
	}
}
