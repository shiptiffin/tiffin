export const supported = [
  { label: "Postgres from server code", guide: "Connect to Postgres", href: "/docs/data#connecting-from-your-app" },
  { label: "Email or Google sign-in", guide: "Set up sign-in", href: "/docs/auth#in-your-app" },
  { label: "S3-compatible file storage", guide: "Connect storage", href: "/docs/storage#what-your-apps-get" },
  { label: "Multiple projects on one server", guide: "Size the server", href: "/guides/how-many-apps-on-an-8gb-vps#estimate" },
];

export const limits = [
  { label: "Supabase browser SDK or generated APIs", reason: "Move database queries into server code and replace the Supabase client." },
  { label: "Supabase Realtime", reason: "Database change feeds, presence and broadcast need another service." },
  { label: "Supabase Edge Functions", reason: "Move functions into an app or worker on the server." },
  { label: "SMS sign-in", reason: "Phone codes need a separate provider." },
  { label: "Public database access", reason: "Apps connect to Postgres from the same box." },
  { label: "Independent point-in-time restores or multiple regions", reason: "A box runs in one region and rewinds all projects together." },
];

export function checkFit(selected: string[]) {
  const guides = supported.filter(item => selected.includes(item.label));
  const blockers = limits.filter(item => selected.includes(item.label));
  return { guides, blockers, compatible: guides.length > 0 && blockers.length === 0 };
}
