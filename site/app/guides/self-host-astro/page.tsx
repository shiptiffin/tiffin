// /guides/self-host-astro: an Astro site on any Ubuntu server, static or with a server.
// Every Astro fact is from docs/guide/apps.md "Astro" and "The @shiptiffin/astro
// integration", plus the static-site paragraphs at the top of apps.md and "Letting apps
// sleep". Box commands come from ../box-steps.tsx.
import Link from "next/link";
import { ASTRO_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { Answer, CtaBand, FactTable, Faq, PageHead, Terminal } from "../../kit";
import { OwnDomain, PlanApplyDeploy, ServerNeeds, ServerSetup, ThreeWays } from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = ASTRO_GUIDE;
const path = `/guides/${GUIDE.slug}`;

export const metadata = pageMeta({
  title: GUIDE.title,
  description: GUIDE.description,
  path,
  absoluteTitle: true,
  type: "article",
});

const STEPS: [string, string][] = [
  ["modes", "Static or server"],
  ["before", "Before you start"],
  ["server", "1. Get a box"],
  ["init", "2. Add Tiffin to your site"],
  ["deploy", "3. Plan, apply and deploy"],
  ["ssr", "4. Add server rendering"],
  ["integration", "5. The @shiptiffin/astro integration"],
  ["domain", "6. Use your own domain"],
  ["faq", "Questions about self-hosting Astro"],
];

const CONFIG = `import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "my-site",
  apps: {
    site: { framework: "astro" },
  },
});`;

const ASTRO_CONFIG = `// astro.config.mjs
import { defineConfig } from "astro/config";
import tiffin from "@shiptiffin/astro";

export default defineConfig({ integrations: [tiffin()] });`;

const ALLOWED = `// astro.config.mjs, without the integration
security: {
  allowedDomains: (process.env.TIFFIN_HOSTS ?? "").split(",").filter(Boolean)
    .map((hostname) => ({ hostname, protocol: "https" })),
},`;

const HEALTH = `apps: {
  site: { framework: "astro", healthcheck: "/_health" },
},`;

const FAQ = [
  {
    q: "Do I need the Node adapter for a static Astro site?",
    a: (
      <p>
        No. Without a server adapter Astro writes files to <code>dist/</code>, and the box&rsquo;s edge serves them
        with no container. Add <code>@astrojs/node</code> only when a page sets <code>prerender = false</code> or you
        use server islands, Actions or sessions.
      </p>
    ),
  },
  {
    q: "Can the Astro server run on Bun?",
    a: (
      <p>
        Yes, with <code>runtime: &quot;bun&quot;</code> on the app. The default is Node.js, because it is the only
        runtime the <code>@astrojs/node</code> adapter lists as supported.
      </p>
    ),
  },
  {
    q: "My site uses the Vercel, Netlify or Cloudflare adapter. Does it deploy?",
    a: (
      <p>
        Not as it is. The build stops and says to use <code>@astrojs/node</code>. Swap the adapter, or remove it and
        build the site static.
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

export default function SelfHostAstro() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Self-host an Astro site on your own VPS"
        crumbs={[
          ["Guides", "/guides"],
          ["Self-host Astro", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          Astro on one server you own, at any provider. A static build is served straight from disk. A site with server
          rendering gets a Node.js server behind the same HTTPS edge, and the edge still serves every prerendered page.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Put Tiffin on an Ubuntu server, or on your Mac with <code>tiffin try</code>. In your Astro folder run{" "}
            <code>tiffin init</code>, <code>tiffin plan</code>, <code>tiffin apply</code> and <code>tiffin deploy</code>.
          </p>
          <p>
            A static Astro build is served by the box&rsquo;s edge with no container. With <code>@astrojs/node</code>{" "}
            in standalone mode, the box starts <code>dist/server/entry.mjs</code> on Node.js and sends it only the
            pages that are not prerendered.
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
            <Step id="modes" title="Static or server">
              <p>The adapter in your Astro config decides how the box runs the site.</p>
              <FactTable
                caption="How a Tiffin box runs an Astro site, by adapter"
                head={["Your site", "What the box does"]}
                rows={[
                  ["No server adapter", "Builds to files and serves them from the edge. No container runs."],
                  [
                    <>
                      <code>@astrojs/node</code>, standalone
                    </>,
                    <>
                      Starts <code>dist/server/entry.mjs</code> on Node.js. The edge serves prerendered pages and{" "}
                      <code>/_astro/</code>.
                    </>,
                  ],
                  ["The Vercel, Netlify or Cloudflare adapter", "Stops the build and says to use @astrojs/node."],
                ]}
                note={
                  <>
                    From <Link href="/docs/apps#astro">Astro</Link> in the docs.
                  </>
                }
              />
            </Step>

            <Step id="before" title="Before you start">
              <ul>
                <li>
                  An Astro site with a <code>build</code> script that runs <code>astro build</code>.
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

            <Step id="init" title="2. Add Tiffin to your site">
              <Terminal title="In your Astro folder" lines={["$ tiffin init", "# or: tiffin init --framework astro"]} />
              <p>
                <code>tiffin init</code> writes <code>tiffin.config.ts</code> and names the project after the folder:
              </p>
              <Code title="tiffin.config.ts">{CONFIG}</Code>
              <p>
                <code>framework: &quot;astro&quot;</code> covers both modes. The box reads the adapter and{" "}
                <code>outDir</code> from <code>astro.config</code> as written. A value computed in code, such as an
                adapter picked by an env var, is not seen.
              </p>
            </Step>

            <Step id="deploy" title="3. Plan, apply and deploy">
              <PlanApplyDeploy project="my-site" />
              <p>For a static site the edge then does the serving:</p>
              <ul>
                <li>
                  It answers <code>/about</code> from <code>about.html</code>, a folder from its{" "}
                  <code>index.html</code>, and a missing path with your <code>404.html</code> and status 404.
                </li>
                <li>
                  It compresses text files once at deploy, with zstd and gzip at their highest levels, and sends those
                  copies.
                </li>
                <li>
                  Browsers keep the hashed files under <code>/_astro/</code> for a year. Pages are revalidated on every
                  visit.
                </li>
                <li>
                  It keeps the previous release&rsquo;s hashed files for a day, so a tab opened before the deploy still
                  loads its scripts.
                </li>
              </ul>
            </Step>

            <Step id="ssr" title="4. Add server rendering">
              <Terminal title="Add the Node adapter" lines={["$ npx astro add node", "$ tiffin deploy"]} />
              <p>
                Use the adapter&rsquo;s standalone mode. The app then builds on Node.js and the box starts it with{" "}
                <code>exec node ./dist/server/entry.mjs</code>.
              </p>
              <ul>
                <li>
                  The box sets <code>HOST=0.0.0.0</code> and <code>PORT</code>. The adapter listens on{" "}
                  <code>localhost</code> otherwise, which the box cannot reach.
                </li>
                <li>
                  The edge serves <code>/_astro/</code> and the pages the build prerendered. Only pages with{" "}
                  <code>prerender = false</code> and endpoints reach the server.
                </li>
                <li>
                  The box makes <code>ASTRO_KEY</code> once per app and keeps it. Astro encrypts server islands&rsquo;
                  props with it, so a page from one release can still load the islands of the next.
                </li>
                <li>
                  After the health check, the box asks the new version for <code>/</code> and for a page that does not
                  exist. A 5xx on either stops the deploy before it takes traffic.
                </li>
              </ul>
              <p>
                Astro trusts the edge&rsquo;s <code>X-Forwarded-Host</code> and <code>X-Forwarded-Proto</code> only for
                hosts it allows. Without them <code>Astro.url</code> is <code>http://</code> and its origin check can
                refuse form posts. The box gives the build the app&rsquo;s hosts in <code>TIFFIN_HOSTS</code>:
              </p>
              <Code title="astro.config.mjs">{ALLOWED}</Code>
            </Step>

            <Step id="integration" title="5. The @shiptiffin/astro integration">
              <p>One line in the Astro config sets up the server side for you.</p>
              <Terminal
                title="Install it"
                lines={["$ npm i @shiptiffin/astro @astrojs/node @shiptiffin/sdk"]}
              />
              <Code title="astro.config.mjs">{ASTRO_CONFIG}</Code>
              <p>At build it turns these on and leaves alone anything your config already sets:</p>
              <ul>
                <li>
                  <strong>The adapter.</strong> It adds <code>@astrojs/node</code> when a page has{" "}
                  <code>prerender = false</code>, <code>output</code> is <code>&quot;server&quot;</code>, or the site
                  uses server islands or Actions. A fully prerendered site stays static.
                </li>
                <li>
                  <strong>Proxy trust and <code>site</code>.</strong> The app&rsquo;s hosts go in{" "}
                  <code>security.allowedDomains</code>, and <code>site</code> comes from <code>TIFFIN_URL</code> when
                  unset.
                </li>
                <li>
                  <strong>Sessions on Valkey.</strong> The adapter&rsquo;s default keeps sessions in files on the
                  container&rsquo;s disk, where a deploy loses them. The integration keeps them in the project&rsquo;s
                  Valkey, shared by every instance.
                </li>
                <li>
                  <strong>A health route.</strong> <code>/_health</code> answers 200 from the Astro server.
                </li>
                <li>
                  <strong>Graceful shutdown.</strong> On <code>SIGTERM</code>, requests in flight get up to 25 seconds
                  to finish.
                </li>
              </ul>
              <p>The box does not use the health route on its own. Name it in the app&rsquo;s config:</p>
              <Code title="tiffin.config.ts">{HEALTH}</Code>
            </Step>

            <Step id="domain" title="6. Use your own domain">
              <OwnDomain project="my-site" app="site" />
              <p>
                A site with a server reads its hosts at build time. Deploy again after you add a domain, so the new
                host is in <code>security.allowedDomains</code>.
              </p>
            </Step>

            <Step id="faq" title="Questions about self-hosting Astro">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your Astro site, on your own server">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the server, or free to run yourself.
      </CtaBand>
    </>
  );
}
