// /guides/deploy-django-to-a-vps: a Django app on any Ubuntu server. Django is a "detected"
// framework (docs/guide/limits.md): the box runs it as framework "python" with your command.
// Box facts are from docs/guide/apps.md "FastAPI and Python", "Build settings" and "What your
// app gets", and data.md. The settings.py lines are Django's own settings, from Django's
// deployment docs, not something the box sets. Box commands come from ../box-steps.tsx.
import Link from "next/link";
import { DJANGO_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { Answer, CtaBand, Faq, PageHead, Terminal } from "../../kit";
import { LogsAndRollbacks, OwnDomain, ServerNeeds, ServerSetup, ThreeWays } from "../box-steps";
import { Code, GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const GUIDE = DJANGO_GUIDE;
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
  ["init", "2. Add Tiffin to your project"],
  ["settings", "3. Set Django up for production"],
  ["deploy", "4. Plan, apply and deploy"],
  ["postgres", "5. The database and migrations"],
  ["domain", "6. Use your own domain"],
  ["limits", "What the box does not do for Django"],
  ["faq", "Questions about deploying Django"],
];

const CONFIG = `import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "mysite",
  apps: {
    web: {
      framework: "python",
      build: "python manage.py collectstatic --noinput",
      command: "gunicorn --bind 0.0.0.0:$PORT mysite.wsgi",
      release: "python manage.py migrate",
    },
  },
});`;

const SETTINGS = `# mysite/settings.py
import os
from urllib.parse import urlparse

import dj_database_url

DEBUG = False
SECRET_KEY = os.environ["DJANGO_SECRET_KEY"]

# TIFFIN_URL is the app's public URL. The box's health check calls 127.0.0.1.
box_host = urlparse(os.environ.get("TIFFIN_URL", "")).hostname
ALLOWED_HOSTS = [h for h in (box_host, "example.com", "www.example.com", "127.0.0.1") if h]
CSRF_TRUSTED_ORIGINS = [f"https://{h}" for h in ALLOWED_HOSTS if h != "127.0.0.1"]

# The box's edge ends HTTPS and sets X-Forwarded-Proto.
SECURE_PROXY_SSL_HEADER = ("HTTP_X_FORWARDED_PROTO", "https")

# DATABASE_URL goes through the box's pooler, which hands out one transaction at a time.
DATABASES = {"default": dj_database_url.config(conn_max_age=0)}
DATABASES["default"]["DISABLE_SERVER_SIDE_CURSORS"] = True

STATIC_URL = "static/"
STATIC_ROOT = BASE_DIR / "staticfiles"
MIDDLEWARE.insert(1, "whitenoise.middleware.WhiteNoiseMiddleware")`;

const FAQ = [
  {
    q: "Why not let the box guess the start command?",
    a: (
      <p>
        Railpack&rsquo;s guess for Django runs <code>manage.py migrate</code> in every copy at every start. Two copies
        then migrate at once, and a restart migrates again. Set <code>command</code> to Gunicorn and put the migration
        in <code>release</code>, which runs once per deploy.
      </p>
    ),
  },
  {
    q: "Can I run Celery or another worker next to the web app?",
    a: (
      <p>
        Add a second app with <code>role: &quot;worker&quot;</code> and its own <code>command</code>. The project&rsquo;s
        Valkey is in <code>REDIS_URL</code> for the broker. The box also has its own queues and crons, which deliver
        jobs to your app as signed HTTP requests. See <Link href="/docs/queues">jobs</Link>.
      </p>
    ),
  },
  {
    q: "Which Python version does the box use?",
    a: (
      <p>
        The one your project pins in <code>.python-version</code>, <code>.tool-versions</code>, <code>mise.toml</code>{" "}
        or <code>runtime.txt</code>. With no pin, Railpack&rsquo;s default is 3.13, or the newest of 3.9 to 3.14 that
        meets <code>requires-python</code>.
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

export default function DeployDjango() {
  return (
    <>
      <GuideLd guide={GUIDE} />
      <PageHead
        title="Deploy a Django app to your own VPS"
        crumbs={[
          ["Guides", "/guides"],
          ["Deploy Django to a VPS", path],
        ]}
        updated={GUIDE.updated}
      >
        <p>
          Django on one server you own, at any provider, with HTTPS, a Postgres database and migrations that run once
          per deploy. The usual tutorial has you install nginx, write a systemd unit and run Certbot. Here the box does
          those jobs, and you write one config file.
        </p>
      </PageHead>

      <div className="wrap guide-intro">
        <Answer label="">
          <p>
            Put Tiffin on an Ubuntu server, or on your Mac with <code>tiffin try</code>. In your Django folder run{" "}
            <code>tiffin init --framework python</code>, set <code>command</code> to Gunicorn on{" "}
            <code>0.0.0.0:$PORT</code> and <code>release</code> to <code>python manage.py migrate</code>, then run{" "}
            <code>tiffin plan</code>, <code>tiffin apply</code> and <code>tiffin deploy</code>.
          </p>
          <p>
            The box builds the project with Railpack&rsquo;s Python provider and serves it over HTTPS. The app gets its
            own Postgres 18 database in <code>DATABASE_URL</code>.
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
                  A Django project with a <code>requirements.txt</code>, <code>pyproject.toml</code> or{" "}
                  <code>Pipfile</code> that lists <code>gunicorn</code>. This guide also uses <code>whitenoise</code>{" "}
                  and <code>dj-database-url</code>.
                </li>
                <li>
                  macOS or Linux for the <code>tiffin</code> CLI. On Windows, use it inside{" "}
                  <a href="https://learn.microsoft.com/windows/wsl/install">WSL</a>.
                </li>
                <li>A Mac to try it for free, or a server that meets the list below.</li>
              </ul>
              <ServerNeeds />
              <p>
                Django is a <strong>detected</strong> framework on Tiffin, not a first-class one. The box builds it,
                runs your command and serves it. It tunes nothing else for Django, so run the whole flow on{" "}
                <code>tiffin try</code> before you point a domain at it. The full list is in{" "}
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

            <Step id="init" title="2. Add Tiffin to your project">
              <Terminal title="In your Django folder" lines={["$ tiffin init --framework python"]} />
              <p>
                That writes <code>tiffin.config.ts</code> and names the project after the folder. Give the app three
                commands. Replace <code>mysite</code> with your project&rsquo;s module:
              </p>
              <Code title="tiffin.config.ts">{CONFIG}</Code>
              <ul>
                <li>
                  <code>command</code> starts the server. It must listen on the port in <code>$PORT</code>, which the
                  box sets for each instance, and on <code>0.0.0.0</code>. Gunicorn&rsquo;s default is{" "}
                  <code>localhost</code>, which the box cannot reach.
                </li>
                <li>
                  <code>release</code> runs once per deploy, after the build and before the new version takes traffic.
                  If the migration fails, the old version keeps serving.
                </li>
                <li>
                  <code>build</code> runs in the build, so the collected static files are part of the image.
                </li>
              </ul>
            </Step>

            <Step id="settings" title="3. Set Django up for production">
              <p>
                These are Django&rsquo;s own production settings, adjusted for a server that sits behind an HTTPS proxy.
                The box sets none of them for you.
              </p>
              <Code title="mysite/settings.py">{SETTINGS}</Code>
              <ul>
                <li>
                  <strong>Hosts.</strong> The edge passes <code>Host</code> as the visitor sent it. List the box&rsquo;s
                  address for the app and every domain you add later.
                </li>
                <li>
                  <strong>Static files.</strong> A Python app runs as a container, and the box does not serve its
                  static folder. WhiteNoise serves the collected files from the app itself.
                </li>
                <li>
                  <strong>Server-side cursors.</strong> Django&rsquo;s docs say to turn them off behind a pooler in
                  transaction mode, which is what <code>DATABASE_URL</code> uses.
                </li>
              </ul>
              <p>
                <code>SECRET_KEY</code> comes from a secret on the box. You set it in the next step, once the project
                exists.
              </p>
            </Step>

            <Step id="deploy" title="4. Plan, apply and deploy">
              <Terminal
                title="Ship it"
                lines={[
                  "$ tiffin plan",
                  "# lists every step, its risk and why, and a plan hash; nothing changes yet",
                  '$ tiffin apply --confirm <hash> -m "Set up mysite"',
                  '$ tiffin secrets set mysite DJANGO_SECRET_KEY --value "$(openssl rand -base64 48)"',
                  "# encrypted on the box; the app gets it as an env var",
                  "$ tiffin deploy",
                  "# builds on the box, waits for the health check, then switches traffic",
                ]}
              />
              <p>
                Nothing changes until you confirm with that plan&rsquo;s hash. <code>tiffin deploy</code> builds on the
                box, runs <code>release</code>, starts the new version, waits for its health check and switches traffic
                with no dropped requests. If any of those fail, the old version keeps serving. The app is then live at{" "}
                <code>https://mysite.&lt;box domain&gt;</code>.
              </p>
              <p>
                The build installs by your lockfile: <code>uv.lock</code>, <code>poetry.lock</code>,{" "}
                <code>pdm.lock</code> or <code>Pipfile</code>. A <code>requirements.txt</code> wins over all of them.
                Debian packages your project needs go in the app&rsquo;s <code>packages</code> list.
              </p>
              <LogsAndRollbacks app="web" />
              <p>
                The box marks log lines that start with <code>ERROR:</code>, <code>WARNING:</code> or{" "}
                <code>CRITICAL:</code> and exception lines as errors or warnings.
              </p>
            </Step>

            <Step id="postgres" title="5. The database and migrations">
              <p>
                Every project has its own Postgres 18 database. The app gets two URLs. <code>DATABASE_URL</code> goes
                through the box&rsquo;s connection pooler. <code>DIRECT_DATABASE_URL</code> goes straight to Postgres,
                for work that needs a whole session.
              </p>
              <Terminal
                title="From your computer"
                lines={[
                  '$ tiffin sql mysite "select count(*) from django_migrations"',
                  "# one read-only statement",
                  "$ tiffin db tunnel mysite",
                  "# localhost:15432 over SSH, with a postgresql:// URL for psql or TablePlus",
                ]}
              />
              <p>
                Postgres listens only inside the box. Backups run every 6 hours, and Postgres restores to any second of
                the last 7 days. To bring existing data over, restore a <code>pg_dump</code> through the tunnel. See{" "}
                <Link href="/docs/data">Postgres, KV and backups</Link>.
              </p>
            </Step>

            <Step id="domain" title="6. Use your own domain">
              <OwnDomain project="mysite" app="web" />
              <p>
                Add the domain to <code>ALLOWED_HOSTS</code> and deploy again, or Django answers it with a 400.
              </p>
            </Step>

            <Step id="limits" title="What the box does not do for Django">
              <ul>
                <li>
                  It has no Django starter. First-class frameworks have one, and Python&rsquo;s is{" "}
                  <Link href="/guides/deploy-fastapi-to-a-vps">FastAPI</Link>.
                </li>
                <li>It does not serve static or media files for a Python app. Use WhiteNoise and a file bucket.</li>
                <li>
                  It lets in only SSH, HTTP and HTTPS. An app that needs another public port does not fit on a box.
                </li>
                <li>
                  Tiffin is pre-1.0 software on one server. A hardware fault means downtime until the server is back.
                </li>
              </ul>
              <p>
                For uploaded media, every project has S3-compatible buckets. boto3 reads{" "}
                <code>AWS_ENDPOINT_URL</code>, <code>AWS_ACCESS_KEY_ID</code> and <code>AWS_SECRET_ACCESS_KEY</code>{" "}
                from the app&rsquo;s env with no setup, and the bucket is in <code>S3_BUCKET</code>. See{" "}
                <Link href="/docs/storage">files</Link>.
              </p>
            </Step>

            <Step id="faq" title="Questions about deploying Django">
              <Faq items={FAQ} />
            </Step>
          </article>
        </div>
      </div>

      <CtaBand title="Your Django app, on your own server">
        Free on your Mac with <code>tiffin try</code>. Managed for $19 a month plus the server, or free to run yourself.
      </CtaBand>
    </>
  );
}
