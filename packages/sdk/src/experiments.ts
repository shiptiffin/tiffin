/**
 * `@shiptiffin/sdk/experiments`: which version of an experiment to show.
 *
 * ```ts
 * import { version } from "@shiptiffin/sdk/experiments";
 *
 * // In a page or request handler. "a" is the site as it is today.
 * const showPrice = version(request, "price-on-home") === "b";
 * ```
 *
 * In Next.js pass `await headers()`, in Astro `Astro.request` (the page must be
 * rendered on demand). A finished (static) page needs no code: the box puts
 * `data-experiment-price-on-home="b"` on its <html> tag, so CSS can show one
 * version and hide the other.
 *
 * The box picks the version and gives a visitor the same one each time. Without
 * a box, before the experiment starts and after it is finished everyone gets
 * "a". To look at another one, open the page with ?tiffin-version=price-on-home:b.
 *
 * When there is a verdict, keep the winner's code and delete the rest.
 */

/** A request, or its headers. */
export type Asker = Headers | { headers: Headers; url?: string };

/** Every experiment's version for this visitor, by key. */
export function versions(asker: Asker): Record<string, string> {
  const headers = asker instanceof Headers || !("headers" in asker) ? (asker as Headers) : asker.headers;
  const out: Record<string, string> = {};
  for (const part of (headers.get("x-tiffin-experiments") ?? "").split(",")) {
    const [key, v] = part.trim().split("=");
    if (key && v) out[key] = v;
  }
  return out;
}

/** The version of one experiment to show this visitor: "a", "b", ... */
export function version(asker: Asker, key: string): string {
  const given = versions(asker)[key];
  if (given) return given;
  // In development there is no box in front to read the address.
  const url = "url" in asker ? asker.url : undefined;
  const asked = url?.includes("tiffin-version=") ? new URL(url, "http://localhost").searchParams.get("tiffin-version") : null;
  return asked?.split(",").map((p) => p.trim().split(":")).find(([k]) => k === key)?.[1] || "a";
}
