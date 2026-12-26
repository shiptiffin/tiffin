// /guides/deploy-tanstack-start-to-a-vps: a TanStack Start (React) app on any Ubuntu server.
// Every framework fact is from docs/guide/apps.md "TanStack Start" and docs/guide/limits.md;
// the vite.config, tiffin.config and health route are the tanstack-start starter's
// (internal/starters/files/tanstack-start). Box commands come from ../box-steps.tsx.
import Link from "next/link";
import { TANSTACK_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { Answer, CtaBand, Faq, PageHead, Terminal } from "../../kit";
import { LogsAndRollbacks, OwnDomain, PlanApplyDeploy, ServerNeeds, ServerSetup, ThreeWays } from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = TANSTACK_GUIDE;
const path = `/guides/${GUIDE.slug}`;

export const metadata = pageMeta({
  title: GUIDE.title,
  description: GUIDE.description,
  path,
  absoluteTitle: true,
  type: "article",
});

const STEPS: [string, string][] = [
  ["before", "Before you start"],
  ["server", "1. Get a box"],
  ["nitro", "2. Build a server with Nitro"],
  ["init", "3. Add Tiffin to your app"],
  ["deploy", "4. Plan, apply and deploy"],
  ["start", "5. How the box runs it"],
  ["postgres", "6. Use the database"],
  ["domain", "7. Use your own domain"],
  ["faq", "Questions about deploying TanStack Start"],
];

const VITE = `// vite.config.ts
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
import viteReact from "@vitejs/plugin-react";
import { nitro } from "nitro/vite";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [tanstackStart(), nitro({ preset: "bun" }), viteReact()],
});`;

const CONFIG = `import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "start-notes",
  apps: {
    web: { framework: "bun", healthcheck: "/healthz" },
  },
});`;

const HEALTH = `// src/routes/healthz.ts
import { createFileRoute } from "@tanstack/react-router";

export const Route = createFileRoute("/healthz")({
  server: {
    handlers: {
      GET: () => new Response("ok", { headers: { "Cache-Control": "no-store" } }),
    },
  },
});`;

const DB = `// src/lib/db.server.ts
import postgres from "postgres";

const g = globalThis as { __sql?: postgres.Sql };
export const sql = (g.__sql ??= postgres(process.env.DATABASE_URL ?? "", { prepare: false, max: 5, idle_timeout: 20 }));`;

const FAQ = [
  {
    q: "Do I need Nitro?",
    a: (
      <p>
        Yes, or a <code>start</code> script of your own. Without Nitro and without a <code>start</code> script, the
        build writes no server the box can start, and the deploy warns you. Add <code>nitro</code> and put{" "}
        <code>nitro()</code> after <code>tanstackStart()</code> in <code>vite.config</code>.
      </p>
    ),
  },
  {
    q: "Does it run on Node.js instead of Bun?",
    a: (
      <p>
        Yes. Nitro&rsquo;s output runs on both. Set <code>runtime: &quot;node&quot;</code> on the app and the box
        starts <code>node .output/server/index.mjs</code> from the next deploy.
      </p>
    ),
  },
  {
    q: "Does TanStack Start for Solid work?",
    a: (
      <p>
        Not yet. The box supports TanStack Start for React. The Solid version is planned, and it can run from your own
        Dockerfile until then. See <Link href="/docs/limits#frameworks">what works and what doesn&rsquo;t</Link>.
      </p>
    ),
  },
  {
    q: "Does this work on DigitalOcean, Vultr, OVHcloud or AWS Lightsail?",
    a: (
      <p>
        A box runs on any Ubuntu 26.04 or 24.04 server with a public IPv4 address and ports 80 and 443 open.
        ShipTiffin&rsquo;s own boxes run at Hetzner and OVHcloud. For each provider&rsquo;s console steps, read{" "}
        <Link href="/guides/self-host-nextjs-on-a-vps#providers">creating the server at your provider</Link>.
      </p>
    ),
  },
];

export default function DeployTanstackStart() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Deploy a TanStack Start app to your own VPS"
        crumbs={[
          ["Guides", "/guides"],
          ["Deploy TanStack Start to a VPS", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          TanStack Start on one server you own, at any provider, with HTTPS and a Postgres database. The box starts the
          Nitro server on Bun, serves the hashed client files itself and drains requests on every deploy.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Add Nitro to your <code>vite.config</code>, so <code>vite build</code> writes a server to{" "}
            <code>.output/server/index.mjs</code>. Put Tiffin on an Ubuntu server, or on your Mac with{" "}
            <code>tiffin try</code>. Then run <code>tiffin init</code>, <code>tiffin plan</code>,{" "}
            <code>tiffin apply</code> and <code>tiffin deploy</code>.
          </p>
          <p>
            The box starts that server on Bun behind its HTTPS edge. The app gets its own Postgres 18 database in{" "}
            <code>DATABASE_URL</code>.
          </p>
        </Answer>
      </div>

      <div className="band">
        <div className="wrap guide-layout">
          <aside className="guide-side">
            <Toc items={STEPS} />
            <MoreGuides current={GUIDE.slug} />
          </aside>

          <article className="guide-body">
            <Step id="before" title="Before you start">
              <ul>
                <li>A TanStack Start app for React, built with Vite.</li>
                <li>
                  macOS or Linux for the <code>tiffin</code> CLI. On Windows, use it inside{" "}
                  <a href="https://learn.microsoft.com/windows/wsl/install">WSL</a>.
                </li>
                <li>A Mac to try it for free, or a server that meets the list below.</li>
              </ul>
              <ServerNeeds />
            </Step>

            <Step id="server" title="1. Get a box">
              <p>
                A <strong>box</strong> is one Linux server with Tiffin and every service on it. Pick one of three ways.
              </p>
              <ThreeWays />
              <ServerSetup />
            </Step>

            <Step id="nitro" title="2. Build a server with Nitro">
              <p>
                TanStack Start needs a server build the box can start. Nitro writes one to{" "}
                <code>.output/server/index.mjs</code> and the client files to <code>.output/public</code>. Install{" "}
                <code>nitro</code> and add its Vite plugin after <code>tanstackStart()</code>:
              </p>
              <Code title="vite.config.ts">{VITE}</Code>
              <p>
                The starter pins the <code>bun</code> preset, so the build is the same wherever it runs. Nitro picks a
                preset by the runtime otherwise. The box works with Nitro 3 through <code>nitro/vite</code> and with
                Nitro 2 through <code>nitropack</code>.
              </p>
            </Step>

            <Step id="init" title="3. Add Tiffin to your app">
              <Terminal title="In your app's folder" lines={["$ tiffin init"]} />
              <p>
                <code>tiffin init</code> writes <code>tiffin.config.ts</code> and names the project after the folder. A
                TanStack Start app is a <code>bun</code> app in the config, and the box recognises the framework inside
                it. This is the starter&rsquo;s config:
              </p>
              <Code title="tiffin.config.ts">{CONFIG}</Code>
              <p>
                Give the health check a route that does not touch the database, so a slow query never takes the app out
                of rotation:
              </p>
              <Code title="src/routes/healthz.ts">{HEALTH}</Code>
              <p>
                No app yet? In the dashboard, <strong>New project</strong> has a TanStack Start starter. A loader reads
                notes from Postgres, a server function adds them, stats stream in and <code>/about</code> is
                prerendered.
              </p>
            </Step>

            <Step id="deploy" title="4. Plan, apply and deploy">
              <PlanApplyDeploy project="start-notes" />
              <p>
                After the health check, the box asks the new version for <code>/</code> and for a page that does not
                exist. A 5xx on either stops the deploy before it takes traffic.
              </p>
              <LogsAndRollbacks app="web" />
            </Step>

            <Step id="start" title="5. How the box runs it">
              <ul>
                <li>
                  It starts <code>exec bun .output/server/index.mjs</code>. A <code>start</code> script that only
                  starts that file is replaced by the same command, run with <code>exec</code> so the server gets{" "}
                  <code>SIGTERM</code>. Any other <code>start</code> script runs as written.
                </li>
                <li>
                  It sets <code>SERVER_SHUTDOWN_TIMEOUT=25</code> for Nitro 3, whose default is 5 seconds, and{" "}
                  <code>NITRO_SHUTDOWN_TIMEOUT=25000</code> for Nitro 2. Requests in flight finish before a deploy
                  replaces the server.
                </li>
                <li>
                  It sets <code>PORT</code> for each instance and <code>HOST=0.0.0.0</code>.
                </li>
                <li>
                  It serves <code>/assets/</code> itself, and browsers keep those files for a year. It also serves
                  prerendered pages without waking the app.
                </li>
              </ul>
            </Step>

            <Step id="postgres" title="6. Use the database">
              <p>
                Every project has its own Postgres 18 database. The app gets <code>DATABASE_URL</code>, which goes
                through the box&rsquo;s connection pooler, and <code>DIRECT_DATABASE_URL</code>, which goes straight to
                Postgres. Connect once per process with <a href="https://github.com/porsager/postgres">postgres.js</a>,
                in a file only the server imports:
              </p>
              <Code title="src/lib/db.server.ts">{DB}</Code>
              <p>
                Keep <code>prepare: false</code> on <code>DATABASE_URL</code>. The pooler runs in transaction mode,
                where postgres.js&rsquo;s prepared statements can misbehave. Run migrations from a{" "}
                <code>release</code> command, which runs once per deploy before the new version takes traffic. See{" "}
                <Link href="/docs/data">Postgres, KV and backups</Link>.
              </p>
            </Step>

            <Step id="domain" title="7. Use your own domain">
              <OwnDomain project="start-notes" app="web" />
            </Step>

            <Step id="faq" title="Questions about deploying TanStack Start">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your TanStack Start app, on your own server">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the server, or free to run yourself.
      </CtaBand>
    </>
  );
}
