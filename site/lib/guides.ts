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

export const GUIDES = [SIZING_GUIDE, DEPLOY_GUIDE, MIGRATION_GUIDE];
export const guidesUpdated = GUIDES.map((g) => g.updated).sort().at(-1);
