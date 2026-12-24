/**
 * The Monitoring charts' address state, for the routes' validateSearch (kept
 * out of the page's module so the router doesn't load the page to read it):
 * the range ("24h" when absent) and the app (all when absent).
 */
export type ObserveSearch = { range?: "1h" | "7d" | "30d"; app?: string };

export function observeSearch(s: Record<string, unknown>): ObserveSearch {
  const range = typeof s.range === "string" && ["1h", "7d", "30d"].includes(s.range) ? (s.range as ObserveSearch["range"]) : undefined;
  const app = typeof s.app === "string" && s.app ? s.app : undefined;
  return { ...(range && { range }), ...(app && { app }) };
}
