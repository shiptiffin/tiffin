// /guides/deploy-nuxt-to-a-vps: a Nuxt app on any Ubuntu server. Every Nuxt fact, the
// Bun and Node.js measurements included, is from docs/guide/apps.md "Nuxt" and
// docs/guide/limits.md; the config and db.ts are the nuxt starter's
// (internal/starters/files/nuxt). Box commands come from ../box-steps.tsx.
import Link from "next/link";
import { NUXT_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { Answer, CtaBand, FactTable, Faq, PageHead, Terminal } from "../../kit";
import { LogsAndRollbacks, OwnDomain, PlanApplyDeploy, ServerNeeds, ServerSetup, ThreeWays } from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = NUXT_GUIDE;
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
  ["init", "2. Add Tiffin to your app"],
  ["deploy", "3. Plan, apply and deploy"],
  ["start", "4. How the box runs Nuxt"],
  ["runtime", "5. Bun or Node.js"],
  ["postgres", "6. Use the database"],
  ["domain", "7. Use your own domain"],
  ["limits", "What does not work yet"],
  ["faq", "Questions about deploying Nuxt"],
];

const CONFIG = `import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "nuxt-notes",
  apps: {
    web: { framework: "bun", healthcheck: "/healthz" },
  },
});`;

const HEALTH = `// server/routes/healthz.get.ts
export default defineEventHandler(() => "ok");`;

const DB = `// server/utils/db.ts
import postgres from "postgres";

const g = globalThis as { __sql?: postgres.Sql };
export const sql = (g.__sql ??= postgres(process.env.DATABASE_URL ?? "", { prepare: false, max: 5, idle_timeout: 20 }));`;

const NODE = `apps: {
  web: { framework: "bun", runtime: "node", healthcheck: "/healthz" },
},`;

const FAQ = [
  {
    q: "Do I set a Nitro preset?",
    a: (
      <p>
        No. The box sets <code>NITRO_PRESET=node-server</code> at build. A <code>nitro.preset</code> in{" "}
        <code>nuxt.config</code> wins if you set one. Avoid Nitro 2&rsquo;s <code>bun</code> preset, because it buffers
        request bodies and has no graceful shutdown.
      </p>
    ),
  },
  {
    q: "Can I deploy a static Nuxt site?",
    a: (
      <p>
        Yes. A build that runs <code>nuxt generate</code> makes a static site in <code>.output/public</code>, and the
        box&rsquo;s edge serves it with no container. With <code>ssr: false</code>, paths without a file serve{" "}
        <code>200.html</code>.
      </p>
    ),
  },
  {
    q: "Does Nuxt 3 work?",
    a: <p>Yes. The box runs Nuxt 4 and Nuxt 3 the same way.</p>,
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

export default function DeployNuxt() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Deploy a Nuxt app to your own VPS"
        crumbs={[
          ["Guides", "/guides"],
          ["Deploy Nuxt to a VPS", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          Nuxt on one server you own, at any provider, with HTTPS and a Postgres database. The box picks the Nitro
          preset, starts the server and drains it on every deploy. You write no Dockerfile, PM2 config or nginx file.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Put Tiffin on an Ubuntu server, or on your Mac with <code>tiffin try</code>. In your Nuxt folder run{" "}
            <code>tiffin init</code>, <code>tiffin plan</code>, <code>tiffin apply</code> and <code>tiffin deploy</code>.
          </p>
          <p>
            The box builds Nuxt with Nitro&rsquo;s <code>node-server</code> preset and starts{" "}
            <code>.output/server/index.mjs</code> on Bun. On our own box the Nuxt starter served 1,030 requests a
            second on Bun and 610 on Node.js 24.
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
                <li>
                  A Nuxt 4 or Nuxt 3 app with a <code>build</code> script that runs <code>nuxt build</code>.
                </li>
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

            <Step id="init" title="2. Add Tiffin to your app">
              <Terminal title="In your Nuxt folder" lines={["$ tiffin init"]} />
              <p>
                <code>tiffin init</code> writes <code>tiffin.config.ts</code> and names the project after the folder. A
                Nuxt app is a <code>bun</code> app in the config, and the box recognises Nuxt inside it. This is the
                Nuxt starter&rsquo;s config:
              </p>
              <Code title="tiffin.config.ts">{CONFIG}</Code>
              <p>The health check needs a route that answers with a 2xx status:</p>
              <Code title="server/routes/healthz.get.ts">{HEALTH}</Code>
              <p>
                No app yet? In the dashboard, <strong>New project</strong> has a Nuxt starter. It is Nuxt 4 on Bun with
                a page and server routes on Postgres, a form that works without JavaScript and a prerendered{" "}
                <code>/about</code>.
              </p>
            </Step>

            <Step id="deploy" title="3. Plan, apply and deploy">
              <PlanApplyDeploy project="nuxt-notes" />
              <p>
                After the health check, the box asks the new version for <code>/</code> and for a page that does not
                exist. A 5xx on either stops the deploy before it takes traffic. A build of the starter takes about 80
                seconds, and a rollback takes under 3.
              </p>
              <LogsAndRollbacks app="web" />
            </Step>

            <Step id="start" title="4. How the box runs Nuxt">
              <ul>
                <li>
                  It builds with <code>NITRO_PRESET=node-server</code> and starts{" "}
                  <code>exec bun .output/server/index.mjs</code>. A <code>start</code> script that only starts that
                  file, or runs <code>nuxt start</code>, is replaced by the same command.
                </li>
                <li>
                  It makes <code>NUXT_APP_SECRET</code> once per app and keeps it the same in every build, instance and
                  preview. Set it yourself to use your own.
                </li>
                <li>
                  It sets <code>NITRO_SHUTDOWN_TIMEOUT=25000</code>, so requests in flight finish before a deploy
                  replaces the server.
                </li>
                <li>
                  It serves <code>/_nuxt/</code> and <code>/_fonts/</code> itself, and browsers keep those files for a
                  year. <code>/_nuxt/builds/latest.json</code> is revalidated, because the app polls it for new
                  versions.
                </li>
              </ul>
            </Step>

            <Step id="runtime" title="5. Bun or Node.js">
              <p>
                Nuxt runs on Bun unless you say otherwise. We measured both on our own box with the Nuxt starter. Its
                home page renders on the server and fetches an API route that runs two Postgres queries. The test used
                32 connections for three 30-second rounds, back to back.
              </p>
              <FactTable
                caption="The Nuxt starter on Bun and on Node.js, measured on a ShipTiffin box"
                head={["", "Bun 1.4.2", "Node.js 24"]}
                rows={[
                  ["Requests a second", "1,030", "610"],
                  ["95th percentile response", "46 ms", "82 ms"],
                  ["Memory, idle", "63 MB", "83 MB"],
                  ["Memory after each round", "141, 140, 142 MB", "187, 186, 187 MB"],
                  ["Cold start", "0.75 s", "0.98 s"],
                ]}
                note={
                  <>
                    From <Link href="/docs/apps#nuxt">Nuxt</Link> in the docs. One app on one server, so read it as a
                    comparison of the two runtimes, not a promise for your app.
                  </>
                }
              />
              <p>
                Some things need Node.js, such as native modules built for it and libraries that lean on Node
                internals. Set the runtime on the app, and it builds and runs on Node.js from the next deploy:
              </p>
              <Code title="tiffin.config.ts">{NODE}</Code>
            </Step>

            <Step id="postgres" title="6. Use the database">
              <p>
                Every project has its own Postgres 18 database. The app gets <code>DATABASE_URL</code>, which goes
                through the box&rsquo;s connection pooler, and <code>DIRECT_DATABASE_URL</code>, which goes straight to
                Postgres. Connect once per process with <a href="https://github.com/porsager/postgres">postgres.js</a>:
              </p>
              <Code title="server/utils/db.ts">{DB}</Code>
              <p>
                Keep <code>prepare: false</code> on <code>DATABASE_URL</code>. The pooler runs in transaction mode,
                where postgres.js&rsquo;s prepared statements can misbehave. Run migrations from a{" "}
                <code>release</code> command, which runs once per deploy before the new version takes traffic. See{" "}
                <Link href="/docs/data">Postgres, KV and backups</Link>.
              </p>
            </Step>

            <Step id="domain" title="7. Use your own domain">
              <OwnDomain project="nuxt-notes" app="web" />
            </Step>

            <Step id="limits" title="What does not work yet">
              <ul>
                <li>
                  <code>routeRules</code> with <code>swr</code> or <code>cache</code> keep their pages in each
                  instance&rsquo;s memory. Instances do not share them, and a deploy loses them.
                </li>
                <li>
                  <code>isr</code> does nothing on the <code>node-server</code> preset. The box has no edge cache yet.
                </li>
                <li>
                  The box reads <code>ssr: false</code> and the preset from <code>nuxt.config</code> as written. A value
                  computed in code is not seen.
                </li>
              </ul>
              <p>
                The full list is in <Link href="/docs/limits#frameworks">what works and what doesn&rsquo;t</Link>.
              </p>
            </Step>

            <Step id="faq" title="Questions about deploying Nuxt">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your Nuxt app, on your own server">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the server, or free to run yourself.
      </CtaBand>
    </>
  );
}
