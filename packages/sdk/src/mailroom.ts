/**
 * `@shiptiffin/sdk/mailroom`: the people who sign up on your site, and the
 * emails they can say no to.
 *
 * Say what people sign up for and which emails go out by themselves in
 * tiffin.config.ts (`services.mailroom`). A plain form signs somebody up, with
 * no code of yours:
 *
 * ```html
 * <form method="post" action="/_tiffin/mail/tips"><input type="email" name="email" required><button>Get the tips</button></form>
 * ```
 *
 * From your own code:
 *
 * ```ts
 * import { subscribe, schedule } from "@shiptiffin/sdk/mailroom";
 *
 * await subscribe({ email, topic: "tips" });                            // asks them to confirm
 * await schedule({ send: "reminder", key: `booking-${id}`, email, at });  // an email with app: true
 * ```
 *
 * The box asks people to confirm, puts the way out in every email, never
 * writes to somebody who left, and sends at a pace. What a person must get,
 * such as a receipt or a sign-in link, goes through `@shiptiffin/sdk/email`.
 *
 * Without a box (`bun dev`) and in previews nothing is kept or sent; the
 * console says what would have been.
 */
import type { ReactElement } from "react";
import { clientIP } from "./analytics";
import { render } from "./email";
import { readSigned, verifySignature } from "./verify";

/** What the site asked for can't be done: a topic that isn't there, a wrong address. */
export class MailroomError extends Error {
  override name = "MailroomError";
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

/** The box could not take it now. Safe to ask again: nothing happens twice. */
export class MailroomUnavailable extends Error {
  override name = "MailroomUnavailable";
}

export interface Signup {
  email: string;
  /** What they sign up for, a key of `mailroom.topics`. May be left out when there is one. */
  topic?: string;
  name?: string;
  /** The topic's other fields, its `asks`: `{ exam: "2027-03-01" }`. */
  about?: Record<string, string | number>;
  /**
   * They need no email to confirm: you know the address is theirs and that they
   * asked, such as a signed-in account that ticked a box.
   */
  confirmed?: boolean;
  /** The path of the page they signed up on. */
  page?: string;
}

export interface Scheduled {
  /** Which email, a key of `mailroom.emails` with `app: true`. */
  send: string;
  /** What it is about, such as `booking-42`. The same key again moves the email instead of adding one. */
  key: string;
  email: string;
  name?: string;
  /** When. Default: now. */
  at?: Date | string;
  /** For the words, as {title}, and for your write path. */
  data?: Record<string, unknown>;
}

const env = (k: string) => (globalThis as { process?: { env: Record<string, string | undefined> } }).process?.env[k];
/** Whose visit it is, unless their browser asked not to be counted. */
function visitor(r?: Request): { ip: string; ua: string } | undefined {
  const [ip, ua] = r ? [clientIP(r), r.headers.get("user-agent")] : [];
  if (!r || !ip || !ua || r.headers.get("sec-gpc") === "1" || r.headers.get("dnt") === "1") return undefined;
  if (/(?:^|;\s*)tiffin_consent=no(?:;|$)/.test(r.headers.get("cookie") ?? "")) return undefined;
  return { ip, ua };
}
const pause = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function ask<T>(path: string, body: object, dev: T): Promise<T> {
  const url = env("TIFFIN_MAILROOM_URL");
  if (!url) {
    if (env("NODE_ENV") === "production" && !env("TIFFIN_PREVIEW")) throw new MailroomError("the mailroom is not set up: add services.mailroom to tiffin.config.ts, apply it and deploy", 500);
    console.info(`mailroom: ${path}, not done here`); // no addresses in a log
    return dev;
  }
  let last = "";
  // A box that restarts is back in a moment, and asking twice does nothing twice.
  for (const wait of [0, 300, 1000, 2500]) {
    if (wait) await pause(wait);
    try {
      const r = await fetch(`${url}/${path}`, {
        method: "POST",
        headers: { "content-type": "application/json", authorization: `Bearer ${env("TIFFIN_MAILROOM_KEY")}` },
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(10_000),
      });
      if (r.ok) return (await r.json()) as T;
      last = ((await r.json().catch(() => ({}))) as { error?: string }).error ?? `the box answered ${r.status}`;
      if (r.status < 500) throw new MailroomError(last, r.status);
    } catch (e) {
      if (e instanceof MailroomError) throw e;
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
export function subscribe(who: Signup, from: { request?: Request } = {}): Promise<{ state: "confirm" | "joined"; person: string }> {
  return ask("subscribe", { ...who, visitor: visitor(from.request) }, { state: who.confirmed ? "joined" : "confirm", person: "dev" });
}

/** Takes somebody off a topic, or without one off every email they can say no to. */
export async function unsubscribe(who: { email: string; topic?: string }): Promise<void> {
  await ask("unsubscribe", who, {});
}

/**
 * Deletes somebody for good: what they agreed to, what they got, and what was
 * planned. For when they delete their account with you. They can sign up again.
 */
export async function forget(who: { email: string }): Promise<void> {
  await ask("forget", who, {});
}

/** Plans an email of your own, or moves it. "sent" and the like: it had left already. */
export function schedule(email: Scheduled): Promise<{ state: string; at: string }> {
  return ask("schedule", email, { state: "planned", at: new Date(email.at ?? Date.now()).toISOString() });
}

/** Takes back an email that has not left. */
export function cancel(email: { send: string; key: string; email: string }): Promise<{ canceled: boolean }> {
  return ask("cancel", email, { canceled: true });
}

/** An email the box is about to send, and to whom. */
export interface Mail {
  /** The same each time this email is asked for. */
  id: string;
  /** Its key in `mailroom.emails`. */
  email: string;
  to: { id: string; email: string; name?: string };
  /** What they told the topic's form. */
  facts: Record<string, string>;
  /** The offer they bought, left or have, and the order. */
  offer?: string;
  order?: string;
  /** The day what they have ends, 2027-03-01. */
  until?: string;
  /** What `schedule` was given. */
  data?: Record<string, any>;
  /** The owner is looking at it, about somebody made up. */
  preview?: boolean;
}

/** What an email says. */
export type Letter = {
  subject: string;
  /** The line an inbox shows after the subject. */
  preview?: string;
} & (
  | { /** Plain words the box lays out: paragraphs, **bold**, lists, `[A button](/path)` alone in its paragraph. */ words: string }
  | { /** Your own React Email component. */ react: ReactElement }
  | { /** Your own HTML, and the same as text. */ html: string; text?: string }
  | { text: string }
);

type Answer = Letter | { skip: string } | null | undefined;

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
export function letters(all: Record<string, (mail: Mail) => Answer | Promise<Answer>>): (request: Request) => Promise<Response> {
  const no = (error: string, status: number) => Response.json({ error }, { status });
  return async (request) => {
    const secret = env("TIFFIN_QUEUE_SIGNING_SECRET") ?? "";
    const body = secret ? await readSigned(request, 1 << 20) : null;
    if (typeof body !== "string" || !verifySignature(secret, request.headers.get("tiffin-signature"), body)) return no("this answers the box only", 401);
    const mail = JSON.parse(body) as Mail & { type?: string };
    if (mail.type !== "email") return no("not a question about an email", 400);
    const write = Object.hasOwn(all, mail.email) ? all[mail.email] : undefined;
    if (!write) return no(`letters() has nothing called ${mail.email}`, 404);
    const said = await write(mail);
    if (!said) return Response.json({ skip: "The site had nothing to say." });
    if (!("react" in said)) return Response.json(said);
    const { react, ...rest } = said;
    return Response.json({ ...rest, html: await render(react), text: await render(react, { plainText: true }) });
  };
}
