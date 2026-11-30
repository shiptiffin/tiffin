// Numbers the compare pages share. Every vendor number was read on the vendor's own page on
// READ_ISO. Re-check each one there, and change READ_ISO, before changing a number.
// Our own side comes from docs/guide (managed.md, limits.md) and app/pricing.tsx.
import { monthlyCents } from "@/lib/cloud/money";
import { SERVER_SIZES, VOLUME_CENTS } from "@/lib/regional-pricing";

export const READ_ISO = "2026-10-10";
export const READ = "10 October 2026";

export const SRC = {
  coolifyPricing: "https://coolify.io/pricing",
  coolifyHome: "https://coolify.io",
  coolifyInstall: "https://coolify.io/docs/get-started/installation",
  coolifyDbBackups: "https://coolify.io/docs/databases/backups",
  coolifyVolumeBackups: "https://coolify.io/docs/core/persistent-storage/storage-mounts/backups",
  coolifyServices: "https://coolify.io/docs/services/overview",
  coolifyRepo: "https://github.com/coollabsio/coolify",
  vercelPricing: "https://vercel.com/pricing",
  vercelEnvironments: "https://vercel.com/docs/deployments/environments",
  supabasePricing: "https://supabase.com/pricing",
  supabaseSelfHost: "https://supabase.com/docs/guides/self-hosting/docker",
  supabaseRepo: "https://github.com/supabase/supabase",
  sentryPricing: "https://sentry.io/pricing/",
  hetznerPrices: "https://www.hetzner.com/cloud/cost-optimized/",
  tiffinRepo: "https://github.com/shiptiffin/tiffin",
} as const;

/** ShipTiffin's fee, per box a month. */
export const FEE = monthlyCents(false) / 100;
export const FOUNDING = monthlyCents(true) / 100;

// EU examples include IPv4 and the same 40 GB volume as /pricing, rounded to dollars.
const withVolume = (serverCents: number) => Math.round((serverCents + VOLUME_CENTS) / 100);
export const BOXES = {
  cx23: { name: "CX23", spec: "2 vCPU, 4 GB", total: withVolume(SERVER_SIZES.cx23.serverCents) },
  cx33: { name: "CX33", spec: "4 vCPU, 8 GB", total: withVolume(SERVER_SIZES.cx33.serverCents) },
  // Larger resize example at Hetzner's published German rate, $18.49 plus $0.60 IPv4.
  cx43: { name: "CX43", spec: "8 vCPU, 16 GB", total: withVolume(1849 + 60) },
} as const;

export const usd = (n: number) => `$${n.toLocaleString("en-US")}`;
