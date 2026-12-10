// Public editorial guides, in the order they appear on /guides.
export const SIZING_GUIDE = {
  slug: "how-many-apps-on-an-8gb-vps",
  title: "How many apps fit on an 8 GB VPS? Lessons from 35 projects",
  description:
    "We measured 35 projects on one 8 GB Hetzner VPS. See the workload, memory and CPU use, build times, monthly cost and when to move an app to its own server.",
  updated: "2026-11-30",
};

export const DEPLOY_GUIDE = {
  slug: "deploy-nextjs-to-hetzner",
  title: "Deploy Next.js to Hetzner, with Postgres, auth and HTTPS",
  description:
    "A Next.js app on your own Hetzner server: get a box (managed or free), deploy with tiffin, then add Postgres, sign-in and your own domain.",
  updated: "2026-11-30",
};

export const MIGRATION_GUIDE = {
  slug: "move-from-vercel",
  title: "Move your Next.js apps off Vercel",
  description:
    "What carries over from Vercel unchanged (vercel.json, crons, env, monorepos), what to move by hand, what doesn't carry over, and a checklist.",
  updated: "2026-10-10",
};

// The guides below run on any Ubuntu server, not only Hetzner. Each one covers a search
// people make: a framework or a provider, and the three ways to get a box.
export const NEXT_VPS_GUIDE = {
  slug: "self-host-nextjs-on-a-vps",
  title: "Self-host Next.js on any VPS, with Postgres and HTTPS",
  description:
    "Run Next.js on a VPS from DigitalOcean, OVHcloud, Vultr, Akamai, Lightsail or Scaleway: what the server needs, three ways to start and the deploy commands.",
  updated: "2026-12-10",
};

export const NEXT_DO_GUIDE = {
  slug: "deploy-nextjs-to-digitalocean",
  title: "Deploy Next.js to a DigitalOcean Droplet",
  description:
    "Create an Ubuntu Droplet, put Tiffin on it with one command and deploy a Next.js app with Postgres and HTTPS. Console steps and prices from DigitalOcean's docs.",
  updated: "2026-12-10",
};

export const DJANGO_GUIDE = {
  slug: "deploy-django-to-a-vps",
  title: "Deploy Django to your own VPS, with Postgres and HTTPS",
  description:
    "Deploy a Django app to any Ubuntu VPS: Gunicorn on the box's port, migrations once per deploy, static files, Postgres settings and your own domain.",
  updated: "2026-12-10",
};

export const FASTAPI_GUIDE = {
  slug: "deploy-fastapi-to-a-vps",
  title: "Deploy FastAPI to your own VPS, with Postgres and HTTPS",
  description:
    "Deploy a FastAPI app to any Ubuntu VPS: the Uvicorn command the box runs, Alembic migrations once per deploy, Postgres, traces and your own domain.",
  updated: "2026-12-10",
};

export const FLASK_GUIDE = {
  slug: "deploy-flask-to-a-vps",
  title: "Deploy Flask to your own VPS, with Gunicorn and HTTPS",
  description:
    "Deploy a Flask app to any Ubuntu VPS: Gunicorn bound to the box's port, Postgres through DATABASE_URL, logs, a health check and your own domain.",
  updated: "2026-12-10",
};

export const ASTRO_GUIDE = {
  slug: "self-host-astro",
  title: "Self-host Astro on a VPS, static or with a server",
  description:
    "Host an Astro site on your own VPS: static builds served with no container, server rendering with @astrojs/node, sessions, server islands and HTTPS.",
  updated: "2026-12-10",
};

export const NUXT_GUIDE = {
  slug: "deploy-nuxt-to-a-vps",
  title: "Deploy Nuxt to your own VPS, on Bun or Node.js",
  description:
    "Deploy a Nuxt 4 or 3 app to any Ubuntu VPS: the Nitro preset the box uses, measured Bun and Node.js numbers, static builds, Postgres and HTTPS.",
  updated: "2026-12-10",
};

export const TANSTACK_GUIDE = {
  slug: "deploy-tanstack-start-to-a-vps",
  title: "Deploy TanStack Start to your own VPS",
  description:
    "Deploy a TanStack Start app to any Ubuntu VPS: add Nitro, let the box start and drain the server on Bun, then add Postgres and your own domain.",
  updated: "2026-12-10",
};

export const GUIDES = [
  SIZING_GUIDE,
  DEPLOY_GUIDE,
  NEXT_VPS_GUIDE,
  NEXT_DO_GUIDE,
  MIGRATION_GUIDE,
  DJANGO_GUIDE,
  FASTAPI_GUIDE,
  FLASK_GUIDE,
  ASTRO_GUIDE,
  NUXT_GUIDE,
  TANSTACK_GUIDE,
];
export const guidesUpdated = GUIDES.map((g) => g.updated).sort().at(-1);
