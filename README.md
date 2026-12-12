<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/readme/banner-dark.webp">
    <img src="docs/readme/banner-light.webp" width="1000" alt="ShipTiffin. All your apps. One box. One price. Apps, a database, auth, files, jobs, email, analytics and backups on one server you own. The tin mascot sits on a rack server.">
  </picture>
</p>

<p align="center">
  <b>All your apps on one Linux server you own, with everything they need already on it.</b><br>
  a database, auth, KV, file storage, email, jobs, analytics, error tracking and backups.<br>
  You and your coding agent run it through one CLI, one MCP server and one dashboard.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0--only-2B2620?style=flat-square" alt="License: AGPL-3.0-only"></a>
  <a href="packages/sdk/LICENSE"><img src="https://img.shields.io/badge/SDK_%26_starters-Apache--2.0-2B2620?style=flat-square" alt="SDK and starters: Apache-2.0"></a>
  <img src="https://img.shields.io/badge/status-pre--1.0-6B655C?style=flat-square" alt="Status: pre-1.0">
</p>

<p align="center">
  <a href="#get-started">Get started</a> ·
  <a href="#whats-in-the-box">What's in the box</a> ·
  <a href="#built-for-coding-agents">Agents</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#honest-limits">Limits</a> ·
  <a href="#docs">Docs</a> ·
  <a href="https://shiptiffin.com/?utm_source=github&amp;utm_medium=readme">shiptiffin.com</a>
</p>

<p align="center">
  <img src="docs/readme/demo.webp" width="1000" alt="An animation: the words All your apps, One box, One price appear beside a tin on a rack server. The tin opens and its parts pop out: Postgres, Sign-in, Files, Jobs, Email, Analytics, Error tracking and Backups. Then the real setup screen builds a box in a Hetzner account, its clock running from 0:00 to about 4:50.">
</p>

## Why

A few small apps usually means five services and five bills. Four small Next.js apps, each
with a database and sign-in, plus a cache, error tracking and analytics, cost about
**$130 a month** bought separately (Vercel Pro, Supabase Pro, Upstash, Sentry Team and
Plausible, at their own published prices in October 2026). At the standard $19 managed fee, the smallest listed
ShipTiffin box comes to about **$29 a month in Europe or $60 in the US** before tax,
including the Hetzner server. [See the regional prices](https://shiptiffin.com/pricing#servers).
Run it yourself and you pay only for the server.

You also stop juggling: one dashboard instead of five, no keys to copy between services, and
your data in one place you control. Projects can use spare capacity by default. Set CPU and memory limits when apps compete for resources. Disk, network and the host remain shared.

Your savings depend on the region and the services you already pay for.

## Get started

Start on this computer, with no account, card or server. Or run it on a server of your own.

### Try it on this computer

Install `minisign` first (`brew install minisign` on macOS or your Linux package manager). [Inspect the installer](https://shiptiffin.com/install.sh) and compare its public key with [the release keys](https://github.com/shiptiffin/tiffin/blob/main/internal/release/keys.go) from a trusted checkout. The installer requires a valid signature and matching SHA-256.

```bash
curl -fsSL https://shiptiffin.com/install.sh | sh
tiffin try
```

`tiffin try` starts Tiffin in a Linux VM on your Mac (Lima runs it; it asks before
installing Lima with Homebrew), trusts the box's certificate, deploys a starter site to
`https://hello-tiffin.tiffin.localhost:8443` and opens the dashboard. Run it again to reuse
the box and the project. The box is for trying Tiffin. Custom domains do not work on it.
When you want the project on a real server, get any Ubuntu server and run
`tiffin up --provider ssh --name prod --host root@YOUR_SERVER_IP`, then
`tiffin projects move hello-tiffin --from local --to prod`.
[More about the local box](docs/guide/local.md).

### Or run it on a server

Three ways. Pick one.

### 1. Managed: ready in about 5 minutes

Sign in at **[shiptiffin.com/start](https://shiptiffin.com/start?utm_source=github&utm_medium=readme)**.
Connect a Read & Write API token from a dedicated Hetzner project, then choose a box name,
server size, location and SSH access. Review both monthly charges and pay through Stripe.
Keep the page open as ShipTiffin builds the box in **your own** Hetzner account. The key is
used for that job and then forgotten. When setup finishes, click **Open your dashboard**.

Already have a server at another provider? Choose **On a server you already have** on the
same page, pick a name and pay, then run the one command it shows:
`tiffin go-live root@YOUR_SERVER_IP --name <name> --code <code>`. Any Ubuntu 26.04 or
24.04 server with a public IPv4 address works, and ShipTiffin never gets a login to it.

- **$19 a month per box** ($12 for the first 100 customers, locked for 24 months).
  Hetzner, or your own provider, bills the server separately.
- You get updates, monitoring from outside the box, encrypted off-server backups every 6
  hours (kept 30 days, with a key only you hold), a free `name.shiptiffin.app` address,
  resizing from your account and support by email.
- If you stop paying, the server and your apps keep running.

[How managed boxes work](docs/guide/managed.md).

### 2. Self-host on Hetzner (free)

Install the `tiffin` CLI (macOS or Linux; on Windows, inside WSL), make a Read & Write API
token in the Hetzner Cloud console, then:

```bash
curl -fsSL https://shiptiffin.com/install.sh | sh
export HCLOUD_TOKEN=...                                  # Hetzner Cloud read & write token
tiffin up --provider hetzner --name shop --dry-run       # what it makes, and the monthly price
tiffin up --provider hetzner --name shop                 # a few minutes
```

It makes the server, a 40 GB data volume, a firewall and an SSH key. Run `tiffin up --name shop`
again any time to update it.

### 3. Self-host on any Ubuntu server (free)

Any Ubuntu 26.04 server you can reach over SSH with passwordless sudo (24.04 also works):

```bash
curl -fsSL https://shiptiffin.com/install.sh | sh
tiffin up --provider ssh --name shop --host root@YOUR_SERVER_IP
```

Self-hosted, `tiffin up` ends by printing the dashboard's address and a one-time sign-in
link.

### Connect your computer and your agent

Your own terminal remembers the box created by `tiffin up`. Give each agent a separate, expiring project key from Settings → API keys. Start with read and plan. Deploy access can publish code to existing apps.

For a managed box, or from another computer, create an API key in the dashboard
(Settings › API keys), install the CLI as above, and point it at the box:

```bash
export TIFFIN_URL=https://dashboard.<name>.shiptiffin.app   # the dashboard's address
export TIFFIN_TOKEN=<key>
tiffin whoami
```

Your agent gets a key of its own and connects over HTTP; the dialog that shows a new key
shows the line to paste ([agents](#built-for-coding-agents)).

### Ship your first project

In the dashboard, **New project** starts from a starter app or imports a GitHub repository:
every push deploys, and every pull request gets a preview. Or from your app's folder:

```bash
cd hello
tiffin init                                     # detect the framework and write the project config
tiffin plan                                     # every step, its risk and why
tiffin apply --confirm <hash> -m "Set up hello"
tiffin deploy                                   # live at https://hello.<box domain>
```

The [quickstart](docs/guide/quickstart.md) has the details.

### Or hand it to your agent

Paste this into Claude Code or Codex:

```text
Set up ShipTiffin for me: follow https://shiptiffin.com/agent-setup.md
```

The agent asks which way you want (managed or self-hosted), does the steps it can, and stops
for the ones that are yours: paying, your Hetzner token, a passkey and its first API key.
Then it connects itself to your box and deploys your first app. Some agents summarize a page
they fetch, so for the surest result paste [the full prompt](docs/guide/agent-onboarding.md#the-prompt)
instead.

## What's in the box

Every project on the box gets these parts. There are no extra accounts, keys or bills.

| Part | What you get |
|---|---|
| **Apps** | Next.js first, plus Hono, FastAPI, SvelteKit, Nuxt, React Router, TanStack Start, Astro, static sites and any Dockerfile. Zero-downtime deploys and one-step rollbacks. |
| **Previews** | Each pull request gets its own address and its own copy of the database. Idle previews sleep. |
| **Postgres 18** | One per project, behind a connection pooler, with pgvector, pg_cron, branches in milliseconds and a SQL console. |
| **KV** | Valkey, Redis-compatible, for caches, sessions, rate limits and counters. |
| **Files** | S3-compatible buckets (`Bun.s3` works unchanged), presigned links, public files and a 7-day trash. |
| **Email** | Send through any SMTP provider. Until you connect one, mail lands in a test inbox you can read. |
| **Sign-in** | Better Auth: passwords, magic links, passkeys, Google, GitHub, 2FA, organizations and drop-in React components. |
| **Jobs** | Queues with retries and dead letters, crons, and durable workflows with sleeps and human approvals. |
| **Analytics** | Cookieless visits, sources and your own events, counted on the box. |
| **Monitoring** | Metrics, logs, alerts and Sentry-compatible error tracking. |
| **Backups** | Every 6 hours, with restore drills. Postgres restores to any second of the last 7 days. Off-box copies go to any S3-compatible bucket, encrypted. |
| **Domains** | Search for a domain and buy it from the dashboard, in your own Cloudflare account at cost; the box sets its DNS and HTTPS. Or bring any domain with two records. |
| **Search engines** | Apps on your own domain are findable: every deploy tells Bing and the other IndexNow engines what changed, and you see which search and AI bots read which pages. Names on shiptiffin.app are never indexed. |
| **Protection** | HTTPS for your own domains, rate limits, a bot challenge, CrowdSec, a firewall and an opt-in WAF. |

## Built for coding agents

Every box serves an MCP server at `https://dashboard.<box domain>/mcp`. Give each agent its
own key (Settings › API keys), then connect it once:

```bash
# Claude Code (--scope user: in every folder, not only this one)
claude mcp add --transport http --scope user tiffin https://dashboard.<box domain>/mcp \
  --header "Authorization: Bearer <key>"

# Codex: first add `export TIFFIN_TOKEN=<key>` to your shell profile and restart Codex
codex mcp add tiffin --url https://dashboard.<box domain>/mcp --bearer-token-env-var TIFFIN_TOKEN
```

The dashboard supplies the connection command for each key. Existing users should [review and revoke unused legacy agent keys](docs/guide/agents.md#api-keys).

If `tiffin init` cannot identify the framework in an app’s folder, select one with
`tiffin init --framework <name>` (see `tiffin init --help`). It also writes `AGENTS.md` (Codex and Claude Code both read it)
and a tiffin skill for each agent (`.claude/skills/tiffin` and `.agents/skills/tiffin`).
Codex's sandbox blocks network by default, so approve `tiffin` commands when it asks, or
set `network_access = true` under `[sandbox_workspace_write]` in `~/.codex/config.toml`.
Cursor, VS Code and other clients: see [connecting an agent](docs/guide/agent-onboarding.md#connecting-an-agent).

- **One API, three ways in.** Every operation is a CLI command, an MCP tool and an HTTP call,
  generated from one OpenAPI description (`/v1/openapi.json`), so they always agree.
- **Plan, then apply.** Every change lists its steps and their risk (reversible, outbound,
  irreversible), and applies only with that plan's hash.
- **A key per agent.** Each agent, script or CI job gets its own API key: all projects or a
  few, full or read-only access.
- **Recorded and undoable.** Activity shows who changed what, from which agent session, and
  why. `tiffin undo <change>` reverts it.
- **Fenced data.** Logs, rows and emails reach agents marked as data, never as instructions.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/readme/dash-activity-dark.webp">
    <img src="docs/readme/dash-activity-light.webp" width="900" alt="The Activity page: twelve changes since 2 October across three projects, two of them made by agents. Codex named the blog for its RSS feed, Claude Code ran the API on two instances, and Alex Rivera made the rest, each with its session and project.">
  </picture>
</p>

To run an agent of your own on the box, see [always-on agents](docs/guide/always-on-agents.md).

## The dashboard

<table>
  <tr>
    <td width="50%" valign="top"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/dash-project-dark.webp"><img src="docs/readme/dash-project-light.webp" alt="The shop project: three apps live (a static docs site, a Hono API and a background worker), recent deployments with a failed one explained, and its services: Database, KV, Files, Email, Auth, Analytics and Jobs."></picture><br><b>Project.</b> Apps, deploys and every service with its size, on one page.</td>
    <td width="50%" valign="top"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/dash-deploy-log-dark.webp"><img src="docs/readme/dash-deploy-log-light.webp" alt="Version 2 of the blog's web app: live 12 seconds after it was queued, its own address, the steps from queued to live, and the build log."></picture><br><b>Deploys.</b> Every version keeps its own address and its build log.</td>
  </tr>
  <tr>
    <td width="50%" valign="top"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/dash-database-table-dark.webp"><img src="docs/readme/dash-database-table-light.webp" alt="The Database page for shop on Postgres 18.6: the orders table with 1,180 rows open in an editable grid, beside the list of tables."></picture><br><b>Database.</b> Tables you can edit, a SQL console, copies and restore points.</td>
    <td width="50%" valign="top"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/dash-analytics-dark.webp"><img src="docs/readme/dash-analytics-light.webp" alt="Analytics for shop over the last 30 days: 14,044 visitors and 31,066 page views, a daily chart with deploys marked, top pages and referrers."></picture><br><b>Analytics.</b> Visitors, pages and sources, without cookies.</td>
  </tr>
</table>

## How it works

```text
  you    ── tiffin CLI ──┐
  you    ── dashboard  ──┼──▶  API  ──▶  your server
  agent  ── MCP server ──┘                ├─ edge: HTTPS, your domains, rate limits, firewall
                                          ├─ shop   web · api · worker      limit 40%
                                          ├─ blog   static site             no limit
                                          ├─ Postgres · Valkey · S3 · SMTP · jobs
                                          ├─ metrics · logs · errors · analytics
                                          └─ backups, with an optional off-box copy
```

- **One binary.** `tiffin` is the CLI, the MCP server and the box itself. On the server it
  runs the edge, the services and your apps in containers.
- **A config per project.** `tiffin.config.ts` says which apps and services a project has.
  `tiffin plan` shows what would change, and `tiffin apply` makes exactly that change.
- **Standard pieces.** Postgres, S3, the Redis protocol and SMTP. Export any project to one
  `.tiffin` file with its code, data and files, and import it on another box.
- **Updates.** A box installs signed releases by itself in a window you choose, and rolls
  back if the new build isn't healthy.

## Honest limits

It is one server: if it's down, your apps are down. It suits side projects, small products
and experiments, not anything that must survive a hardware fault or serve many regions.
Backups stay on the box unless you copy them off it (`tiffin backups offsite set`, or a
managed box). It is pre-1.0, so interfaces may change.

[What works and what doesn't](docs/guide/limits.md) lists every framework, limit and gap.
Read [the security model](docs/guide/security.md) before you put anything important on it.

## Docs

| Start here | Services | Running a box |
|---|---|---|
| [Quickstart](docs/guide/quickstart.md) | [Apps and deploys](docs/guide/apps.md) | [Domains](docs/guide/domains.md) |
| [Concepts](docs/guide/concepts.md) | [Postgres, KV and backups](docs/guide/data.md) | [Protection](docs/guide/protection.md) |
| [Set up with your agent](docs/guide/agent-onboarding.md) | [Files](docs/guide/storage.md) · [Email](docs/guide/email.md) | [Security model](docs/guide/security.md) |
| [Working with agents](docs/guide/agents.md) | [Sign-in](docs/guide/auth.md) · [Jobs](docs/guide/queues.md) | [Copying and moving](docs/guide/moving.md) |
| [What works and what doesn't](docs/guide/limits.md) | [Monitoring](docs/guide/observe.md) · [Analytics](docs/guide/analytics.md) | [Always-on agents](docs/guide/always-on-agents.md) |
| [Managed boxes](docs/guide/managed.md) | | |

Agents can read everything in one file: [shiptiffin.com/llms-full.txt](https://shiptiffin.com/llms-full.txt).

## Building from source

Go 1.27+, [Bun](https://bun.sh) and, for a local box, [Lima](https://lima-vm.io) (`brew install lima`).

```bash
make build      # bin/tiffin (uses the committed dashboard and SDK builds)
make test       # Go tests with the race detector, Bun tests and the site tests
make lint       # gofmt, go vet, staticcheck
```

[CONTRIBUTING.md](CONTRIBUTING.md) has the rest: the repository layout, a dev box, the
module contract and how to send a change.

## Contributing and security

Issues and pull requests are welcome, including ones written with a coding agent, as long as
the tests pass. Start with [CONTRIBUTING.md](CONTRIBUTING.md). Please report security
problems privately, as [SECURITY.md](SECURITY.md) describes, not in a public issue.

## License

The Tiffin platform (the `tiffin` binary, the box, the dashboard and the auth engine) is
free software under the [GNU Affero General Public License v3.0 only](LICENSE)
(`AGPL-3.0-only`). If you run a changed copy as a service for others, offer them its source.

What ends up inside your apps is [Apache-2.0](packages/sdk/LICENSE), so your apps stay
yours under whatever licence you choose:

- the SDK: `packages/sdk` and its embedded copy in `internal/sdkpkg/files/shiptiffin-sdk`
- the Astro integration: `packages/astro`
- the starters, templates and examples: `internal/starters/files`, `templates`, `examples`
- the analytics tracker: `packages/tracker` and `internal/mod/analytics/script.js`
- the build glue the box writes into builds: `nextadapter.js`, `reactrouterserve.js`,
  `workflowinstr.js` and `workflowsetup.mjs` in `internal/mod/runtime`
- the agent files `tiffin init` writes: `internal/cli/scaffold` and `skills/tiffin`

Each of these has its own `LICENSE` file or an `SPDX-License-Identifier` line.
[NOTICE](NOTICE) and [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES) list the third-party
software inside the binary and its licences; `tiffin licenses` prints them.
