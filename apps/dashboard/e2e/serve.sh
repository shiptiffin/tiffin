#!/usr/bin/env bash
# Starts a seeded throwaway box for the Playwright smoke test, serving the
# production dashboard build embedded in the binary (so the real CSP applies).
#
#   bash e2e/serve.sh 7392        # used by playwright.config.ts
#
# E2E_BIN=/path/to/tiffin skips the dashboard and Go builds.
# E2E_PUBLIC_URL=http://localhost:5391 when the browser uses the Vite dev server.
set -euo pipefail
PORT="${1:-7392}"
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../../.." && pwd)"
DIR="${TMPDIR:-/tmp}"
DIR="${DIR%/}/tiffin-dash-e2e-$PORT"
# A run killed before its cleanup leaves its Postgres holding PGPORT.
pkill -f "tiffin-dash-e2e-$PORT/pg/bin/postgres" 2>/dev/null && sleep 1
rm -rf "$DIR"
mkdir -p "$DIR"
cleanup() {
  [ -n "${pid:-}" ] && kill "$pid" 2>/dev/null || true
  [ -x "$DIR/pg/bin/pg_ctl" ] && "$DIR/pg/bin/pg_ctl" -D "$DIR/pg/data" -m immediate stop >/dev/null 2>&1 || true
  rm -rf "$DIR"
}
trap cleanup EXIT
trap 'exit 0' TERM INT

BIN="${E2E_BIN:-}"
if [ -z "$BIN" ]; then
  (cd "$HERE/.." && bun run build >/dev/null)
  BIN="$DIR/tiffin"
  (cd "$ROOT" && go build -o "$BIN" ./cmd/tiffin)
fi

export TIFFIN_HOME="$DIR/box"
# The platform's own database (analytics, search, Front Desk), on the Postgres
# build the Go tests download. The box moves seed-analytics.ts's rows into it
# at its first start, as an upgrade does. Its owner is an ordinary role: a
# superuser would walk past row-level security.
TXZ="$(ls "$HOME"/.embedded-postgres-go/embedded-postgres-binaries-*.txz 2>/dev/null | tail -1 || true)"
if [ -n "$TXZ" ]; then
  PGPORT=$((PORT + 3000))
  mkdir -p "$DIR/pg"
  tar -xJf "$TXZ" -C "$DIR/pg"
  "$DIR/pg/bin/initdb" -D "$DIR/pg/data" -U postgres --auth=trust >/dev/null
  "$DIR/pg/bin/pg_ctl" -D "$DIR/pg/data" -o "-p $PGPORT -c listen_addresses=127.0.0.1 -c unix_socket_directories= -c fsync=off" -l "$DIR/pg/log" -w start >/dev/null
  printf 'CREATE ROLE tiffin_platform LOGIN;\nCREATE DATABASE tiffin_platform OWNER tiffin_platform;\n' >"$DIR/pg/init.sql"
  bun -e 'const s = new Bun.SQL(process.argv[1]); for (const q of (await Bun.file(process.argv[2]).text()).trim().split("\n")) await s.unsafe(q); await s.end();' "postgres://postgres@127.0.0.1:$PGPORT/postgres" "$DIR/pg/init.sql"
  export TIFFIN_PLATFORM_DATABASE_URL="postgres://tiffin_platform@127.0.0.1:$PGPORT/tiffin_platform"
else
  echo "no Postgres build in ~/.embedded-postgres-go (run go test ./internal/mod/platdb once): analytics, search and Front Desk will say they can't answer" >&2
fi
# A second box beside the usual one (another PORT) needs its own SMTP port.
[ "$PORT" = 7392 ] || export TIFFIN_SMTP_PORT="${TIFFIN_SMTP_PORT:-$((PORT + 10000))}"
SEED_SPREAD=1 bash "$HERE/seed.sh" "$BIN" >&2
bun "$HERE/seed-analytics.ts" "$DIR" >&2
# --box turns on passkeys and secrets. The public URL must be the
# origin the browser uses: passkeys are bound to it.
"$BIN" serve --box --public-url "${E2E_PUBLIC_URL:-http://localhost:$PORT}" --addr "127.0.0.1:$PORT" &
pid=$!
for _ in $(seq 1 50); do curl -fsS "http://127.0.0.1:$PORT/v1/health" >/dev/null 2>&1 && break; sleep 0.2; done
bash "$HERE/seed-live.sh" "$BIN" "http://127.0.0.1:$PORT" >&2
# The seeded analytics are in once the platform database answers.
if [ -n "${TIFFIN_PLATFORM_DATABASE_URL:-}" ]; then
  for _ in $(seq 1 100); do curl -fsS -H "Authorization: Bearer $(cat "$TIFFIN_HOME/owner-token")" "http://127.0.0.1:$PORT/v1/analytics/overview?project=hello&period=7d" >/dev/null 2>&1 && break; sleep 0.3; done
fi
touch "$DIR/ready"
wait "$pid"
