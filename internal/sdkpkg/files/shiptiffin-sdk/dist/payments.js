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
import { verifyRequest } from "./verify.js";
/** The box could not say. Show "please try again", never "please pay". */
export class PaymentsUnavailable extends Error {
    name = "PaymentsUnavailable";
}
/** What the site asked for can't be done: a wrong offer, a missing amount. */
export class PaymentsError extends Error {
    status;
    name = "PaymentsError";
    constructor(message, status) {
        super(message);
        this.status = status;
    }
}
const env = (k) => globalThis.process?.env[k];
function headersOf(who) {
    if (typeof who.get === "function")
        return who;
    const h = who.headers;
    return h && typeof h.get === "function" ? h : undefined;
}
function holder(h) {
    const [e, ...more] = Object.entries(h);
    if (!e || more.length || e[1] === "" || e[1] === undefined || e[1] === null)
        throw new PaymentsError("name one kind and id, such as { firm: 12 }", 422);
    return `${e[0]}:${e[1]}`;
}
function asker(who) {
    const h = headersOf(who);
    if (!h)
        return { for: holder(who) };
    return { host: h.get("x-tiffin-host") ?? h.get("host") ?? undefined, cookie: h.get("cookie") ?? undefined, authorization: h.get("authorization") ?? undefined };
}
const pause = (ms) => new Promise((r) => setTimeout(r, ms));
async function ask(path, body) {
    const url = env("TIFFIN_PAYMENTS_URL");
    if (!url)
        throw new PaymentsError("payments are not set up: add services.payments to tiffin.config.ts, apply it and deploy", 500);
    let last = "";
    // A box that restarts is back in a moment.
    for (const wait of [0, 200, 600, 1200]) {
        if (wait)
            await pause(wait);
        try {
            const r = await fetch(`${url}/${path}`, {
                method: "POST",
                headers: { "content-type": "application/json", authorization: `Bearer ${env("TIFFIN_PAYMENTS_KEY")}` },
                body: JSON.stringify(body),
                signal: AbortSignal.timeout(path === "access" ? 5000 : 25000),
            });
            if (r.ok)
                return (await r.json());
            const said = (await r.json().catch(() => ({}))).error ?? `the box answered ${r.status}`;
            if (r.status < 500)
                throw new PaymentsError(said, r.status);
            last = said;
            if (path !== "access" && said !== "starting")
                break; // it tried already
        }
        catch (e) {
            if (e instanceof PaymentsError)
                throw e;
            last = e instanceof Error ? e.message : String(e);
        }
    }
    throw new PaymentsUnavailable(`payments can't answer now: ${last}`);
}
// `bun dev`, and preview deployments, which get none of the project's keys.
const dev = () => !env("TIFFIN_PAYMENTS_URL") && (env("NODE_ENV") !== "production" || !!env("TIFFIN_PREVIEW"));
// One question per request, however many places ask. And while the box can't
// answer, a yes from the last ten minutes still counts.
const asked = new WeakMap();
const kept = new Map();
const KEPT_MS = 10 * 60_000;
const KEPT_MOST = 5000;
const current = (g, now = Date.now()) => !g.until || g.renews || Date.parse(g.until) > now;
/** Everything that is open to the visitor, or to a holder. */
export function access(who) {
    if (dev()) {
        const names = (env("TIFFIN_PAYMENTS_DEV") ?? "").split(",").map((s) => s.trim()).filter(Boolean);
        return Promise.resolve(names.map((name) => ({ name, offer: name, order: "dev", quantity: 1 })));
    }
    const memo = headersOf(who);
    const had = memo && asked.get(memo);
    if (had)
        return had;
    const body = asker(who);
    const key = JSON.stringify(body);
    const p = ask("access", body).then(({ open }) => {
        kept.delete(key);
        if (open.length) {
            kept.set(key, { at: Date.now(), open });
            if (kept.size > KEPT_MOST)
                kept.delete(kept.keys().next().value);
        }
        return open;
    }, (e) => {
        const k = kept.get(key);
        if (e instanceof PaymentsUnavailable && k && Date.now() - k.at < KEPT_MS)
            return k.open.filter((g) => current(g));
        throw e;
    });
    if (memo) {
        asked.set(memo, p);
        p.catch(() => asked.delete(memo));
    }
    return p;
}
/** Whether what an offer gives is open: `hasPaid(request, "pack")`, `hasPaid({ firm: 12 }, "pro")`. */
export async function hasPaid(who, name) {
    return (await access(who)).some((g) => g.name === name);
}
/** Starts a checkout from your own code. Send the buyer to `url`. */
export function checkout(visitor, offer, options = {}) {
    const { for: who, ...terms } = options;
    const from = asker(visitor);
    if (!("host" in from))
        throw new PaymentsError("checkout takes the visitor's request first; say who it is for in options.for", 422);
    return ask("checkout", { ...from, ...terms, offer, ...(who ? { for: holder(who) } : {}) });
}
/** Stripe's page to change the card, see invoices, switch plans or cancel. */
export function manage(visitor, options = {}) {
    return ask("manage", { ...asker(visitor), back: options.back, ...(options.for ? { for: holder(options.for) } : {}) });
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
export async function verifySale(request, secret = env("TIFFIN_QUEUE_SIGNING_SECRET") ?? "") {
    const call = secret ? await verifyRequest(request, secret) : null;
    return call?.payload && typeof call.payload.order === "string" && call.payload.id?.startsWith("sale_") ? call.payload : null;
}
