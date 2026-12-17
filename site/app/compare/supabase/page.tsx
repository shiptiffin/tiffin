// /compare/supabase: a self-hosted Supabase alternative. Supabase facts were read on supabase.com
// and its docs on READ (facts.ts); ours come from docs/guide (data.md, auth.md, storage.md,
// queues.md, limits.md). Say plainly what Supabase has that the box doesn't.
import Link from "next/link";
import { money } from "@/lib/cloud/money";
import { pageMeta } from "@/lib/meta";
import { regionalEstimate } from "@/lib/regional-pricing";
import { Answer, CtaBand, FactTable, Faq, Fit, No, PageHead, Points, Section, Yes } from "../../kit";
import { BOXES, FEE, FOUNDING, READ, SRC, usd } from "../facts";
import { FeatureCheck } from "./feature-check";
import "../compare.css";

export const metadata = pageMeta({
  title: "Supabase on a VPS or ShipTiffin? Hosting and costs compared",
  absoluteTitle: true,
  description:
    "Compare Supabase Cloud, self-hosted Supabase with Docker, and ShipTiffin on Hetzner. See EU and US costs, who handles backups, and which APIs your app can keep.",
  path: "/compare/supabase",
  type: "article",
});
export const dynamic = "force-static";

const UPDATED = "2026-12-17";
const eu = regionalEstimate("EU");
const us = regionalEstimate("US");

/* Supabase Pro: $25 with $10 of compute credit, which covers one Micro project; each more
   Micro project adds $10. PITR: about $100 a month per project for 7 days. Read on READ. */
const PRO = 25;
const MICRO = 10;
const PITR = 100;
const supabase = (projects: number) => PRO + (projects - 1) * MICRO;

const SIZES = [
  { projects: 1, box: BOXES.cx23 },
  { projects: 5, box: BOXES.cx33 },
  { projects: 20, box: BOXES.cx43 },
] as const;

function Src({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a href={href} rel="noopener">
      {children}
    </a>
  );
}

export default function CompareSupabase() {
  return (
    <div className="compare-page">
      <PageHead
        kicker="ShipTiffin vs Supabase"
        title="Supabase on a VPS or ShipTiffin?"
        crumbs={[
          ["Compare", "/compare"],
          ["Supabase", "/compare/supabase"],
        ]}
        updated={UPDATED}
      >
        <p>Three ways to run Postgres, sign-in and files for a small app, and what changes when you have several. <a href="#requirements">Check your requirements</a> or <a href="#missing">see the limits</a>.</p>
      </PageHead>

      <div className="wrap compare-answer">
        <Answer>
          <p>
            <strong>Self-hosted Supabase.</strong> If your app uses Supabase Realtime or queries tables directly through its
            client libraries, you can keep those interfaces on your own VPS. The official Docker stack runs one Supabase
            project. You manage updates, backups and recovery.{" "}
            <Src href="https://supabase.com/docs/guides/self-hosting">Supabase self-hosting guide</Src>.
          </p>
          <p>
            <strong>Supabase Cloud.</strong> Pro starts at ${PRO} a month with compute credit for one Micro project.
            Five full-month Micro projects come to about ${supabase(5)} before overages. Budget separately for hosting
            your web apps. <Src href={SRC.supabasePricing}>Supabase pricing</Src>.
          </p>
          <p>
            <strong>Managed ShipTiffin.</strong> Your apps, their databases and their files share one Hetzner server.
            The 4 GB starter examples total {money(eu.totalCents)} a month in the EU and {money(us.totalCents)} in the US
            before tax, including IPv4, a 40 GB volume and our ${FEE} fee. Your apps query Postgres from server code.
            Moving from the Supabase browser SDK requires changes. <Link href="/pricing#servers">Regional prices</Link>.
          </p>
        </Answer>
      </div>

      <Section id="requirements" title="Which features does your project need?" tone="sunk">
        <FeatureCheck />
      </Section>

      <Section id="differences" title="The real differences">
        <FactTable
          caption="Managed ShipTiffin and Supabase Cloud compared"
          highlight={1}
          head={["", "Managed ShipTiffin", "Supabase Cloud"]}
          rows={[
            [
              "Where it runs",
              "One server in your own Hetzner account.",
              "Supabase runs the backend in its cloud.",
            ],
            [
              "Price",
              <>
                ${FEE} a month per box (${FOUNDING} for the first 100 customers), plus the server at Hetzner&rsquo;s price.
                No per-project fee.
              </>,
              "Free for 2 active projects. Pro from $25 a month, with $10 of compute credit; each more project adds its own compute, from $10 a month.",
            ],
            [
              "Quiet projects",
              "Never paused. A production app sleeps only if you ask it to; its data stays up.",
              "Free projects are paused after 1 week of inactivity. Paid projects are not.",
            ],
            [
              "Database",
              "Postgres 18 per project, with pgvector and pg_cron, and a copy-on-write branch for every preview.",
              "Postgres per project, with pgvector and REST and GraphQL APIs generated from your schema.",
            ],
            [
              "Sign-in",
              "Better Auth: email and password, magic links, one-time codes, passkeys, two-step sign-in, organizations. Google is tested; GitHub, Apple and 9 more are wired up.",
              "Email and password, magic links, phone codes and social logins, with access control through Row Level Security.",
            ],
            [
              "Files",
              "S3-compatible buckets, uploads straight from the browser, image resizing.",
              "Object storage with a CDN and image transformations.",
            ],
            [
              "KV store",
              <Yes key="y">Valkey per project, with an Upstash-compatible REST endpoint</Yes>,
              <No key="n">Not among its products</No>,
            ],
            [
              "Realtime",
              <No key="n">No realtime service; a job&rsquo;s progress can stream to the browser</No>,
              <Yes key="y">Database changes, presence and messages over WebSockets</Yes>,
            ],
            [
              "Server code",
              "Your apps on the box (Next.js, Hono, FastAPI and more), plus queues, crons and durable workflows.",
              "Edge Functions: serverless TypeScript deployed globally.",
            ],
            [
              "App hosting",
              <Yes key="y">Included</Yes>,
              <No key="n">Host your apps elsewhere</No>,
            ],
            [
              "Restore to a moment",
              "Included: Postgres to any second of the last 7 days (every project on the box together).",
              "An add-on: about $100 a month per project for 7 days.",
            ],
            [
              "Reaching the database",
              "Only from apps on the box, or from your computer through an SSH tunnel on a box you set up yourself.",
              "From anywhere, including the browser through its client libraries and APIs.",
            ],
            ["Licence", "AGPL-3.0 (the SDK is Apache-2.0)", "Apache-2.0"],
          ]}
          note={
            <>
              Supabase facts from <Src href={SRC.supabasePricing}>supabase.com/pricing</Src>,{" "}
              <Src href="https://supabase.com">supabase.com</Src>, its docs on{" "}
              <Src href="https://supabase.com/docs/guides/platform/manage-your-usage/point-in-time-recovery">
                point-in-time recovery
              </Src>{" "}
              and <Src href={SRC.supabaseSelfHost}>self-hosting</Src>, and the{" "}
              <Src href={SRC.supabaseRepo}>GitHub repository</Src>, all read {READ}. ShipTiffin facts from{" "}
              <Link href="/docs/data">Postgres, KV and backups</Link>, <Link href="/docs/auth">Sign-in</Link>,{" "}
              <Link href="/docs/storage">Files</Link> and <Link href="/docs/limits">What works and what doesn&rsquo;t</Link>.
            </>
          }
        />
      </Section>

      <Section
        id="cost"
        title="What 1, 5 and 20 projects cost"
        sub="Each project has its own database. Monthly costs are in US dollars before tax. The ShipTiffin examples use EU servers and include app hosting."
        tone="sunk"
      >
        <FactTable
          caption="Monthly cost of Supabase Pro projects, and of one ShipTiffin box"
          highlight={2}
          head={["", "Supabase Pro", "ShipTiffin"]}
          rows={[
            ...SIZES.map(({ projects, box }) => [
              `${projects} project${projects > 1 ? "s" : ""}`,
              <>
                <span className="compare-total">{usd(supabase(projects))}</span>
                {projects > 1 ? `: $${PRO}, plus $${MICRO} for each of ${projects - 1} more Micro projects` : ": the first Micro project is covered by the credit"}
              </>,
              <>
                <span className="compare-total">about {usd(FEE + box.total)}</span>: ShipTiffin ${FEE}, Hetzner {box.name} (
                {box.spec}) about ${box.total}
              </>,
            ]),
            [
              "Restore to a moment, 7 days",
              <>About ${PITR} a month for each project that has it</>,
              "Included",
            ],
            [
              "Billed on top",
              "Usage past each quota: more than 100,000 monthly active users, 8 GB of disk per project, 250 GB of egress.",
              "Nothing from us. Hetzner includes 20 TB of traffic a month in Europe (at least 1 TB in the US) and charges past that.",
            ],
          ]}
          note={
            <>
              Supabase prices checked 30 November 2026. A <Src href={SRC.supabasePricing}>Micro project</Src> has 1 GB of
              memory on shared compute. Each EU server estimate includes IPv4 and a 40 GB volume. The 16 GB example
              uses the German CX43 rate from <Src href={SRC.hetznerPrices}>Hetzner</Src>.
              Actual server size depends on memory, traffic and builds.{" "}
              <Link href="/guides/how-many-apps-on-an-8gb-vps">See what 35 configured projects used on our 8 GB server</Link>.
            </>
          }
        />
        <div className="compare-prose compare-after">
          <h3>What would the same VPS cost with Supabase?</h3>
          <p>
            For one self-hosted Supabase project, the same 4 GB hardware, IPv4 and 40 GB volume cost about{" "}
            {money(eu.serverCents)} a month in the EU or {money(us.serverCents)} in the US before tax. Add offsite
            backup storage, any separate app hosting and your time operating it. Supabase lists 4 GB RAM and two CPU
            cores as the minimum for its stack and recommends at least 8 GB and four cores. Each independent project
            needs its own stack, so measure the combined load before putting several on one VPS.{" "}
            <Src href={SRC.supabaseSelfHost}>Docker requirements</Src>. <Link href="/pricing#servers">Hetzner estimates</Link>.
          </p>
        </div>
      </Section>

      <Section
        id="missing"
        title="What ShipTiffin doesn't have"
        sub="If your app depends on one of these, stay on Supabase or plan the work to replace it."
      >
        <Points
          items={[
            [
              "Realtime",
              "No database change feeds, presence or broadcast channels. The box can stream a job's or workflow's progress to the page; for anything else, run a WebSocket server as one of your apps.",
            ],
            [
              "APIs generated from your schema",
              "No REST or GraphQL layer over the database. Your app's server code queries Postgres with DATABASE_URL, the way a Next.js route handler or server action already does.",
            ],
            [
              "Client libraries in the browser",
              <>
                Supabase&rsquo;s client calls are not understood here. Sign-in has its own SDK, files speak the S3 API, and
                data goes through your app. <Link href="/docs/auth#in-your-app">Sign-in in your app</Link>.
              </>,
            ],
            [
              "A database reachable from anywhere",
              <>
                Postgres and KV answer only apps on the box for now; a public address per project is planned.{" "}
                <Link href="/docs/limits#databases-and-kv-from-outside-the-box">Databases from outside the box</Link>.
              </>,
            ],
            [
              "Phone sign-in and every provider tested",
              <>
                No SMS codes. Google is tested end to end; the other providers are wired up but not tested yet.{" "}
                <Link href="/docs/limits#sign-in">Sign-in limits</Link>.
              </>,
            ],
            [
              "Many servers and regions",
              "Everything runs on one server in one place. A hardware fault means downtime until it is back, and a point-in-time restore takes every project back together.",
            ],
          ]}
        />
      </Section>

      <Section id="fit" title="Which one fits" tone="sunk">
        <Fit
          ours={[
            "ShipTiffin is the better fit when",
            [
              "you have many small projects and a per-project bill;",
              "you want the apps and their backend on one server you own;",
              "your projects go quiet for weeks and must not pause;",
              "your app talks to its data from server code;",
              "you want restore to a moment without paying for it per project.",
            ],
          ]}
          theirs={[
            "Supabase is the better fit when",
            [
              "you use realtime, edge functions or the generated APIs;",
              "your frontend talks to the database from the browser;",
              "you want a managed database with no server of your own at all;",
              "you need several regions, or room to grow past one server;",
              "you want a large ecosystem of guides, integrations and AI app builders.",
            ],
          ]}
        />
      </Section>

      <Section
        id="move"
        title="Moving from Supabase"
        sub="It is a code change, not a settings change: plan it one project at a time."
      >
        <Points
          numbered
          items={[
            [
              "Bring the data",
              <>
                Every project already has its own Postgres; add extensions such as pgvector in{" "}
                <code>tiffin.config.ts</code>. On a box you set up with <code>tiffin up</code>,{" "}
                <code>tiffin db tunnel</code> lets you load a <code>pg_dump</code> from your computer. On a managed box,
                SSH is closed to everyone but your own key, if you add one, and the tunnel doesn&rsquo;t reach it.{" "}
                <Link href="/docs/data#from-your-computer">From your computer</Link>.
              </>,
            ],
            [
              "Swap the client calls",
              "Replace Supabase client queries with your own server code using DATABASE_URL, and keep row-level security where you rely on it.",
            ],
            [
              "Set up sign-in",
              <>
                Add <code>services: {"{ auth: {} }"}</code> and use <code>@shiptiffin/sdk/auth</code>. Users live in the
                project&rsquo;s own database. There is no importer for Supabase Auth users, so plan how existing users sign
                in again. <Link href="/docs/auth">Sign-in</Link>.
              </>,
            ],
            [
              "Copy the files",
              <>
                Buckets speak the S3 API at <code>s3.&lt;your domain&gt;</code>, so an S3 tool or SDK can copy files across. Apps get <code>S3_*</code> variables
                without setup. <Link href="/docs/storage">Files</Link>.
              </>,
            ],
          ]}
        />
      </Section>

      <Section id="faq" title="Questions" tone="sunk">
        <Faq
          items={[
            {
              q: "Why not self-host Supabase?",
              a: (
                <p>
                  Self-hosting is a good fit when your app already uses the Supabase APIs and you want to run them on
                  your own hardware. Supabase Studio manages one project per self-hosted stack. You arrange backups,
                  monitor the services and handle updates. <Src href={SRC.supabaseSelfHost}>Supabase Docker guide</Src>.
                </p>
              ),
            },
            {
              q: "Does the database pause when nobody uses it?",
              a: (
                <p>
                  No. Postgres stays up. A production app sleeps only if you set <code>sleepAfter</code>, and wakes on the
                  next request; previews sleep after 15 idle minutes. <Link href="/docs/limits#sleep-and-wake">Sleep and
                  wake</Link>.
                </p>
              ),
            },
            {
              q: "Can one project use up the server?",
              a: (
                <p>
                  Give it a limit and it can&rsquo;t. A project&rsquo;s limit holds its apps, its share of Postgres, its KV
                  memory and its builds; a storage limit caps its database and files together.{" "}
                  <Link href="/docs/concepts#sharing-the-box">Sharing the box</Link>.
                </p>
              ),
            },
            {
              q: "Is row-level security available?",
              a: (
                <p>
                  Yes, it is plain Postgres. The box also adds a helper that keys row-level security on the signed-in
                  user&rsquo;s organization. <Link href="/docs/data#postgres">Postgres</Link>.
                </p>
              ),
            },
            {
              q: "How do backups compare?",
              a: (
                <p>
                  Every box backs up daily and every 6 hours, and Postgres can go back to any second of the last 7 days. On
                  a managed box the backups are copied off the server every 6 hours, encrypted with a key only you hold, and
                  kept 30 days. A restore to a moment takes every project back together.{" "}
                  <Link href="/docs/data#backups">Backups</Link>.
                </p>
              ),
            },
          ]}
        />
      </Section>

      <CtaBand title="Put your next project on your own box.">
        Setup takes about five minutes in your own Hetzner account. 14-day money-back.
      </CtaBand>
    </div>
  );
}
