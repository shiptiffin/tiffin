// /guides/self-host-nextjs-on-a-vps: Next.js on any Ubuntu server, with a section per
// provider. Box and Next.js facts are from docs/guide (managed.md "A server you already
// have", local.md, quickstart.md, apps.md "Next.js", data.md). Provider console wording and
// prices were read from each provider's public docs and price page on PROVIDERS_READ
// (../box-steps.tsx): re-read the linked page before changing a label or a price, and move
// the date. ShipTiffin runs its own boxes at Hetzner and OVHcloud only; the page says so.
import Link from "next/link";
import { NEXT_VPS_GUIDE } from "@/lib/guides";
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
  ThreeWays,
} from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = NEXT_VPS_GUIDE;
const path = `/guides/${GUIDE.slug}`;

export const metadata = pageMeta({
  title: GUIDE.title,
  description: GUIDE.description,
  path,
  absoluteTitle: true,
  type: "article",
});

const STEPS: [string, string][] = [
  ["needs", "What the server needs"],
  ["providers", "1. Create the server at your provider"],
  ["server", "2. Put Tiffin on it"],
  ["init", "3. Add Tiffin to your app"],
  ["deploy", "4. Plan, apply and deploy"],
  ["postgres", "5. Use the database"],
  ["domain", "6. Use your own domain"],
  ["mac", "Start on your Mac, move later"],
  ["faq", "Questions about self-hosting Next.js"],
];

const DO_PRICE = "https://www.digitalocean.com/pricing/droplets";
const OVH_PRICE = "https://www.ovhcloud.com/en/vps/";
const AKAMAI_PRICE = "https://www.akamai.com/cloud/pricing/cpu";
const LIGHTSAIL_PRICE = "https://aws.amazon.com/lightsail/pricing/";
const SCALEWAY_PRICE = "https://www.scaleway.com/en/pricing/virtual-instances/";
const VULTR_PRICE = "https://www.vultr.com/pricing/";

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
    q: "Do I need Docker, nginx or PM2?",
    a: (
      <p>
        No. The box builds the app, runs it as a long-lived server with <code>next start</code> on Bun, ends HTTPS at
        its own edge and restarts the app if it stops. You write no Dockerfile and no <code>next.config</code> changes.
      </p>
    ),
  },
  {
    q: "Which provider should I pick?",
    a: (
      <p>
        The one you already have an account with. The box is the same software everywhere. ShipTiffin runs its own
        boxes at Hetzner and OVHcloud, so those are the two we have first-hand experience with. For Hetzner, ShipTiffin
        can also create the server for you. See{" "}
        <Link href="/guides/deploy-nextjs-to-hetzner">deploy Next.js to Hetzner</Link>.
      </p>
    ),
  },
  {
    q: "How much memory does a Next.js app need?",
    a: (
      <p>
        An instance of a small Next.js app on Bun settles around 270 MB under load, and <code>memoryMB: 512</code>{" "}
        leaves room. Builds need more for a few minutes. We test boxes on 4 GB and up. For what one 8 GB server held,
        read <Link href="/guides/how-many-apps-on-an-8gb-vps">how many apps fit on an 8 GB VPS</Link>.
      </p>
    ),
  },
  {
    q: "Does ShipTiffin get access to my server?",
    a: (
      <p>
        Not on a server you already have. <code>tiffin go-live</code> runs on your computer over your own SSH.
        ShipTiffin holds no login, no setup key and no provider token for that server.
      </p>
    ),
  },
  {
    q: "Can I move to another provider later?",
    a: (
      <p>
        Yes. Make a box on the new server and run <code>tiffin projects move</code>. The project&rsquo;s code,
        database, files, secrets and History go with it. See <Link href="/docs/moving">copying and moving</Link>.
      </p>
    ),
  },
];

export default function SelfHostNextOnVps() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Self-host Next.js on any VPS"
        crumbs={[
          ["Guides", "/guides"],
          ["Self-host Next.js on a VPS", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          A Next.js app with its own Postgres database and HTTPS, on one Ubuntu server at the provider you choose. This
          guide covers DigitalOcean, OVHcloud, Vultr, Akamai, AWS Lightsail and Scaleway. The steps after the server
          exists are the same at all of them.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Create an Ubuntu 26.04 or 24.04 server with a public IPv4 address and ports 80 and 443 open. Put Tiffin on
            it with one command: <code>tiffin go-live</code> for a managed box at $19 a month, or{" "}
            <code>tiffin up --provider ssh</code> to run it yourself for free. Then, in your Next.js folder, run{" "}
            <code>tiffin init</code>, <code>tiffin plan</code>, <code>tiffin apply</code> and <code>tiffin deploy</code>.
          </p>
          <p>
            No server yet? <code>tiffin try</code> runs the same box on your Mac, with no account or card.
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
            <Step id="needs" title="What the server needs">
              <ServerNeeds />
              <p>
                You also need macOS or Linux for the <code>tiffin</code> CLI. On Windows, use it inside{" "}
                <a href="https://learn.microsoft.com/windows/wsl/install">WSL</a>.
              </p>
            </Step>

            <Step id="providers" title="1. Create the server at your provider">
              <p>
                ShipTiffin&rsquo;s own boxes run at Hetzner and OVHcloud. We have not run a box at the other providers
                here ourselves. Their steps and prices below come from each provider&rsquo;s own docs and price page,
                read on {PROVIDERS_READ}. Check them against the provider&rsquo;s console before you pay.
              </p>
              <FactTable
                caption={`A 4 GB server at six providers, from each provider's price page on ${PROVIDERS_READ}`}
                head={["Provider", "4 GB plan", "Monthly price", "You log in as"]}
                rows={[
                  [
                    "DigitalOcean",
                    "Basic Droplet, 2 vCPUs, 80 GiB disk, 4,000 GiB transfer",
                    <a key="p" href={DO_PRICE}>
                      $24
                    </a>,
                    <code key="u">root</code>,
                  ],
                  [
                    "OVHcloud",
                    "VPS-1, 2 vCores, 40 GB NVMe, unlimited traffic",
                    <a key="p" href={OVH_PRICE}>
                      from $4.54
                    </a>,
                    <code key="u">ubuntu</code>,
                  ],
                  [
                    "Akamai (Linode)",
                    "Linode 4 GB, 2 CPUs, 80 GB disk, 4 TB transfer",
                    <a key="p" href={AKAMAI_PRICE}>
                      $24
                    </a>,
                    <code key="u">root</code>,
                  ],
                  [
                    "AWS Lightsail",
                    "2 vCPUs, 80 GB SSD, 4 TB transfer, with a public IPv4",
                    <a key="p" href={LIGHTSAIL_PRICE}>
                      $24
                    </a>,
                    <code key="u">ubuntu</code>,
                  ],
                  [
                    "Scaleway",
                    "DEV1-M, 3 vCPUs, in Paris",
                    <>
                      <a href={SCALEWAY_PRICE}>about €14.74</a>, plus storage and the IPv4 address
                    </>,
                    <code key="u">root</code>,
                  ],
                  [
                    "Vultr",
                    "Cloud Compute, Shared CPU",
                    <>
                      see <a href={VULTR_PRICE}>Vultr&rsquo;s price page</a>
                    </>,
                    <>
                      <code>root</code>, unless you pick Limited User Login
                    </>,
                  ],
                ]}
                note={
                  <>
                    Prices are each provider&rsquo;s list price on {PROVIDERS_READ}. Tax may come on top. Vultr&rsquo;s price page refused our automated read, so we quote no figure for it. For Hetzner, see{" "}
                    <Link href="/pricing#servers">server sizes and prices</Link>.
                  </>
                }
              />

              <h3>DigitalOcean</h3>
              <p>
                On the <strong>Create Droplet</strong> page, pick a region, then under <strong>Choose an image</strong>{" "}
                pick Ubuntu 26.04 (LTS) x64. Choose the plan, and under <strong>Authentication</strong> choose{" "}
                <strong>SSH Keys</strong>. A Cloud Firewall is optional. If you attach one, add inbound rules for HTTP
                and HTTPS. The full walk-through is in{" "}
                <Link href="/guides/deploy-nextjs-to-digitalocean">deploy Next.js to DigitalOcean</Link>.
              </p>

              <h3>OVHcloud</h3>
              <p>
                Order a VPS with Ubuntu 26.04 or 24.04, which{" "}
                <a href="https://www.ovhcloud.com/en/vps/os/">OVHcloud lists</a> as included. OVHcloud emails a login
                for the user <code>ubuntu</code> with a temporary password, and{" "}
                <a href="https://docs.ovhcloud.com/en/guides/bare-metal-cloud/virtual-private-servers/starting-with-a-vps">
                  its guide
                </a>{" "}
                has you change that password at first login. <code>root</code> is off by default. Add your SSH key with{" "}
                <code>ssh-copy-id ubuntu@YOUR_SERVER_IP</code>, then use <code>ubuntu@YOUR_SERVER_IP</code> in the
                commands below.
              </p>

              <h3>Vultr</h3>
              <p>
                Under <strong>Compute &gt; Instances</strong>, start a new instance, choose <strong>Shared CPU</strong>{" "}
                and <strong>Cloud Compute</strong>, pick an Ubuntu image, add your key under <strong>SSH Keys</strong>{" "}
                in the server settings and select <strong>Deploy</strong>. Vultr gives the instance a public IPv4
                address unless you turn that off. A Firewall Group is optional. If you attach one, add rules for ports
                22, 80 and 443. Steps are from{" "}
                <a href="https://docs.vultr.com/products/compute/instances/cloud-compute/provisioning">
                  Vultr&rsquo;s provisioning guide
                </a>
                .
              </p>

              <h3>Akamai Cloud (Linode)</h3>
              <p>
                Open the <strong>Create</strong> menu and select <strong>Linode</strong>. Pick a region, an Ubuntu
                image and a plan, then <strong>Add an SSH Key</strong> and select <strong>Create Linode</strong>. The
                key goes to the <code>root</code> account. If you add a Cloud Firewall, give it inbound rules for SSH,
                HTTP and HTTPS. Steps are from{" "}
                <a href="https://techdocs.akamai.com/cloud-computing/docs/create-a-compute-instance">
                  Akamai&rsquo;s guide to creating a Compute Instance
                </a>
                .
              </p>

              <h3>AWS Lightsail</h3>
              <p>
                Select <strong>Create instance</strong>, choose the Linux platform, then <strong>OS Only</strong> and
                Ubuntu. Lightsail&rsquo;s docs listed Ubuntu 24 and 22 on {PROVIDERS_READ}, not 26.04. Two defaults need
                changing:
              </p>
              <ul>
                <li>
                  <strong>Open port 443.</strong> A new instance lets in SSH on 22 and HTTP on 80 only. On the
                  instance&rsquo;s <strong>Networking</strong> tab, under <strong>IPv4 Firewall</strong>, select{" "}
                  <strong>Add rule</strong>, choose the application <strong>HTTPS</strong> and select{" "}
                  <strong>Create</strong>.
                </li>
                <li>
                  <strong>Attach a static IP.</strong> The default public address changes when the instance stops and
                  starts. A static IP costs nothing while it is attached.
                </li>
              </ul>
              <p>
                You log in as <code>ubuntu</code>, so use <code>ubuntu@YOUR_SERVER_IP</code> in the commands below.
                Steps are from{" "}
                <a href="https://docs.aws.amazon.com/lightsail/latest/userguide/understanding-firewall-and-port-mappings-in-amazon-lightsail.html">
                  Lightsail&rsquo;s firewall guide
                </a>{" "}
                and its{" "}
                <a href="https://docs.aws.amazon.com/lightsail/latest/userguide/understanding-static-ip-addresses-in-amazon-lightsail.html">
                  static IP guide
                </a>
                .
              </p>

              <h3>Scaleway</h3>
              <p>
                Under <strong>Compute</strong>, open <strong>CPU &amp; GPU Instances</strong> and select{" "}
                <strong>Create Instance</strong>. Pick a zone, an Instance type and an Ubuntu image, keep public
                connections allowed, check your SSH key and create it. Scaleway bills the public IPv4 address apart
                from the Instance, at €0.005 an hour on {PROVIDERS_READ}, and bills storage separately too. If your
                security group drops inbound traffic, add inbound rules that accept TCP on 22, 80 and 443. Steps are
                from{" "}
                <a href="https://www.scaleway.com/en/docs/instances/how-to/create-an-instance/">
                  Scaleway&rsquo;s guide to creating an Instance
                </a>
                .
              </p>
            </Step>

            <Step id="server" title="2. Put Tiffin on it">
              <p>
                A <strong>box</strong> is one Linux server with Tiffin and every service on it. Pick one of three ways.
                Where your provider logs you in as <code>ubuntu</code>, replace <code>root</code> with it.
              </p>
              <ThreeWays />
              <ServerSetup />
              <p>
                If you log in as a user other than <code>root</code>, check that sudo works without a password first.{" "}
                <code>ssh ubuntu@YOUR_SERVER_IP sudo -n true</code> prints nothing when it does.
              </p>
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
                Commit <code>vendor/</code> and run <code>npm install</code> or <code>bun install</code>. Database, KV,
                files, email and analytics are always there, so the config lists a service only to set its options.
              </p>
            </Step>

            <Step id="deploy" title="4. Plan, apply and deploy">
              <PlanApplyDeploy project="hello" />
              <p>
                Next.js runs as a long-lived server, <code>next start</code> on Bun. With Next.js 16.2 or later the box
                adds its adapter to the build, so every instance shares one cache and the edge serves the files under{" "}
                <code>/_next/static</code>. Older versions build and run without it. An app that needs Node.js sets{" "}
                <code>runtime: &quot;node&quot;</code>.
              </p>
              <LogsAndRollbacks app="web" />
            </Step>

            <Step id="postgres" title="5. Use the database">
              <p>
                Every project has its own Postgres 18 database. The app gets <code>DATABASE_URL</code>, which goes
                through the box&rsquo;s connection pooler, and <code>DIRECT_DATABASE_URL</code>, which goes straight to
                Postgres. Connect once per process with <a href="https://github.com/porsager/postgres">postgres.js</a>:
              </p>
              <Code title="db.ts">{DB}</Code>
              <p>
                Keep <code>prepare: false</code> on <code>DATABASE_URL</code>. Postgres listens only inside the box.
                Backups run every 6 hours, and Postgres restores to any second of the last 7 days. Migrations, sign-in
                and deploys from GitHub are in{" "}
                <Link href="/guides/deploy-nextjs-to-hetzner#postgres">the longer Next.js guide</Link>, and they work
                the same at every provider.
              </p>
            </Step>

            <Step id="domain" title="6. Use your own domain">
              <OwnDomain project="hello" app="web" />
            </Step>

            <Step id="mac" title="Start on your Mac, move later">
              <p>
                You can do steps 3 to 5 on the free Mac box first and rent a server when the app is ready. Make the box
                on the server with <code>tiffin go-live</code> or <code>tiffin up</code>, then move the project:
              </p>
              <MoveFromMac project="hello" />
            </Step>

            <Step id="faq" title="Questions about self-hosting Next.js">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your Next.js app, on a server you choose">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the server, or free to run yourself.
        Coming from Vercel? Read <Link href="/guides/move-from-vercel">moving off Vercel</Link>.
      </CtaBand>
    </>
  );
}
