#!/usr/bin/env bash
# The routine update pass, run on the Mac every few days (there is no hosted
# CI for now). It
#   1. scans our dependencies for known vulnerabilities (Go and JS),
#   2. tests each open Renovate pull request locally and merges the ones that
#      pass: security fixes always, every other update with --all (a Bun
#      release waits for scripts/bun-canary.sh, which runs the demo apps),
#   3. with --deploy, updates the box (HCLOUD_TOKEN from .env) once anything
#      was merged,
#   4. with --box, looks after the box itself: installs every pending Ubuntu
#      update (Postgres packages stay with Tiffin's maintenance window),
#      reboots when the kernel or a running service needs it, rebuilds one
#      running app picked at random as a smoke test of the build path (apps
#      pick up base image, Node and Bun fixes on their next deploy), and
#      checks that every app is up: each web route answers over HTTPS and
#      each worker is live,
#   5. clears the Go, staticcheck and Bun caches its checks filled.
#
#   scripts/maintain.sh                        # defensive: scan + security fixes
#   scripts/maintain.sh --all --deploy --box   # the weekly full pass (Sunday agent)
#   TIFFIN_CONFIG_DIR=~/.tiffin-ovh-test scripts/maintain.sh --box-only --name oregon
#                                              # the box part alone, for another box
#
# Between passes the box takes Ubuntu security patches daily (unattended-upgrades)
# and Postgres minor updates in its maintenance window. scripts/box-inventory.sh
# prints what it runs, to check against new advisories.
set -uo pipefail
cd "$(dirname "$0")/.."

REPO=shiptiffin/tiffin
BOX=shiptiffin
CFG=${TIFFIN_CONFIG_DIR:-$HOME/.tiffin} # the CLI reads the same variable
ALL=0 DEPLOY=0 BOXPASS=0 REPOPASS=1
while [ $# -gt 0 ]; do
  case $1 in
    --all) ALL=1 ;;
    --deploy) DEPLOY=1 ;;
    --box) BOXPASS=1 ;;
    --box-only) BOXPASS=1 REPOPASS=0 ;; # skip the scan, Renovate and deploy: another box, same day
    --name) BOX=${2:?--name needs a box}; shift ;;
    *) echo "usage: scripts/maintain.sh [--all] [--deploy] [--box | --box-only] [--name BOX]" >&2; exit 2 ;;
  esac
  shift
done

step() { printf '\n==> %s\n' "$*"; }
merged=() failed=() skipped=() box=() found=0

checks() {
  make ci >/dev/null 2>&1 || { echo "  make ci failed"; return 1; }
  bun install --frozen-lockfile >/dev/null 2>&1 || { echo "  bun install failed"; return 1; }
  (cd apps/dashboard && bun run typecheck && bun run lint) >/dev/null 2>&1 || { echo "  dashboard checks failed"; return 1; }
  (cd packages/sdk && bun run build && bun test) >/dev/null 2>&1 || { echo "  SDK tests failed"; return 1; }
  (cd packages/astro && bun run typecheck && bun test) >/dev/null 2>&1 || { echo "  Astro integration tests failed"; return 1; }
  make site-test >/dev/null 2>&1 || { echo "  website tests failed"; return 1; }
}

if [ "$REPOPASS" = 1 ]; then
step "main is up to date"
git checkout -q main && git pull -q --ff-only origin main || { echo "cannot update main (local changes?)"; exit 1; }

step "known vulnerabilities"
if ! go run golang.org/x/vuln/cmd/govulncheck@latest ./...; then found=1; fi
if ! bun audit --audit-level=high; then found=1; fi

step "Renovate pull requests"
prs=$(gh pr list -R "$REPO" --author app/renovate --state open --json number,title,labels \
  --jq '.[] | "\(.number)\t\(.title)\t\([.labels[].name] | join(","))"')
while IFS=$'\t' read -r n title labels; do
  [ -z "$n" ] && continue
  if [[ ,$labels, == *,bun,* ]]; then
    skipped+=("#$n $title (Bun: run scripts/bun-canary.sh on its branch, then merge by hand)")
    continue
  fi
  security=0
  [[ $title == *"[SECURITY]"* ]] && security=1
  if [ "$security" = 0 ] && [ "$ALL" = 0 ]; then
    skipped+=("#$n $title (not a security fix; runs with --all)")
    continue
  fi
  echo "#$n $title"
  gh pr update-branch "$n" -R "$REPO" >/dev/null 2>&1 # on top of today's main
  sleep 5
  if gh pr checkout "$n" -R "$REPO" >/dev/null 2>&1 && checks; then
    git checkout -q main
    if gh pr merge "$n" -R "$REPO" --squash --delete-branch >/dev/null; then
      merged+=("#$n $title")
      git pull -q --ff-only origin main
    else
      failed+=("#$n $title (merge refused)")
    fi
  else
    git checkout -q main
    failed+=("#$n $title")
  fi
done <<<"$prs"

if [ "$DEPLOY" = 1 ] && [ ${#merged[@]} -gt 0 ]; then
  step "update the box"
  make build >/dev/null && (set -a && . ./.env && set +a &&
      if [ "$(jq -r --arg b "$BOX" '.boxes[$b].provider' "$CFG/boxes.json")" = hetzner ]; then
      bin/tiffin up --provider hetzner --name "$BOX" --ssh-key ~/.ssh/shiptiffin_ed25519 >/dev/null
    else
      bin/tiffin up --name "$BOX" >/dev/null
    fi) ||
    failed+=("box update")
fi
fi # REPOPASS

if [ "$BOXPASS" = 1 ]; then
  srv=$(jq -r --arg b "$BOX" '.boxes[$b].server' "$CFG/boxes.json")
  [ "$srv" = null ] && { echo "no server box named $BOX in $CFG/boxes.json" >&2; exit 2; }
  SSH=(ssh -o BatchMode=yes -o ConnectTimeout=15
    -o UserKnownHostsFile="$(jq -r .knownHosts <<<"$srv")"
    -i "$(jq -r .identity <<<"$srv")" "$(jq -r .ssh <<<"$srv")")
  tf() { bin/tiffin "$@"; }

  step "box: Ubuntu updates"
  # Everything pending except PGDG (Postgres minors go through Tiffin's own
  # maintenance window, which restarts Postgres safely) and CrowdSec (pinned
  # in internal/mod/protect/crowdsec.go; bump the pin instead, or the next
  # tiffin up refuses to downgrade it).
  # sudo: a box reached as a sudo user (ssh boxes such as oregon) rather than root.
  if "${SSH[@]}" 'sudo -n bash -s' <<'EOF'
set -e
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
pkgs=$(apt list --upgradable 2>/dev/null | awk -F/ 'NR>1 && $2 !~ /pgdg/ && $1 != "crowdsec" {print $1}')
if [ -n "$pkgs" ]; then
  echo "$pkgs" | tr '\n' ' '; echo
  apt-get install -y -qq --only-upgrade -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold $pkgs >/dev/null
fi
apt-get autoremove -y -qq --purge >/dev/null
apt-get clean
EOF
  then box+=("Ubuntu updates installed"); else failed+=("box: Ubuntu updates"); fi

  step "box: reboot if needed"
  why=$("${SSH[@]}" '[ -f /var/run/reboot-required ] && echo "kernel/system: $(tr "\n" " " </var/run/reboot-required.pkgs 2>/dev/null)";
    sudo -n needrestart -b 2>/dev/null | sed -n "s/^NEEDRESTART-SVC: //p" | tr "\n" " "')
  if [ -n "${why// /}" ]; then
    echo "rebooting for: $why"
    "${SSH[@]}" 'sudo -n systemctl reboot' >/dev/null 2>&1
    sleep 30
    back=0
    for _ in $(seq 60); do # up to 10 minutes
      if "${SSH[@]}" true 2>/dev/null && [ "$(tf health --json 2>/dev/null | jq -r .status)" = ok ]; then back=1; break; fi
      sleep 10
    done
    if [ "$back" = 1 ]; then box+=("rebooted ($why) and healthy again"); else failed+=("box: not healthy 10 minutes after reboot"); fi
  else
    echo "no reboot needed"
  fi

  # Every project's state once: "project|app|role|framework|release|routes".
  apps=$(for p in $(tf projects list --json | jq -r '.[].name'); do
    tf projects get "$p" --json | jq -r --arg p "$p" '
      .status as $st | .resources[] | select(.address|startswith("app/"))
      | [$p, (.address|sub("app/";"")), (.spec.role // "web"), (.spec.framework // ""),
         ($st[.address].release // "none"), ((.spec.routes // []) | join(","))] | join("|")'
  done)

  step "box: rebuild one app (smoke test)"
  # Not every app: each picks up base image, Node and Bun fixes on its next
  # deploy. One random live, non-static app proves the build path still works.
  pick=$(awk -F'|' '$4 != "static" && $5 == "live"' <<<"$apps" | awk 'BEGIN{srand()} {l[NR]=$0} END{if (NR) print l[int(rand()*NR)+1]}')
  if [ -n "$pick" ]; then
    IFS='|' read -r p a _ <<<"$pick"
    printf '%s/%s: ' "$p" "$a"
    id=$(tf deploys redeploy "$p" "$a" --no-wait --json 2>/dev/null | jq -r '.id // empty')
    if [ -z "$id" ]; then
      echo "cannot rebuild (prebuilt image or no source kept)"
    else
      for _ in $(seq 8); do # the API waits at most 300s per call: up to 40 minutes
        st=$(tf deploys get "$p" "$a" "$id" --wait 300 --json 2>/dev/null | jq -r '.status // "unknown"')
        case $st in queued | building | starting | restarting) ;; *) break ;; esac
      done
      echo "$st"
      if [ "$st" = live ]; then box+=("rebuilt $p/$a (smoke test)"); else failed+=("box: rebuild of $p/$a ($id: $st; tiffin deploys build-log $p $a $id)"); fi
    fi
  fi

  step "box: every app is up"
  domain=$(tf domain status --json 2>/dev/null | jq -r '.appsDomain // empty')
  up=0
  while IFS='|' read -r p a role _ release routes; do
    [ -z "$p" ] && continue
    if [ "$release" != live ]; then failed+=("box: $p/$a is not live ($release)"); continue; fi
    [ "$role" = worker ] && { up=$((up + 1)); continue; }
    for r in ${routes//,/ }; do
      [[ $r == *.* ]] && host=$r || host=$r.$domain
      code=$(curl -s -o /dev/null -m 20 -A "claude-code/maintain" -w '%{http_code}' "https://$host/")
      if [[ $code =~ ^[23] ]]; then up=$((up + 1)); else failed+=("box: https://$host/ ($p/$a) answered $code"); fi
    done
  done <<<"$apps"
  echo "$up up"
  box+=("$up app addresses and workers up")

  step "box: health"
  tf doctor >/dev/null 2>&1 && echo ok || failed+=("box: tiffin doctor reports a problem")
fi

if [ "$REPOPASS" = 1 ]; then
step "build caches"
# Every check rebuilds everything: give the disk back (the next run fills them again).
go clean -cache -testcache
rm -rf "${XDG_CACHE_HOME:-$HOME/Library/Caches}/staticcheck" "$HOME/.cache/staticcheck"
bun pm cache rm >/dev/null 2>&1 || true
fi

step "summary"
[ "$found" = 1 ] && echo "! known vulnerabilities reported above; fix them or wait for Renovate's pull request"
for x in ${merged[@]+"${merged[@]}"}; do echo "merged   $x"; done
for x in ${box[@]+"${box[@]}"}; do echo "box      $x"; done
for x in ${failed[@]+"${failed[@]}"}; do echo "FAILED   $x"; done
for x in ${skipped[@]+"${skipped[@]}"}; do echo "waiting  $x"; done
[ ${#merged[@]} -eq 0 ] && [ ${#failed[@]} -eq 0 ] && [ ${#box[@]} -eq 0 ] && echo "nothing to merge"
[ ${#failed[@]} -eq 0 ] && [ "$found" = 0 ]
