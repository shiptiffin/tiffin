import { clientIP } from "./analytics.js";
import { render } from "./email.js";
import { readSigned, verifySignature } from "./verify.js";
/** What the site asked for can't be done: a topic that isn't there, a wrong address. */
export class MailroomError extends Error {
    status;
    name = "MailroomError";
    constructor(message, status) {
        super(message);
        this.status = status;
    }
}
/** The box could not take it now. Safe to ask again: nothing happens twice. */
export class MailroomUnavailable extends Error {
    name = "MailroomUnavailable";
}
const env = (k) => globalThis.process?.env[k];
/** Whose visit it is, unless their browser asked not to be counted. */
function visitor(r) {
    const [ip, ua] = r ? [clientIP(r), r.headers.get("user-agent")] : [];
    if (!r || !ip || !ua || r.headers.get("sec-gpc") === "1" || r.headers.get("dnt") === "1")
        return undefined;
    if (/(?:^|;\s*)tiffin_consent=no(?:;|$)/.test(r.headers.get("cookie") ?? ""))
        return undefined;
    return { ip, ua };
}
const pause = (ms) => new Promise((r) => setTimeout(r, ms));
async function ask(path, body, dev) {
    const url = env("TIFFIN_MAILROOM_URL");
    if (!url) {
        if (env("NODE_ENV") === "production" && !env("TIFFIN_PREVIEW"))
            throw new MailroomError("the mailroom is not set up: add services.mailroom to tiffin.config.ts, apply it and deploy", 500);
        console.info(`mailroom: ${path}, not done here`); // no addresses in a log
        return dev;
    }
    let last = "";
    // A box that restarts is back in a moment, and asking twice does nothing twice.
    for (const wait of [0, 300, 1000, 2500]) {
        if (wait)
            await pause(wait);
        try {
            const r = await fetch(`${url}/${path}`, {
                method: "POST",
                headers: { "content-type": "application/json", authorization: `Bearer ${env("TIFFIN_MAILROOM_KEY")}` },
                body: JSON.stringify(body),
                signal: AbortSignal.timeout(10_000),
            });
            if (r.ok)
                return (await r.json());
            last = (await r.json().catch(() => ({}))).error ?? `the box answered ${r.status}`;
            if (r.status < 500)
                throw new MailroomError(last, r.status);
        }
        catch (e) {
            if (e instanceof MailroomError)
                throw e;
            last = e instanceof Error ? e.message : String(e);
        }
    }
    throw new MailroomUnavailable(`the mailroom can't answer now: ${last}`);
}
/**
 * Signs somebody up. "confirm": they get an email with a button and join when
 * they press it. "joined": they are on the list. With the visitor's request it
 * counts in Analytics as a signup of their visit.
 */
export function subscribe(who, from = {}) {
    return ask("subscribe", { ...who, visitor: visitor(from.request) }, { state: who.confirmed ? "joined" : "confirm", person: "dev" });
}
/** Takes somebody off a topic, or without one off every email they can say no to. */
export async function unsubscribe(who) {
    await ask("unsubscribe", who, {});
}
/**
 * Deletes somebody for good: what they agreed to, what they got, and what was
 * planned. For when they delete their account with you. They can sign up again.
 */
export async function forget(who) {
    await ask("forget", who, {});
}
/** Plans an email of your own, or moves it. "sent" and the like: it had left already. */
export function schedule(email) {
    return ask("schedule", email, { state: "planned", at: new Date(email.at ?? Date.now()).toISOString() });
}
/** Takes back an email that has not left. */
export function cancel(email) {
    return ask("cancel", email, { canceled: true });
}
/**
 * The route behind `mailroom.write`: it writes the emails without words of
 * their own in tiffin.config.ts, one person at a time, right before each leaves.
 *
 * ```tsx
 * export const POST = letters({
 *   weak: async ({ to }) => {
 *     const topics = await weakTopics(to.email);
 *     if (!topics.length) return { skip: "nothing to practise" };
 *     return { subject: `${topics[0]} again?`, words: `You missed ${topics.length} topics.\n\n[Practise them](/practice)` };
 *   },
 *   welcome: ({ to }) => ({ subject: "Welcome", react: <Welcome name={to.name} /> }),
 * });
 * ```
 *
 * The way out and your postal address go under all of them. Nothing (or
 * `skip`) sends no email; an error is tried again later.
 */
export function letters(all) {
    const no = (error, status) => Response.json({ error }, { status });
    return async (request) => {
        const secret = env("TIFFIN_QUEUE_SIGNING_SECRET") ?? "";
        const body = secret ? await readSigned(request, 1 << 20) : null;
        if (typeof body !== "string" || !verifySignature(secret, request.headers.get("tiffin-signature"), body))
            return no("this answers the box only", 401);
        const mail = JSON.parse(body);
        if (mail.type !== "email")
            return no("not a question about an email", 400);
        const write = Object.hasOwn(all, mail.email) ? all[mail.email] : undefined;
        if (!write)
            return no(`letters() has nothing called ${mail.email}`, 404);
        const said = await write(mail);
        if (!said)
            return Response.json({ skip: "The site had nothing to say." });
        if (!("react" in said))
            return Response.json(said);
        const { react, ...rest } = said;
        return Response.json({ ...rest, html: await render(react), text: await render(react, { plainText: true }) });
    };
}
