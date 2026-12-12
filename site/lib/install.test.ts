import { describe, expect, test } from "bun:test";
import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const installer = join(import.meta.dir, "../public/install.sh");
const binary = "fixture CLI";
const digest = createHash("sha256").update(binary).digest("hex");

function install({ channel = "stable", signedChannel = channel, version = "1.2.3", valid = true, payload = binary } = {}) {
  const root = mkdtempSync(join(tmpdir(), "tiffin-install-"));
  const bin = join(root, "tools");
  const dest = join(root, "install dir");
  const target = join(dest, "tiffin");
  const log = join(root, "requests");
  try {
    mkdirSync(bin);
    mkdirSync(dest);
    writeFileSync(target, "previous CLI", { mode: 0o755 });
    writeFileSync(log, "");
    // No fallback PATH. Only local file utilities and our three fakes exist.
    for (const tool of ["awk", "chmod", "cut", "mkdir", "mktemp", "mv", "rm", "sed", "sha256sum", "shasum"]) {
      const command = Bun.which(tool);
      if (command) symlinkSync(command, join(bin, tool));
    }
    function fake(name: string, body: string) {
      writeFileSync(join(bin, name), "#!/bin/sh\nset -eu\n" + body, { mode: 0o755 });
    }
    fake("uname", 'case "$1" in -s) echo Linux ;; -m) echo x86_64 ;; *) exit 1 ;; esac');
    fake("curl", `
      while [ "$#" -gt 0 ]; do
        case "$1" in
          https://*) url="$1" ;;
          -o) shift; output="$1" ;;
        esac
        shift
      done
      case "$url" in
        "https://releases.shiptiffin.com/$TIFFIN_CHANNEL/manifest.json") echo manifest >> "$LOG"; printf '%s' "$MANIFEST" > "$output" ;;
        "https://releases.shiptiffin.com/$TIFFIN_CHANNEL/manifest.json.minisig") echo signature >> "$LOG"; echo signature > "$output" ;;
        https://fixture.invalid/tiffin) echo binary >> "$LOG"; printf '%s' "$PAYLOAD" > "$output" ;;
        *) exit 1 ;;
      esac
    `);
    fake("minisign", `
      echo verify >> "$LOG"
      [ "$1" = -Vq ] && [ "$2" = -P ] && [ -n "$3" ] && [ "$4" = -m ] && [ -s "$5" ] && [ "$6" = -x ] && [ -s "$7" ] || exit 1
      [ "$VALID" = yes ]
    `);
    const result = Bun.spawnSync(["/bin/sh", installer], {
      cwd: root,
      env: {
        PATH: bin, HOME: root, TMPDIR: root, LOG: log,
        TIFFIN_CHANNEL: channel, TIFFIN_INSTALL_DIR: dest,
        VALID: valid ? "yes" : "no", PAYLOAD: payload,
        MANIFEST: JSON.stringify({
          version, channel: signedChannel,
          artifacts: { "linux/amd64": { url: "https://fixture.invalid/tiffin", sha256: digest } },
        }, null, 2),
      },
    });
    return {
      code: result.exitCode,
      error: result.stderr.toString(),
      calls: readFileSync(log, "utf8").trim().split("\n"),
      installed: readFileSync(target, "utf8"),
      executable: (statSync(target).mode & 0o111) !== 0,
    };
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

describe("offline CLI installer", () => {
  const verify = ["manifest", "signature", "verify"];
  test("an invalid signature stops before downloading the binary", () => {
    const result = install({ valid: false });
    expect(result).toMatchObject({ code: 1, calls: verify, installed: "previous CLI" });
    expect(result.error).toContain("signature doesn't match");
  });
  test("a valid release signed for another channel is refused", () => {
    const result = install({ signedChannel: "edge" });
    expect(result).toMatchObject({ code: 1, calls: verify, installed: "previous CLI" });
    expect(result.error).toContain("not for the stable channel");
  });
  test("a malformed signed version stops before downloading the binary", () => {
    for (const version of ["", "latest", "1.2", "1.2.3-pre..2"]) {
      const result = install({ version });
      expect(result).toMatchObject({ code: 1, calls: verify, installed: "previous CLI" });
      expect(result.error).toContain("invalid version");
    }
  });
  test("a corrupted binary leaves the installed CLI intact", () => {
    const result = install({ payload: "damaged CLI" });
    expect(result).toMatchObject({ code: 1, calls: [...verify, "binary"], installed: "previous CLI" });
    expect(result.error).toContain("checksum doesn't match");
  });
  test("verified stable and edge releases install as executables", () => {
    for (const options of [{}, { channel: "edge", version: "v1.2.4-rc.1" }]) {
      expect(install(options)).toEqual({ code: 0, error: "", calls: [...verify, "binary"], installed: binary, executable: true });
    }
  });
});
