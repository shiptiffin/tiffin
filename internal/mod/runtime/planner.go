package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Never put app secrets in a transient unit's definition or systemd-run's
// argv. Read NUL-separated arguments without evaluation. Keep both files in
// PrivateTmp and return only their contents over a pipe. A preserved
// DynamicUser runtime directory can leave private data under /run/private.
const planScript = `set -eu
mapfile -d '' -t args
/usr/local/bin/railpack "${args[@]}" >&2
for file in /tmp/plan.json /tmp/info.json; do
  [[ -f "$file" && ! -L "$file" ]] || exit 1
  /usr/bin/cat -- "$file"
  printf '\0'
done`

func plannerArgs(src string, addrs []net.Addr) ([]string, error) {
	if !filepath.IsAbs(src) || src == "/" || filepath.Clean(src) != src || strings.ContainsAny(src, ":% \t\n\r\v\f\\\"'\x00") {
		return nil, errors.New("invalid build directory")
	}
	// mise can resolve versions over HTTPS. Exclude private, metadata and
	// local addresses, including the box's public addresses. Ubuntu's
	// systemd-resolved stub is the only loopback exception.
	// Transient units require numeric prefixes for the address groups.
	deny := "127.0.0.0/8 ::1/128 169.254.0.0/16 224.0.0.0/4 ff00::/8 0.0.0.0/8 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10 fc00::/7 fe80::/10"
	for _, addr := range addrs {
		if n, ok := addr.(*net.IPNet); ok && n.IP.IsGlobalUnicast() && !n.IP.IsPrivate() {
			deny += " " + n.IP.String()
		}
	}
	args := []string{"--quiet", "--wait", "--collect", "--pipe", "--expand-environment=no", "--working-directory=/tmp/source"}
	for _, prop := range []string{
		"DynamicUser=yes", "NoNewPrivileges=yes", "PrivateDevices=yes", "PrivateTmp=yes", "ProtectSystem=strict", "ProtectHome=yes",
		"ProtectProc=invisible", "ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectControlGroups=yes", "PrivateIPC=yes",
		"RestrictNamespaces=yes", "RestrictSUIDSGID=yes", "CapabilityBoundingSet=", "LockPersonality=yes", "UMask=0077",
		"TemporaryFileSystem=/var:ro /run:ro /etc:ro /usr/local:ro", "InaccessiblePaths=-/opt -/srv -/mnt -/media",
		"BindReadOnlyPaths=/usr/local/bin/railpack /etc/hosts /etc/resolv.conf /etc/ssl/certs -/etc/nsswitch.conf -/etc/ld.so.cache",
		"BindReadOnlyPaths=" + src + ":/tmp/source",
		"MemoryMax=768M", "TasksMax=96", "CPUQuota=150%", "RuntimeMaxSec=120", "TimeoutStopSec=5",
		// A cold Railpack cache unpacks mise into the private temporary
		// directory. That executable exceeds 128 MiB. The two JSON files
		// returned over the pipe still have separate 16 MiB limits.
		"LimitFSIZE=536870912", "LimitCORE=0",
		"RestrictAddressFamilies=AF_INET AF_INET6", "IPAddressDeny=" + deny, "IPAddressAllow=127.0.0.53/32",
	} {
		args = append(args, "--property="+prop)
	}
	return append(args, "--", "/usr/bin/env", "-i", "PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "HOME=/tmp", "MISE_PARANOID=1", "/bin/bash", "-c", planScript), nil
}

func (b *boxBuilder) preparePlan(ctx context.Context, req BuildRequest, args []string) error {
	// A binDir is only supplied by the in-process fake builder test harness.
	// Installed boxes always use the absolute path and fail closed.
	if b.binDir != "" {
		return runLogged(ctx, req.Log, req.SrcDir, b.tool("railpack"), args...)
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return fmt.Errorf("get planner network exclusions: %w", err)
	}
	unit, err := plannerArgs(req.SrcDir, addrs)
	if err != nil {
		return err
	}
	params := []string{"prepare", "/tmp/source", "--plan-out", "/tmp/plan.json", "--info-out", "/tmp/info.json"}
	params = append(params, args[6:]...)
	var input bytes.Buffer
	for _, v := range params {
		if strings.IndexByte(v, 0) >= 0 {
			return errors.New("invalid planner argument")
		}
		input.WriteString(v)
		input.WriteByte(0)
	}
	c := exec.CommandContext(ctx, "/usr/bin/systemd-run", unit...)
	c.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	c.Stdin = &input
	var output planOutput
	c.Stdout = &output
	// Even a file-backed logger must be a pipe, never an inherited host fd.
	if req.Log != nil {
		c.Stderr = struct{ io.Writer }{req.Log}
	}
	c.WaitDelay = 5 * time.Second
	if err := c.Run(); err != nil {
		return fmt.Errorf("isolated planning: %w", err)
	}
	return output.save(args[3], args[5])
}

const planFileLimit = 16 << 20

type planOutput struct{ data bytes.Buffer }

func (p *planOutput) Write(b []byte) (int, error) {
	if len(b) > 2*(planFileLimit+1)-p.data.Len() {
		return 0, errors.New("planner output exceeds limit")
	}
	return p.data.Write(b)
}

func (p *planOutput) save(planPath, infoPath string) error {
	plan, rest, ok := bytes.Cut(p.data.Bytes(), []byte{0})
	info, tail, end := bytes.Cut(rest, []byte{0})
	if !ok || !end || len(tail) != 0 || len(plan) > planFileLimit || len(info) > planFileLimit || !json.Valid(plan) || !json.Valid(info) {
		return errors.New("invalid planner output")
	}
	if err := savePlannerFile(planPath, plan); err != nil {
		return err
	}
	return savePlannerFile(infoPath, info)
}

// Publish a fresh 0600 file without opening or truncating a previous target.
func savePlannerFile(dst string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".plan-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), dst)
}
