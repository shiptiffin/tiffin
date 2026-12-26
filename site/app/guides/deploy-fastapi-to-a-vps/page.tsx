// /guides/deploy-fastapi-to-a-vps: a FastAPI app on any Ubuntu server. Framework facts are
// from docs/guide/apps.md "FastAPI and Python" and docs/guide/limits.md; the database code is
// the fastapi starter's own (internal/starters/files/fastapi/app/db.py). Box commands come
// from ../box-steps.tsx. Change a fact here only after checking it there.
import Link from "next/link";
import { FASTAPI_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { Answer, CtaBand, Faq, PageHead, Terminal } from "../../kit";
import { LogsAndRollbacks, OwnDomain, PlanApplyDeploy, ServerNeeds, ServerSetup, ThreeWays } from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = FASTAPI_GUIDE;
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
  ["start", "4. How the box starts FastAPI"],
  ["postgres", "5. Use the database"],
  ["observe", "6. Logs, traces and memory"],
  ["domain", "7. Use your own domain"],
  ["faq", "Questions about deploying FastAPI"],
];

const CONFIG = `import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "notes",
  apps: {
    api: { framework: "fastapi", healthcheck: "/healthz", release: "alembic upgrade head" },
  },
});`;

const UVICORN = `uvicorn app.main:app --host 0.0.0.0 --port $PORT --proxy-headers --forwarded-allow-ips 127.0.0.1 \\
  --timeout-keep-alive 75 --timeout-graceful-shutdown 25`;

const DB = `# app/db.py
import os
import re

from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine


def database_url(name: str = "DATABASE_URL") -> str:
    url = os.environ[name]
    return re.sub(r"^postgres(?:ql)?(?:\\+\\w+)?://", "postgresql+psycopg://", url)


engine = create_async_engine(
    database_url(),
    pool_size=int(os.environ.get("DATABASE_POOL_MAX") or 5),
    max_overflow=0,
    pool_pre_ping=True,
    connect_args={"prepare_threshold": None},
)
Session = async_sessionmaker(engine, expire_on_commit=False)`;

const SCALE = `apps: {
  api: { framework: "fastapi", healthcheck: "/healthz", instances: 2, memoryMB: 256 },
},`;

const FAQ = [
  {
    q: "Can I run Gunicorn with Uvicorn workers instead?",
    a: (
      <p>
        Yes. Set the app&rsquo;s <code>command</code> and the box runs that instead of its own Uvicorn line. The
        command must listen on <code>0.0.0.0:$PORT</code>, and its keep-alive must stay above 4 seconds. The box&rsquo;s
        default is one process per instance, and <code>instances</code> adds copies that each get their own health
        check and memory.
      </p>
    ),
  },
  {
    q: "Which Python version does the box use?",
    a: (
      <p>
        The one your app pins in <code>.python-version</code>, <code>.tool-versions</code>, <code>mise.toml</code> or{" "}
        <code>runtime.txt</code>. With no pin, Railpack&rsquo;s default is 3.13. If that does not meet{" "}
        <code>requires-python</code> in <code>pyproject.toml</code>, the box picks the newest of 3.9 to 3.14 that does.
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
  {
    q: "What does it cost?",
    a: (
      <p>
        The software is free and open source. A managed box is $19 a month, and your provider bills the server
        separately. <code>tiffin try</code> on a Mac costs nothing. See <Link href="/pricing">pricing</Link>.
      </p>
    ),
  },
];

export default function DeployFastapi() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Deploy a FastAPI app to your own VPS"
        crumbs={[
          ["Guides", "/guides"],
          ["Deploy FastAPI to a VPS", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          FastAPI on one server you own, at any provider. You get HTTPS, a Postgres database, migrations that run once
          per deploy, logs and traces. You write no Dockerfile, nginx config or systemd unit.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Put Tiffin on an Ubuntu server, or on your Mac with <code>tiffin try</code>. In your FastAPI folder run{" "}
            <code>tiffin init</code>, <code>tiffin plan</code>, <code>tiffin apply</code> and <code>tiffin deploy</code>.
          </p>
          <p>
            The box builds the app with Railpack&rsquo;s Python provider and starts one Uvicorn process per instance
            behind its HTTPS edge. The app gets its own Postgres 18 database in <code>DATABASE_URL</code>.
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
                  A FastAPI app with a <code>pyproject.toml</code>, <code>requirements.txt</code> or{" "}
                  <code>Pipfile</code>. Uvicorn must be a dependency, as <code>uvicorn[standard]</code> or{" "}
                  <code>fastapi[standard]</code>.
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
              <Terminal title="In your FastAPI folder" lines={["$ tiffin init", "# or: tiffin init --framework fastapi"]} />
              <p>
                <code>tiffin init</code> writes <code>tiffin.config.ts</code> and names the project after the folder. Add
                a health check path and, if you use Alembic, a <code>release</code> command:
              </p>
              <Code title="tiffin.config.ts">{CONFIG}</Code>
              <p>
                <code>release</code> runs once per deploy, after the build and before the new version takes traffic. If
                it fails, the old version keeps serving. Database, KV, files, email and analytics are always there, so
                the config lists a service only to set its options.
              </p>
              <p>
                No app yet? Tiffin ships a FastAPI starter. It is a notes API on Python 3.14 with typed Pydantic models,
                async SQLAlchemy on psycopg 3, an Alembic migration and a pytest suite. See{" "}
                <Link href="/docs/apps#fastapi-and-python">FastAPI and Python</Link>.
              </p>
            </Step>

            <Step id="deploy" title="3. Plan, apply and deploy">
              <PlanApplyDeploy project="notes" />
              <p>
                The build installs by your lockfile. With <code>uv.lock</code> it runs{" "}
                <code>uv sync --locked --no-dev</code>, so a lockfile that is behind <code>pyproject.toml</code> fails
                the build. It also reads <code>poetry.lock</code>, <code>pdm.lock</code> and <code>Pipfile</code>, and a{" "}
                <code>requirements.txt</code> wins over all of them.
              </p>
              <LogsAndRollbacks app="api" />
            </Step>

            <Step id="start" title="4. How the box starts FastAPI">
              <p>The box starts the app as one Uvicorn process:</p>
              <Code title="The start command">{UVICORN}</Code>
              <ul>
                <li>
                  It finds the app the way <code>fastapi run</code> does. It reads{" "}
                  <code>[tool.fastapi] entrypoint = &quot;app.main:app&quot;</code> in <code>pyproject.toml</code>, then
                  looks for <code>app = FastAPI()</code> in <code>main.py</code>, <code>app.py</code>,{" "}
                  <code>api.py</code>, <code>app/main.py</code>, <code>app/app.py</code> or <code>app/api.py</code>. The
                  build log says which one it used.
                </li>
                <li>
                  The edge connects from 127.0.0.1 and sets <code>X-Forwarded-For</code> and{" "}
                  <code>X-Forwarded-Proto</code>. So <code>request.client.host</code> is the visitor, and{" "}
                  <code>request.url</code> and <code>url_for</code> are <code>https</code>.
                </li>
                <li>
                  It runs one process with no <code>--workers</code>. Add copies with <code>instances</code>. A deploy
                  replaces them without dropping requests.
                </li>
                <li>
                  On shutdown, <code>SIGTERM</code> arrives once the requests in flight are done. Background tasks get
                  25 seconds, then your lifespan shutdown runs. Close connection pools there.
                </li>
                <li>
                  An app factory needs its own <code>command</code>:{" "}
                  <code>uvicorn app.main:create_app --factory --host 0.0.0.0 --port $PORT</code>.
                </li>
              </ul>
              <Code title="tiffin.config.ts, two copies">{SCALE}</Code>
            </Step>

            <Step id="postgres" title="5. Use the database">
              <p>
                Every project has its own Postgres 18 database. The app gets <code>DATABASE_URL</code>, a{" "}
                <code>postgresql://</code> URL through the box&rsquo;s connection pooler, and{" "}
                <code>DIRECT_DATABASE_URL</code>, which goes straight to Postgres. For SQLAlchemy, change the scheme to{" "}
                <code>postgresql+psycopg://</code> and size the pool with <code>DATABASE_POOL_MAX</code>. This is the
                starter&rsquo;s engine:
              </p>
              <Code title="app/db.py">{DB}</Code>
              <ul>
                <li>
                  Run migrations against <code>DIRECT_DATABASE_URL</code>. They need a whole session, and the pooler
                  hands out one transaction at a time.
                </li>
                <li>
                  asyncpg works too. SQLAlchemy passes the URL&rsquo;s <code>sslmode</code> to it as an argument it
                  refuses, so rename it to <code>ssl</code>.
                </li>
                <li>
                  The other services are env vars as well: <code>REDIS_URL</code>, <code>SMTP_URL</code> and{" "}
                  <code>EMAIL_FROM</code>. For file buckets, boto3 reads <code>AWS_ENDPOINT_URL</code>,{" "}
                  <code>AWS_ACCESS_KEY_ID</code> and <code>AWS_SECRET_ACCESS_KEY</code> with no setup, plus{" "}
                  <code>S3_BUCKET</code>.
                </li>
              </ul>
              <Terminal
                title="Query it from your computer"
                lines={[
                  '$ tiffin sql notes "select now()"',
                  "# one read-only statement",
                  "$ tiffin db tunnel notes",
                  "# localhost:15432 over SSH, with a postgresql:// URL for psql or TablePlus",
                ]}
              />
              <p>
                Postgres listens only inside the box. Backups run every 6 hours, and Postgres restores to any second of
                the last 7 days. See <Link href="/docs/data">Postgres, KV and backups</Link>.
              </p>
            </Step>

            <Step id="observe" title="6. Logs, traces and memory">
              <ul>
                <li>
                  <strong>Logs.</strong> Output is unbuffered. The box marks lines that start with{" "}
                  <code>ERROR:</code>, <code>WARNING:</code> or <code>CRITICAL:</code> and exception lines as errors or
                  warnings. Python&rsquo;s root logger has no handler until your app adds one, so give your own logger
                  a handler.
                </li>
                <li>
                  <strong>Traces.</strong> FastAPI 0.142 and later exports OpenTelemetry traces by itself when{" "}
                  <code>OTEL_EXPORTER_OTLP_ENDPOINT</code> is set, and the box sets it. Install{" "}
                  <code>fastapi[opentelemetry]</code> or <code>fastapi[standard]</code> and each request shows as a
                  trace in the dashboard.
                </li>
                <li>
                  <strong>Memory.</strong> The starter&rsquo;s one Uvicorn process settles around 100 to 115 MB, idle or
                  under load. We measured that on Python 3.14 on a 2-CPU Arm box at 700 requests a second.{" "}
                  <code>memoryMB: 256</code> leaves room.
                </li>
              </ul>
              <p>
                Error tracking and alerts are on the box too. See <Link href="/docs/observe">monitoring</Link>.
              </p>
            </Step>

            <Step id="domain" title="7. Use your own domain">
              <OwnDomain project="notes" app="api" />
            </Step>

            <Step id="faq" title="Questions about deploying FastAPI">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your FastAPI app, on your own server">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the server, or free to run yourself.
      </CtaBand>
    </>
  );
}
