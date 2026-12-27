// /guides/deploy-nextjs-to-digitalocean: Next.js on a DigitalOcean Droplet. Box and Next.js
// facts are from docs/guide (managed.md "A server you already have", local.md,
// quickstart.md, apps.md "Next.js", data.md). The Droplet steps, labels and prices were read
// from DigitalOcean's public docs and price page on PROVIDERS_READ (../box-steps.tsx):
// re-read the linked page before changing a label or a price, and move the date.
// ShipTiffin has not run a box at DigitalOcean itself; the page says so.
import Link from "next/link";
import { NEXT_DO_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { Answer, CtaBand, FactTable, Faq, PageHead, Terminal } from "../../kit";
import {
  LogsAndRollbacks,
  MoveFromMac,
  OwnDomain,
  PlanApplyDeploy,
  PROVIDERS_READ,
  ServerNeeds,
  ServerSetup,
  TestedNote,
  ThreeWays,
} from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = NEXT_DO_GUIDE;
const path = `/guides/${GUIDE.slug}`;

export const metadata = pageMeta({
  title: GUIDE.title,
  description: GUIDE.description,
  path,
  absoluteTitle: true,
  type: "article",
});

const STEPS: [string, string][] = [
  ["needs", "What you need"],
  ["droplet", "1. Create the Droplet"],
  ["server", "2. Put Tiffin on it"],
  ["init", "3. Add Tiffin to your app"],
  ["deploy", "4. Plan, apply and deploy"],
  ["postgres", "5. Use the database"],
  ["domain", "6. Use your own domain"],
  ["cost", "What it costs"],
  ["mac", "Start on your Mac, move later"],
  ["faq", "Questions about Next.js on DigitalOcean"],
];

const DO_PRICE = "https://www.digitalocean.com/pricing/droplets";
const DO_CREATE = "https://docs.digitalocean.com/products/droplets/how-to/create/";
const DO_FIREWALL = "https://docs.digitalocean.com/products/networking/firewalls/how-to/configure-rules/";
const DO_RESIZE = "https://docs.digitalocean.com/products/droplets/how-to/resize/";

const CONFIG = `import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "hello",
  apps: {
    web: { framework: "next" },
  },
  services: {
    postgres: {},
  },
});`;

const DB = `// db.ts
import postgres from "postgres";

const g = globalThis as { __sql?: postgres.Sql };
export const sql = (g.__sql ??= postgres(process.env.DATABASE_URL!, { prepare: false, max: 5, idle_timeout: 20 }));`;

const FAQ = [
  {
    q: "Droplet or App Platform?",
    a: (
      <p>
        App Platform builds and runs the app for you and bills each app and each database. A Droplet is one server at a
        flat monthly price, and with Tiffin on it that server holds many apps, each with its own Postgres database,
        files and sign-in. This guide is the Droplet path.
      </p>
    ),
  },
  {
    q: "Do I need a DigitalOcean Managed Database?",
    a: (
      <p>
        No. Every project on the box has its own Postgres 18 database on the Droplet, backed up every 6 hours, with
        restore to any second of the last 7 days.
      </p>
    ),
  },
  {
    q: "Do I need Docker, nginx or PM2 on the Droplet?",
    a: (
      <p>
        No. The box builds the app, runs <code>next start</code> on Bun, ends HTTPS at its own edge and restarts the
        app if it stops. Start from a plain Ubuntu image, not a Marketplace image.
      </p>
    ),
  },
  {
    q: "Which Droplet size should I pick?",
    a: (
      <p>
        4 GiB of memory is what we test boxes on, so start with the Basic 4 GiB plan. To move up later, power the
        Droplet off and resize it. DigitalOcean lets a Droplet go to a plan with the same or a larger disk. See{" "}
        <a href={DO_RESIZE}>DigitalOcean&rsquo;s resize guide</a>.
      </p>
    ),
  },
  {
    q: "Does this work at other providers?",
    a: (
      <p>
        Yes. The steps after the server exists are the same on any Ubuntu server. See{" "}
        <Link href="/guides/self-host-nextjs-on-a-vps#providers">self-host Next.js on any VPS</Link> for OVHcloud,
        Vultr, Akamai, AWS Lightsail and Scaleway, or{" "}
        <Link href="/guides/deploy-nextjs-to-hetzner">deploy Next.js to Hetzner</Link>.
      </p>
    ),
  },
];

export default function DeployNextToDigitalOcean() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Deploy Next.js to a DigitalOcean Droplet"
        crumbs={[
          ["Guides", "/guides"],
          ["Next.js on DigitalOcean", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          A Next.js app with its own Postgres database and HTTPS on one Droplet. You create the Droplet, one command
          puts Tiffin on it, and four more ship the app. No Docker, nginx or PM2 to set up.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Create a Droplet with Ubuntu 26.04 and your SSH key. Put Tiffin on it with one command:{" "}
            <code>tiffin go-live root@IP</code> for a managed box at $19 a month, or{" "}
            <code>tiffin up --provider ssh --host root@IP</code> to run it yourself for free. Then, in your Next.js
            folder, run <code>tiffin init</code>, <code>tiffin plan</code>, <code>tiffin apply</code> and{" "}
            <code>tiffin deploy</code>.
          </p>
          <p>
            The app is live over HTTPS with a Postgres database beside it. A Basic Droplet with 4 GiB of memory was $24
            a month on {PROVIDERS_READ}.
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
            <Step id="needs" title="What you need">
              <ul>
                <li>
                  <strong>A DigitalOcean account</strong> and an SSH key on your computer.
                </li>
                <li>
                  <strong>macOS or Linux</strong> for the <code>tiffin</code> CLI. On Windows, use it inside{" "}
                  <a href="https://learn.microsoft.com/windows/wsl/install">WSL</a>.
                </li>
                <li>
                  <strong>A Next.js app</strong>, or let step 3 make one.
                </li>
              </ul>
              <p>The Droplet itself has to meet what any Tiffin server needs:</p>
              <ServerNeeds />
              <TestedNote
                provider="DigitalOcean"
                sources={
                  <>
                    <a href={DO_CREATE}>DigitalOcean&rsquo;s guide to creating a Droplet</a> and its{" "}
                    <a href={DO_PRICE}>Droplet price page</a>
                  </>
                }
              />
            </Step>

            <Step id="droplet" title="1. Create the Droplet">
              <p>
                Open the <strong>Create Droplet</strong> page in the DigitalOcean control panel and work down its
                sections:
              </p>
              <ol>
                <li>
                  <strong>Choose a datacenter region.</strong> Pick the one nearest your visitors.
                </li>
                <li>
                  <strong>Choose an image.</strong> On the OS tab, pick Ubuntu 26.04 (LTS) x64. Ubuntu 24.04 (LTS) x64
                  also works.
                </li>
                <li>
                  <strong>Choose a Droplet Plan.</strong> Pick a Basic plan with 4 GiB of memory or more.
                </li>
                <li>
                  <strong>Authentication.</strong> Choose <strong>SSH Keys</strong> and select your key, or use{" "}
                  <strong>Add SSH Key</strong> to paste your public key. Tiffin turns off password login, so start with
                  a key.
                </li>
                <li>
                  <strong>Finalize Details.</strong> One Droplet, any hostname.
                </li>
                <li>
                  Select <strong>Create Droplet</strong>, then copy its public IPv4 address. The address comes with the
                  Droplet at no extra charge.
                </li>
              </ol>
              <p>
                A Cloud Firewall is optional, because Tiffin sets up the server&rsquo;s own firewall. If you attach
                one, open <strong>Networking</strong>, then the <strong>Firewalls</strong> tab, and under{" "}
                <strong>Rules</strong> use <strong>Add inbound rule</strong> with the types SSH, HTTP and HTTPS. Without
                HTTP and HTTPS the box cannot get certificates or serve the app. The labels are from{" "}
                <a href={DO_FIREWALL}>DigitalOcean&rsquo;s firewall rules guide</a>.
              </p>
              <Terminal
                title="Check you can log in"
                lines={["$ ssh root@YOUR_DROPLET_IP", "# accept the fingerprint, then type exit"]}
              />
            </Step>

            <Step id="server" title="2. Put Tiffin on it">
              <p>
                A <strong>box</strong> is one Linux server with Tiffin and every service on it. DigitalOcean logs you
                in as <code>root</code>, so the commands work as written. Pick one of three ways.
              </p>
              <ThreeWays host="root@YOUR_DROPLET_IP" />
              <ServerSetup />
            </Step>

            <Step id="init" title="3. Add Tiffin to your app">
              <Terminal
                title="Make a Next.js app and add Tiffin"
                lines={["$ npx create-next-app@latest hello --yes", "$ cd hello", "$ tiffin init"]}
              />
              <p>
                Skip the first two lines if you have an app. <code>tiffin init</code> writes{" "}
                <code>tiffin.config.ts</code> and names the project after the folder:
              </p>
              <Code title="tiffin.config.ts">{CONFIG}</Code>
              <p>
                It also adds the SDK your app uses, <code>@shiptiffin/sdk</code>, as a file in <code>vendor/</code>.
                Commit <code>vendor/</code> and run <code>npm install</code> or <code>bun install</code>.
              </p>
            </Step>

            <Step id="deploy" title="4. Plan, apply and deploy">
              <PlanApplyDeploy project="hello" />
              <p>
                Next.js runs as a long-lived server, <code>next start</code> on Bun. With Next.js 16.2 or later the box
                adds its adapter to the build, so every instance shares one cache and the edge serves the files under{" "}
                <code>/_next/static</code>. An app that needs Node.js sets <code>runtime: &quot;node&quot;</code>.
              </p>
              <LogsAndRollbacks app="web" />
            </Step>

            <Step id="postgres" title="5. Use the database">
              <p>
                Every project has its own Postgres 18 database on the Droplet. The app gets <code>DATABASE_URL</code>,
                which goes through the box&rsquo;s connection pooler, and <code>DIRECT_DATABASE_URL</code>, which goes
                straight to Postgres. Connect once per process with{" "}
                <a href="https://github.com/porsager/postgres">postgres.js</a>:
              </p>
              <Code title="db.ts">{DB}</Code>
              <p>
                Keep <code>prepare: false</code> on <code>DATABASE_URL</code>. Postgres listens only inside the box.
                Migrations, sign-in and deploys from GitHub are in{" "}
                <Link href="/guides/deploy-nextjs-to-hetzner#postgres">the longer Next.js guide</Link>, and they work
                the same on a Droplet.
              </p>
            </Step>

            <Step id="domain" title="6. Use your own domain">
              <OwnDomain project="hello" app="web" />
            </Step>

            <Step id="cost" title="What it costs">
              <FactTable
                caption={`DigitalOcean Basic Droplets, from its price page on ${PROVIDERS_READ}`}
                head={["Droplet", "vCPUs", "Disk", "Transfer", "Monthly price"]}
                rows={[
                  ["Basic, 4 GiB", "2", "80 GiB", "4,000 GiB", "$24"],
                  ["Basic, 8 GiB", "4", "160 GiB", "5,000 GiB", "$48"],
                ]}
                note={
                  <>
                    Source: <a href={DO_PRICE}>digitalocean.com/pricing/droplets</a>, read on {PROVIDERS_READ}.
                    DigitalOcean bills the Droplet. Prices can change, so check the page.
                  </>
                }
              />
              <p>
                Tiffin adds nothing if you run the box yourself. A managed box is $19 a month on top of the Droplet, for
                the whole box and every app on it. For what fits on one server, read{" "}
                <Link href="/guides/how-many-apps-on-an-8gb-vps">how many apps fit on an 8 GB VPS</Link>.
              </p>
            </Step>

            <Step id="mac" title="Start on your Mac, move later">
              <p>
                You can do steps 3 to 5 on the free Mac box first and create the Droplet when the app is ready. Make the
                box on the Droplet with <code>tiffin go-live</code> or <code>tiffin up</code>, then move the project:
              </p>
              <MoveFromMac project="hello" />
            </Step>

            <Step id="faq" title="Questions about Next.js on DigitalOcean">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your Next.js app on a Droplet you own">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the Droplet, or free to run yourself.
        Coming from Vercel? Read <Link href="/guides/move-from-vercel">moving off Vercel</Link>.
      </CtaBand>
    </>
  );
}
