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
/** What the site asked for can't be done: a topic that isn't there, a wrong address. */
export declare class MailroomError extends Error {
    readonly status: number;
    name: string;
    constructor(message: string, status: number);
}
/** The box could not take it now. Safe to ask again: nothing happens twice. */
export declare class MailroomUnavailable extends Error {
    name: string;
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
/**
 * Signs somebody up. "confirm": they get an email with a button and join when
 * they press it. "joined": they are on the list. With the visitor's request it
 * counts in Analytics as a signup of their visit.
 */
export declare function subscribe(who: Signup, from?: {
    request?: Request;
}): Promise<{
    state: "confirm" | "joined";
    person: string;
}>;
/** Takes somebody off a topic, or without one off every email they can say no to. */
export declare function unsubscribe(who: {
    email: string;
    topic?: string;
}): Promise<void>;
/**
 * Deletes somebody for good: what they agreed to, what they got, and what was
 * planned. For when they delete their account with you. They can sign up again.
 */
export declare function forget(who: {
    email: string;
}): Promise<void>;
/** Plans an email of your own, or moves it. "sent" and the like: it had left already. */
export declare function schedule(email: Scheduled): Promise<{
    state: string;
    at: string;
}>;
/** Takes back an email that has not left. */
export declare function cancel(email: {
    send: string;
    key: string;
    email: string;
}): Promise<{
    canceled: boolean;
}>;
/** An email the box is about to send, and to whom. */
export interface Mail {
    /** The same each time this email is asked for. */
    id: string;
    /** Its key in `mailroom.emails`. */
    email: string;
    to: {
        id: string;
        email: string;
        name?: string;
    };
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
} & ({
    words: string;
} | {
    react: ReactElement;
} | {
    html: string;
    text?: string;
} | {
    text: string;
});
type Answer = Letter | {
    skip: string;
} | null | undefined;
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
export declare function letters(all: Record<string, (mail: Mail) => Answer | Promise<Answer>>): (request: Request) => Promise<Response>;
export {};
