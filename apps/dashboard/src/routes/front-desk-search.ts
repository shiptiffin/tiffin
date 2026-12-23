// The Front Desk's URL, kept out of the page's own chunk so the router can
// read it without loading the page.

export const SHOWS = ["waiting", "unanswered", "replied"] as const;
export type DeskShow = (typeof SHOWS)[number];
export const KINDS = ["question", "problem", "request", "feedback", "other"] as const;
export type DeskKind = (typeof KINDS)[number];

export type DeskSearch = {
  q?: string;
  show?: DeskShow;
  kind?: DeskKind;
  /** On the box's own Front Desk: one project's conversations. */
  project?: string;
  /** The open conversation. */
  chat?: string;
};

const str = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);
const one = <T extends string>(all: readonly T[], v: unknown) => all.find((x) => x === v);

export const deskSearch = (s: Record<string, unknown>): DeskSearch => ({
  q: str(s.q) ?? (typeof s.q === "number" ? String(s.q) : undefined),
  show: one(SHOWS, s.show),
  kind: one(KINDS, s.kind),
  project: str(s.project),
  chat: str(s.chat) ?? (typeof s.chat === "number" ? String(s.chat) : undefined),
});
