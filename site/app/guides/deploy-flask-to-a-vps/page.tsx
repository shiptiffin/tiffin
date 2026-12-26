// /guides/deploy-flask-to-a-vps: a Flask app on any Ubuntu server. Flask is a "detected"
// framework (docs/guide/limits.md): the box runs it as framework "python". Box facts are
// from docs/guide/apps.md "FastAPI and Python" and "What your app gets", and data.md.
// ProxyFix is Flask's own advice for running behind a proxy. Box commands come from
// ../box-steps.tsx.
import Link from "next/link";
import { FLASK_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { Answer, CtaBand, Faq, PageHead, Terminal } from "../../kit";
import { LogsAndRollbacks, OwnDomain, PlanApplyDeploy, ServerNeeds, ServerSetup, ThreeWays } from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = FLASK_GUIDE;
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
  ["app", "2. Get the app ready"],
  ["init", "3. Add Tiffin to your app"],
  ["deploy", "4. Plan, apply and deploy"],
  ["postgres", "5. Use the database"],
  ["domain", "6. Use your own domain"],
  ["faq", "Questions about deploying Flask"],
];

const APP = `# app.py
import os

import psycopg
from flask import Flask
from werkzeug.middleware.proxy_fix import ProxyFix

app = Flask(__name__)
# The box's edge ends HTTPS and sets X-Forwarded-For, -Proto and -Host.
app.wsgi_app = ProxyFix(app.wsgi_app, x_for=1, x_proto=1, x_host=1)


@app.get("/healthz")
def healthz():
    return "ok"


@app.get("/")
def index():
    with psycopg.connect(os.environ["DATABASE_URL"]) as conn:
        now = conn.execute("select now()").fetchone()[0]
    return f"Postgres says it is {now}"`;

const REQUIREMENTS = `flask
gunicorn
psycopg[binary]`;

const CONFIG = `import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "hello-flask",
  apps: {
    web: {
      framework: "python",
      command: "gunicorn --bind 0.0.0.0:$PORT app:app",
      healthcheck: "/healthz",
    },
  },
});`;

const FAQ = [
  {
    q: "How many Gunicorn workers should I run?",
    a: (
      <p>
        Start with Gunicorn&rsquo;s default and add copies of the app with <code>instances</code>. Each copy gets its
        own health check and memory, and a deploy replaces them without dropping requests. If you switch to threaded or
        async workers, add <code>--keep-alive 75</code>. The edge keeps an idle connection to the app for 4 seconds,
        and the app must not close one first.
      </p>
    ),
  },
  {
    q: "What if I leave out the command?",
    a: (
      <p>
        Railpack guesses. For Flask with Gunicorn installed it runs <code>gunicorn main:app</code>, and otherwise{" "}
        <code>python main.py</code>, which must listen on <code>$PORT</code>. Setting <code>command</code> yourself
        removes the guess.
      </p>
    ),
  },
  {
    q: "Where do database migrations go?",
    a: (
      <p>
        In the app&rsquo;s <code>release</code> command, for example <code>release: &quot;flask db upgrade&quot;</code>{" "}
        with Flask-Migrate. It runs once per deploy, before the new version takes traffic. Point migrations at{" "}
        <code>DIRECT_DATABASE_URL</code>, because they need a whole session.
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

export default function DeployFlask() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Deploy a Flask app to your own VPS"
        crumbs={[
          ["Guides", "/guides"],
          ["Deploy Flask to a VPS", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          Flask on one server you own, at any provider, with Gunicorn, HTTPS and a Postgres database. You write no
          nginx config, systemd unit or Certbot cron.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Put Tiffin on an Ubuntu server, or on your Mac with <code>tiffin try</code>. In your Flask folder run{" "}
            <code>tiffin init --framework python</code> and set the app&rsquo;s <code>command</code> to{" "}
            <code>gunicorn --bind 0.0.0.0:$PORT app:app</code>. Then run <code>tiffin plan</code>,{" "}
            <code>tiffin apply</code> and <code>tiffin deploy</code>.
          </p>
          <p>
            The box builds the app with Railpack&rsquo;s Python provider and serves it over HTTPS. The app gets its own
            Postgres 18 database in <code>DATABASE_URL</code>.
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
                  A Flask app with a <code>requirements.txt</code>, <code>pyproject.toml</code> or <code>Pipfile</code>{" "}
                  that lists <code>gunicorn</code>.
                </li>
                <li>
                  macOS or Linux for the <code>tiffin</code> CLI. On Windows, use it inside{" "}
                  <a href="https://learn.microsoft.com/windows/wsl/install">WSL</a>.
                </li>
                <li>A Mac to try it for free, or a server that meets the list below.</li>
              </ul>
              <ServerNeeds />
              <p>
                Flask is a <strong>detected</strong> framework on Tiffin, not a first-class one. The box builds it,
                runs your command and serves it, and tunes nothing else for Flask. The full list is in{" "}
                <Link href="/docs/limits#frameworks">what works and what doesn&rsquo;t</Link>.
              </p>
            </Step>

            <Step id="server" title="1. Get a box">
              <p>
                A <strong>box</strong> is one Linux server with Tiffin and every service on it. Pick one of three ways.
              </p>
              <ThreeWays />
              <ServerSetup />
            </Step>

            <Step id="app" title="2. Get the app ready">
              <p>Two things matter on a box. The server listens where the box looks, and Flask trusts the proxy.</p>
              <Code title="app.py">{APP}</Code>
              <Code title="requirements.txt">{REQUIREMENTS}</Code>
              <ul>
                <li>
                  <strong>The port.</strong> The box sets <code>$PORT</code> for each instance and reaches the app at{" "}
                  <code>127.0.0.1:$PORT</code>. Gunicorn binds to it in the next step, so the code needs no{" "}
                  <code>app.run()</code>.
                </li>
                <li>
                  <strong>The proxy.</strong> The edge ends HTTPS and forwards plain HTTP. Flask&rsquo;s docs say to
                  wrap the app in <code>ProxyFix</code> behind a proxy, so <code>request.remote_addr</code> is the
                  visitor and <code>url_for(..., _external=True)</code> builds <code>https</code> links.
                </li>
                <li>
                  <strong>Pin your versions.</strong> The list above is the shortest that works. Pin each package to
                  the version you tested.
                </li>
              </ul>
            </Step>

            <Step id="init" title="3. Add Tiffin to your app">
              <Terminal title="In your Flask folder" lines={["$ tiffin init --framework python"]} />
              <p>
                That writes <code>tiffin.config.ts</code> and names the project after the folder. Set the start command
                and the health check:
              </p>
              <Code title="tiffin.config.ts">{CONFIG}</Code>
              <p>
                <code>app:app</code> is the module, then the Flask object in it. Gunicorn&rsquo;s default bind is{" "}
                <code>localhost</code>, which the box cannot reach, so the <code>--bind</code> flag is required. A
                health check path you name must answer with a 2xx or 3xx status.
              </p>
            </Step>

            <Step id="deploy" title="4. Plan, apply and deploy">
              <PlanApplyDeploy project="hello-flask" />
              <p>
                The build installs by your lockfile: <code>uv.lock</code>, <code>poetry.lock</code>,{" "}
                <code>pdm.lock</code> or <code>Pipfile</code>. A <code>requirements.txt</code> wins over all of them.
                Python comes from <code>.python-version</code>, <code>.tool-versions</code>, <code>mise.toml</code> or{" "}
                <code>runtime.txt</code>. With no pin, Railpack&rsquo;s default is 3.13.
              </p>
              <LogsAndRollbacks app="web" />
              <p>
                Output is unbuffered. The box marks log lines that start with <code>ERROR:</code>,{" "}
                <code>WARNING:</code> or <code>CRITICAL:</code> and exception lines as errors or warnings.
              </p>
            </Step>

            <Step id="postgres" title="5. Use the database">
              <p>
                Every project has its own Postgres 18 database, and the app gets its URL in <code>DATABASE_URL</code>.
                That URL goes through the box&rsquo;s connection pooler. psycopg takes it as it is. For SQLAlchemy or
                Flask-SQLAlchemy, change the scheme to <code>postgresql+psycopg://</code> and size the pool with{" "}
                <code>DATABASE_POOL_MAX</code>.
              </p>
              <Terminal
                title="From your computer"
                lines={[
                  '$ tiffin sql hello-flask "select now()"',
                  "# one read-only statement",
                  "$ tiffin db tunnel hello-flask",
                  "# localhost:15432 over SSH, with a postgresql:// URL for psql or TablePlus",
                ]}
              />
              <p>
                The project&rsquo;s Valkey is in <code>REDIS_URL</code>, and mail goes out through{" "}
                <code>SMTP_URL</code>. Postgres listens only inside the box. Backups run every 6 hours, and Postgres
                restores to any second of the last 7 days. See <Link href="/docs/data">Postgres, KV and backups</Link>.
              </p>
            </Step>

            <Step id="domain" title="6. Use your own domain">
              <OwnDomain project="hello-flask" app="web" />
            </Step>

            <Step id="faq" title="Questions about deploying Flask">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your Flask app, on your own server">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the server, or free to run yourself.
      </CtaBand>
    </>
  );
}
