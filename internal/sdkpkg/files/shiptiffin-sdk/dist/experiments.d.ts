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
export type Asker = Headers | {
    headers: Headers;
    url?: string;
};
/** Every experiment's version for this visitor, by key. */
export declare function versions(asker: Asker): Record<string, string>;
/** The version of one experiment to show this visitor: "a", "b", ... */
export declare function version(asker: Asker, key: string): string;
