// The separate services in the comparison, shared by the heading on the home
// page and the interactive table (compare-ledger.tsx). Prices were read on
// each vendor's own pricing page on 2026-10-08.

export type Mode = "lean" | "typical";

export type Line = {
  need: string;
  vendor: Record<Mode, string>;
  usd: Record<Mode, number>;
  /** How the line is counted, shown under "How each line is counted". */
  note: string;
  /** The part of the box that covers the same need. */
  part: string;
};

export const LINES: Line[] = [
  {
    need: "Hosting for 4 apps",
    vendor: { lean: "Vercel Pro", typical: "Vercel Pro" },
    usd: { lean: 20, typical: 20 },
    note: "Vercel Pro, one seat. Hobby is for non-commercial use only. Usage past the $20 credit is billed on top.",
    part: "Apps and previews",
  },
  {
    need: "Databases and sign-in",
    vendor: { lean: "Supabase Pro, one shared project", typical: "Supabase Pro, a project per app" },
    usd: { lean: 25, typical: 55 },
    note: "Supabase Pro is $25 with one project, about $10 for each more. Lean: all four apps share one. Free allows two, paused after a quiet week.",
    part: "Postgres and sign-in, per app",
  },
  {
    need: "Cache",
    vendor: { lean: "Upstash Redis, free", typical: "Upstash Redis, 250 MB" },
    usd: { lean: 0, typical: 10 },
    note: "Upstash Redis is free up to 500K commands a month, or $10 for a fixed 250 MB.",
    part: "KV cache",
  },
  {
    need: "Error tracking",
    vendor: { lean: "Sentry, free", typical: "Sentry Team" },
    usd: { lean: 0, typical: 26 },
    note: "Sentry is free for one person and 5K errors, or Team at $26 billed yearly.",
    part: "Error tracking",
  },
  {
    need: "Analytics",
    vendor: { lean: "PostHog, free", typical: "Plausible" },
    usd: { lean: 0, typical: 19 },
    note: "PostHog is free up to 1M events, or Plausible is $19 for up to 10 sites.",
    part: "Analytics",
  },
];

export const total = (mode: Mode) => LINES.reduce((n, l) => n + l.usd[mode], 0);
/** Typical leaves out usage billed on top, so it is a floor. */
export const OPEN_ENDED: Record<Mode, boolean> = { lean: false, typical: true };
