/**
 * `@shiptiffin/sdk/payments`: has this person paid?
 *
 * Say what is for sale in tiffin.config.ts (`services.payments.offers`). A plain
 * form sells it, with no code of yours:
 *
 * ```html
 * <form method="post" action="/_tiffin/pay/pack"><button>Get the pack, $29</button></form>
 * ```
 *
 * and one question opens it:
 *
 * ```ts
 * import { hasPaid } from "@shiptiffin/sdk/payments";
 *
 * if (!(await hasPaid(request, "pack"))) return Response.redirect(new URL("/pricing", request.url));
 * ```
 *
 * In Next.js pass `await headers()`, in Astro `Astro.request`. The box knows
 * the visitor by their account, or by the browser they paid in.
 *
 * Without a box (`bun dev`) nothing is paid; `TIFFIN_PAYMENTS_DEV="pack,pro"`
 * opens what it names.
 */
import { verifyRequest } from "./verify";

/** A visitor's request, or its headers. */
export type Visitor = Headers | { headers: Headers };

/**
 * Somebody other than the visitor, by your own kind and id: `{ firm: 12 }`,
 * `{ book: "b_7" }`, or `{ user: id }` for an account. Check yourself that the
 * visitor may act for them.
 */
export type Holder = Record<string, string | number>;

/** Something that is open. */
export interface Grant {
  /** What the offer gives: "pack", "pro". */
  name: string;
  /** The offer that was bought. */
  offer: string;
  order: string;
  /** When it closes, or a subscription is paid to. None: never. */
  until?: string;
  /** A subscription that goes on by itself. */
  renews?: boolean;
  /** It was cancelled and ends at `until`. */
  cancels?: boolean;
  trial?: boolean;
  /** The last charge failed. Stripe tries again; ask them to `manage` their card. */
  failing?: boolean;
  quantity: number;
  /** Of whoever paid. */
  email?: string;
  ref?: string;
}

export interface CheckoutOptions {
  /** Who it is for, instead of the visitor. */
  for?: Holder;
  /** The path on your site to come back to. Default: "/". */
  back?: string;
  /** Fills in the email address. */
  email?: string;
  /** They ticked that you may write if they don't finish (mailroom's `abandons` emails). */
  remind?: boolean;
  /** For an offer priced "any": "12.50 USD", or "9 USD / month". */
  amount?: string;
  /** For an offer priced "any": what buyers see. */
  name?: string;
  /** When what it opens closes, instead of the offer's `lasts`. */
  until?: Date | string;
  quantity?: number;
  /** A subscription's first charge is then, at least two days away. */
  trialEnd?: Date | string;
  /** Your own id for it, handed back in `access` and to your notify path. */
  ref?: string;
  /** Sell it to somebody who has it already. */
  again?: boolean;
  /** Promotion codes on or off, instead of the config's `codes`. */
  codes?: boolean;
  /** Stripe works out and adds tax. */
  tax?: boolean;
  /** Ask for a billing address. */
  address?: boolean;
  /** The payment page's language, e.g. "de". Default: the browser's. */
  locale?: string;
  /** The line above the pay button. */
  message?: string;
}

export interface Checkout {
  /** Send the buyer here. */
  url: string;
  order?: string;
  /**
   * "have": they have it already. "manage": they subscribe already, and `url` changes that.
   * "clearing": they paid by bank, which takes days, and `url` tells them so.
   */
  state: "checkout" | "have" | "manage" | "clearing";
}

/** The box could not say. Show "please try again", never "please pay". */
export class PaymentsUnavailable extends Error {
  override name = "PaymentsUnavailable";
}

/** What the site asked for can't be done: a wrong offer, a missing amount. */
export class PaymentsError extends Error {
  override name = "PaymentsError";
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

const env = (k: string) => (globalThis as { process?: { env: Record<string, string | undefined> } }).process?.env[k];

function headersOf(who: Visitor | Holder): Headers | undefined {
  if (typeof (who as Headers).get === "function") return who as Headers;
  const h = (who as { headers?: unknown }).headers;
  return h && typeof (h as Headers).get === "function" ? (h as Headers) : undefined;
}

function holder(h: Holder): string {
  const [e, ...more] = Object.entries(h);
  if (!e || more.length || e[1] === "" || e[1] === undefined || e[1] === null) throw new PaymentsError("name one kind and id, such as { firm: 12 }", 422);
  return `${e[0]}:${e[1]}`;
}

function asker(who: Visitor | Holder) {
  const h = headersOf(who);
  if (!h) return { for: holder(who as Holder) };
  return { host: h.get("x-tiffin-host") ?? h.get("host") ?? undefined, cookie: h.get("cookie") ?? undefined, authorization: h.get("authorization") ?? undefined };
}

const pause = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function ask<T>(path: string, body: unknown): Promise<T> {
  const url = env("TIFFIN_PAYMENTS_URL");
  if (!url) throw new PaymentsError("payments are not set up: add services.payments to tiffin.config.ts, apply it and deploy", 500);
  let last = "";
  // A box that restarts is back in a moment.
  for (const wait of [0, 200, 600, 1200]) {
    if (wait) await pause(wait);
    try {
      const r = await fetch(`${url}/${path}`, {
        method: "POST",
        headers: { "content-type": "application/json", authorization: `Bearer ${env("TIFFIN_PAYMENTS_KEY")}` },
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(path === "access" ? 5000 : 25000),
      });
      if (r.ok) return (await r.json()) as T;
      const said = ((await r.json().catch(() => ({}))) as { error?: string }).error ?? `the box answered ${r.status}`;
      if (r.status < 500) throw new PaymentsError(said, r.status);
      last = said;
      if (path !== "access" && said !== "starting") break; // it tried already
    } catch (e) {
      if (e instanceof PaymentsError) throw e;
      last = e instanceof Error ? e.message : String(e);
    }
  }
  throw new PaymentsUnavailable(`payments can't answer now: ${last}`);
}

// `bun dev`, and preview deployments, which get none of the project's keys.
const dev = () => !env("TIFFIN_PAYMENTS_URL") && (env("NODE_ENV") !== "production" || !!env("TIFFIN_PREVIEW"));

// One question per request, however many places ask. And while the box can't
// answer, a yes from the last ten minutes still counts.
const asked = new WeakMap<object, Promise<Grant[]>>();
const kept = new Map<string, { at: number; open: Grant[] }>();
const KEPT_MS = 10 * 60_000;
const KEPT_MOST = 5000;

const current = (g: Grant, now = Date.now()) => !g.until || g.renews || Date.parse(g.until) > now;

/** Everything that is open to the visitor, or to a holder. */
export function access(who: Visitor | Holder): Promise<Grant[]> {
  if (dev()) {
    const names = (env("TIFFIN_PAYMENTS_DEV") ?? "").split(",").map((s) => s.trim()).filter(Boolean);
    return Promise.resolve(names.map((name) => ({ name, offer: name, order: "dev", quantity: 1 })));
  }
  const memo = headersOf(who);
  const had = memo && asked.get(memo);
  if (had) return had;
  const body = asker(who);
  const key = JSON.stringify(body);
  const p = ask<{ open: Grant[] }>("access", body).then(
    ({ open }) => {
      kept.delete(key);
      if (open.length) {
        kept.set(key, { at: Date.now(), open });
        if (kept.size > KEPT_MOST) kept.delete(kept.keys().next().value!);
      }
      return open;
    },
    (e) => {
      const k = kept.get(key);
      if (e instanceof PaymentsUnavailable && k && Date.now() - k.at < KEPT_MS) return k.open.filter((g) => current(g));
      throw e;
    },
  );
  if (memo) {
    asked.set(memo, p);
    p.catch(() => asked.delete(memo));
  }
  return p;
}

/** Whether what an offer gives is open: `hasPaid(request, "pack")`, `hasPaid({ firm: 12 }, "pro")`. */
export async function hasPaid(who: Visitor | Holder, name: string): Promise<boolean> {
  return (await access(who)).some((g) => g.name === name);
}

/** Starts a checkout from your own code. Send the buyer to `url`. */
export function checkout(visitor: Visitor, offer: string, options: CheckoutOptions = {}): Promise<Checkout> {
  const { for: who, ...terms } = options;
  const from = asker(visitor);
  if (!("host" in from)) throw new PaymentsError("checkout takes the visitor's request first; say who it is for in options.for", 422);
  return ask("checkout", { ...from, ...terms, offer, ...(who ? { for: holder(who) } : {}) });
}

/** Stripe's page to change the card, see invoices, switch plans or cancel. */
export function manage(visitor: Visitor, options: { for?: Holder; back?: string } = {}): Promise<{ url: string }> {
  return ask("manage", { ...asker(visitor), back: options.back, ...(options.for ? { for: holder(options.for) } : {}) });
}

/** What the box tells your notify path. */
export interface Sale {
  /** The same each time this notice is delivered: act on it once. */
  id: string;
  /** paid: a sale. changed: something about it did, and it is still open. ended: what it opened is closed. */
  event: "paid" | "changed" | "ended";
  reason?: "refund" | "dispute" | "cancel" | "payment" | "plan" | "renewal" | "time" | "hand";
  order: string;
  /** Goes up with every notice about an order: ignore one lower than the last you saw. */
  version: number;
  offer: string;
  gives: string[];
  /** Who it is for, as "firm:12" or "user:<id>". */
  for?: string;
  email?: string;
  ref?: string;
  quantity: number;
  /** In the currency's smallest unit. */
  total: number;
  refunded: number;
  currency?: string;
  /** false: a sale in Stripe's test mode. */
  live: boolean;
  until?: string;
  open: boolean;
  at: string;
}

/**
 * Reads a sale the box posted to `payments.notify`, or null when it is not
 * from the box (answer 401). Answer 2xx once it is written down; anything else
 * is sent again later.
 *
 * ```ts
 * export async function POST(request: Request) {
 *   const sale = await verifySale(request);
 *   if (!sale) return new Response(null, { status: 401 });
 *   if (sale.event === "paid" && sale.offer === "credits") await addCredits(sale.for, sale.quantity, sale.id);
 *   return new Response(null, { status: 204 });
 * }
 * ```
 */
export async function verifySale(request: Request, secret = env("TIFFIN_QUEUE_SIGNING_SECRET") ?? ""): Promise<Sale | null> {
  const call = secret ? await verifyRequest<Sale>(request, secret) : null;
  return call?.payload && typeof call.payload.order === "string" && call.payload.id?.startsWith("sale_") ? call.payload : null;
}
