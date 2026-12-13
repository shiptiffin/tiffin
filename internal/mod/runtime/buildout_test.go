package runtime

import (
	"errors"
	"strings"
	"testing"

	"github.com/shiptiffin/tiffin/internal/manifest"
)

const statusEOF = "error: failed to receive status: rpc error: code = Unavailable desc = error reading from server: EOF"

func TestBuildKitDisconnect(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{statusEOF, true},
		{"error: failed to solve: rpc error: code = Unavailable desc = transport is closing", true},
		{"error: failed to receive status: rpc error: code = Unavailable desc = error reading from server: read unix @->/run/buildkit/buildkitd.sock: read: connection reset by peer", true},
		{"#7 1.03 " + statusEOF, false}, // A step's own tool.
		{"error: failed to solve: failed to fetch anonymous token: unexpected EOF", false},
		{"error: failed to receive status: rpc error: code = Canceled desc = context canceled", false},
		{"error: unexpected EOF", false},
	} {
		out := &buildOutput{}
		// buildctl can split an error across writes or omit the final newline.
		_, _ = out.Write([]byte(tc.line[:8]))
		_, _ = out.Write([]byte(tc.line[8:]))
		_ = out.Close()
		if got := out.interruption() != nil; got != tc.want {
			t.Errorf("%q: interrupted = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestBuildKitFailureHint(t *testing.T) {
	const compiler = "#9 0.8 src/app.ts(3,1): error TS2304: Cannot find name x."
	const killed = "#9 ERROR: process did not complete successfully: exit code: 137"
	for _, builder := range []string{"railpack", "dockerfile"} {
		for _, tc := range []struct {
			name, output, want string
		}{
			{"disconnect", statusEOF, "BuildKit"},
			{"kill and disconnect", "#9 0.8 Killed\n" + statusEOF, "BuildKit"},
			{"kill alone", killed, "buildctl exited"},
			{"compiler first", compiler + "\n" + statusEOF, "error TS2304"},
			{"compiler last", statusEOF + "\n" + compiler, "error TS2304"},
			{"compiler then kill", compiler + "\n" + killed, "error TS2304"},
		} {
			t.Run(builder+"/"+tc.name, func(t *testing.T) {
				bin, _ := fakeTools(t)
				writeFiles(t, bin, map[string]string{"buildctl": "#!/bin/sh\nprintf '%s' '" + tc.output + "' >&2\nexit 1\n"})
				b := &boxBuilder{eng: newFakeEngine(), binDir: bin, cgroupDir: t.TempDir()}
				req := buildReq(t, manifest.App{Framework: manifest.FrameworkBun}, map[string]string{
					"package.json": `{"scripts":{"start":"bun index.ts"}}`,
					"Dockerfile":   "FROM scratch",
				})
				if builder == "dockerfile" {
					req.Dockerfile = "Dockerfile"
				}
				_, err := b.Build(t.Context(), req)
				var failure *BuildError
				if !errors.As(err, &failure) {
					t.Fatalf("want BuildError, got %v", err)
				}
				if !strings.Contains(failure.Msg, tc.want) {
					t.Fatalf("want %q in %#v", tc.want, failure)
				}
				if tc.want == "error TS2304" {
					if strings.Contains(failure.Hint, "journalctl") {
						t.Fatalf("lost the compiler error: %#v", failure)
					}
					return
				}
				if strings.Contains(failure.Hint, "journalctl -u buildkit.service") != (tc.want == "BuildKit") ||
					!strings.Contains(failure.Hint, "journalctl -k") || !strings.Contains(failure.Hint, "OOM") {
					t.Fatalf("missing service diagnostics: %#v", failure)
				}
				for _, wrong := range []string{"ran out of memory", "fix it", "Node.js"} {
					if strings.Contains(failure.Msg+failure.Hint, wrong) {
						t.Errorf("misleading advice %q in %#v", wrong, failure)
					}
				}
			})
		}
	}
}
