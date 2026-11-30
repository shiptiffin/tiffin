// The webhook inbox's pages, in plain facts: what a status means, which
// sources a project takes events from, what the box needs to be told. No
// rendering here, so the pages and their tests agree.
import type { HookEvent, HookSource, HookStatus, HookTaker } from "@/api/modules";

export type HookTone = "ok" | "sent" | "warn" | "bad" | "quiet";

/** Every status an event can have, in the order the pages list them. */
export const HOOK_STATUSES: HookStatus[] = ["delivered", "routed", "queued", "failed", "unrouted", "pending"];

export const HOOK_STATUS: Record<HookStatus, { word: string; tone: HookTone; about: string }> = {
  delivered: { word: "Delivered", tone: "ok", about: "Your app answered 2xx." },
  routed: { word: "Routed", tone: "sent", about: "Sent to a project. Its delivery job is about to start." },
  queued: { word: "Queued", tone: "warn", about: "Waiting to reach your app. The box retries with backoff." },
  failed: { word: "Failed", tone: "bad", about: "Your app refused it for good, or every try failed." },
  unrouted: { word: "Unrouted", tone: "warn", about: "No project takes it yet. Add a hook that takes it, then replay it." },
  pending: { word: "Pending", tone: "quiet", about: "Stored, not routed yet." },
};

/** Where the signing secret comes from, in words, per verifier. */
export const SECRET_HINT: Record<string, string> = {
  stripe: "The endpoint’s whsec_… signing secret, from the Stripe Dashboard.",
  standard: "The whsec_… secret the sender shows (Resend, Clerk and other Svix senders).",
  github: "The webhook’s secret, as set in GitHub.",
  hmac: "The shared key the sender signs with.",
};

export const VERIFY_NAME: Record<string, string> = {
  stripe: "Stripe",
  standard: "Standard Webhooks",
  github: "GitHub",
  hmac: "Signed with a shared key",
};

/** One hook of a project, and the source it reads events from. */
export type ProjectHook = { source: HookSource; own: boolean; taker?: HookTaker };

/**
 * The sources a project takes events from: its own sources, and each
 * shared source one of its hooks takes a share of.
 */
export function projectHooks(sources: HookSource[], project: string): ProjectHook[] {
  const out: ProjectHook[] = [];
  for (const s of sources) {
    if (s.kind === "project") {
      if (s.project === project) out.push({ source: s, own: true });
    } else {
      for (const t of s.takers ?? []) if (t.project === project) out.push({ source: s, own: false, taker: t });
    }
  }
  return out;
}

/**
 * Whether an event belongs on a project's page: all of its own source's
 * events do; a shared source's only when routed to this project.
 */
export function belongsTo(h: ProjectHook, ev: Pick<HookEvent, "project">, project: string): boolean {
  return h.own || ev.project === project;
}

/** Newest first, the page's order. */
export function newestFirst<T extends Pick<HookEvent, "receivedAt">>(events: T[]): T[] {
  return [...events].sort((a, b) => (a.receivedAt < b.receivedAt ? 1 : a.receivedAt > b.receivedAt ? -1 : 0));
}

/** Events in the inbox, all sources, that no project takes. */
export function unroutedTotal(sources: HookSource[]): number {
  return sources.reduce((n, s) => n + (s.counts?.unrouted ?? 0), 0);
}

/** A reconciler that needs a word from you: failing (red) or unable to list events (amber). */
export function reconTrouble(s: HookSource): { tone: "danger" | "warn"; message: string } | null {
  const r = s.reconciler;
  if (!r) return null;
  if (r.state === "error") return { tone: "danger", message: r.message || "The last check failed." };
  if (r.state === "unavailable") return { tone: "warn", message: r.message || "The key can’t list events. Give it Events: Read." };
  return null;
}

/** "12 delivered · 2 unrouted", the non-empty counts in the page's status order; "No events in 30 days" when none. */
export function countsLine(counts: Partial<Record<string, number>> | undefined): string {
  const parts = HOOK_STATUSES.filter((st) => (counts?.[st] ?? 0) > 0).map((st) => `${counts![st]} ${HOOK_STATUS[st].word.toLowerCase()}`);
  return parts.length ? parts.join(" · ") : "No events in the last 30 days";
}

/** A taker, in one line: its project, the routing key it takes, and where its app gets the events. */
export function takerLine(t: HookTaker): string {
  const via = t.match && t.match !== t.project ? `takes “${t.match}”` : "takes its own events";
  return `${t.project} · ${via}${t.path ? ` · ${t.path}` : " · no app path"}`;
}

/** The key the Stripe source uses, in words: "Restricted key rk_live_…1234" or "No key yet". */
export function keyLine(s: HookSource): string {
  if (!s.key) return "No key yet";
  return `Key ${s.key}${s.keyMode ? ` · ${s.keyMode}` : ""}`;
}

/** Event bodies are the sender's: shown as JSON text, never as markup. */
export function bodyText(value: unknown): string {
  if (value === undefined) return "";
  return typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

/** The first line of a stored error, for a row. */
export function firstLine(s?: string): string {
  return (s ?? "").split("\n")[0];
}
