import { defineConfig } from "@shiptiffin/sdk";

// shiptiffin.com: the public website and the customer side of ShipTiffin's
// control plane (project "website").
//
// - web: the Next.js site (home, sign-up list, privacy, terms) and the customer
//   pages (/start, /account, /sign-in, /managed, /abuse, /admin) with their API:
//   Stripe Checkout and webhooks, the Hetzner key check, managed boxes'
//   check-ins, and signed fallback timers.
// - operations: a separately supervised monitor and billing/mail worker.
//
// The worker that touches infrastructure is a separate project, "provisioner"
// (cmd/tiffin-provisioner/tiffin.config.ts), so the Cloudflare token, the licence
// signing key and the key that opens customers' Hetzner tokens never reach
// this app. The website's Postgres holds the cloud_* tables; the worker
// uses CONTROL_DATABASE_URL. See cmd/tiffin-provisioner/README.md for restricted access.
// Mail goes through the box; accounts use the box's sign-in (services.auth).
// Previews are off: a pull request's code would get this project's secrets.
//
// Secrets: STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET, STRIPE_PUBLISHABLE_KEY (the
// publishable key of the secret key's mode; the payment form on /start needs it
// in the browser), STRIPE_COUPON_FOUNDING,
// STRIPE_PRICE_MONTHLY (optional; else the price with lookup key box_monthly_v1),
// STRIPE_PAYMENT_METHODS (optional: the Stripe payment method configuration Checkout uses, pmc_…;
// test and live mode each have their own; without it, cards only),
// CLOUD_SEAL_PUBLIC and CLOUD_LICENCE_PUBLIC (public keys only),
// CLOUD_ADMIN_USER_IDS (account ids allowed into /admin), CLOUD_ABUSE_NOTIFY
// (optional), EARLY_ACCESS_NOTIFY (optional). Until the Stripe and CLOUD_ ones
// are set, /start shows the sign-up list. SITE_URL overrides
// https://shiptiffin.com in email links.
export default defineConfig({
  project: "website",
  title: "ShipTiffin website", // what lists show beside the name
  keepVersions: 2,
  apps: {
    web: {
      framework: "next",
      routes: ["website", "shiptiffin.com"],
      git: { repo: "shiptiffin/tiffin", branch: "main", path: "site", previews: "off" },
      watch: ["site/**"],
    },
    operations: {
      role: "worker",
      builder: "dockerfile",
      dockerfile: "control.Dockerfile",
      git: { repo: "shiptiffin/tiffin", branch: "main", path: "site", previews: "off" },
      watch: ["site/control*", "site/lib/cloud/**", "site/lib/early-access*.ts", "site/lib/form.ts", "site/emails/**", "site/package.json", "site/bun.lock", "site/vendor/**", "site/tsconfig.json"],
    },
  },
  services: {
    auth: { methods: ["magic-link", "google", "github"], organizations: false },
    // hello@ is the box's own sender; replies go there.
    email: { from: "website@shiptiffin.com" },
    // Marketing attribution: campaign tags, each account's source and, with
    // Stripe connected, each payment's. Only a person turns it on (the owner
    // token, or the dashboard with a recent sign-in); the privacy page says so.
    analytics: {
      // Knows a returning visitor by the first-visit cookie, never set in the EU, EEA or UK. The privacy page says so.
      attribution: { firstVisitCookie: "outside-eu" },
      funnel: { name: "Home to managed sign-in", steps: ["page:/", "page:/start", "signed_in"] },
    },
  },
  // The name the sign-in emails and pages use (else the project name, "website").
  env: { APP_NAME: "ShipTiffin" },
  crons: {
    outbox: { schedule: "*/2 * * * *", app: "web", path: "/api/cron/outbox", timeoutSeconds: 120 },
    monitor: { schedule: "*/5 * * * *", app: "web", path: "/api/cron/monitor", timeoutSeconds: 120 },
  },
  domains: { "shiptiffin.com": { www: "redirect" } },
});
