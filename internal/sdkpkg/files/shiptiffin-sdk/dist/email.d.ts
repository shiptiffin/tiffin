/**
 * `@shiptiffin/sdk/email`: send transactional email from an app on the box.
 *
 * ```tsx
 * import { send, render } from "@shiptiffin/sdk/email";
 * import { WelcomeEmail } from "./emails/welcome";
 *
 * await send({ to: user.email, subject: "Welcome!", react: <WelcomeEmail name={user.name} /> });
 * await send({ to: "ops@example.com", subject: "Report", text: "All good." });
 * await send({
 *   to: user.email,
 *   subject: "Your code: {code}",
 *   words: "Your code is **{code}**.\n\n[Open your account](/account)",  // the box lays it out in your colors
 *   values: { code },
 * });
 * const html = await render(<WelcomeEmail name="Ada" />);   // HTML string
 * ```
 *
 * Mail goes to the box's own SMTP server (SMTP_URL, credentials per
 * project, set for every app). Until the box owner configures a relay, and
 * always for previews, the box captures it in the dev inbox (dashboard, or
 * `tiffin email messages list <project>`) instead of delivering it, so
 * development never emails real people.
 *
 * `react` needs `@react-email/render` (and react) installed in your app;
 * sending needs nothing extra beyond this package.
 */
import type { ReactElement } from "react";
export type Env = Record<string, string | undefined>;
export interface Attachment {
    filename: string;
    content: string | Uint8Array | ArrayBuffer;
    contentType?: string;
}
export interface EmailMessage {
    to: string | string[];
    subject: string;
    /** A react-email component; rendered to HTML and a plain-text alternative. */
    react?: ReactElement;
    html?: string;
    text?: string;
    /**
     * Instead of react, html and text: plain words that the box lays out with your
     * name and color. Paragraphs, **bold**, lists, {name|there}, and
     * [A button](/path) alone in its paragraph.
     */
    words?: string;
    /** What fills {name} in the words and the subject. It can't become a link, whoever typed it. */
    values?: Record<string, string | number>;
    /** Default: EMAIL_FROM, the project's address (e.g. shop@<box domain>). */
    from?: string;
    cc?: string | string[];
    bcc?: string | string[];
    replyTo?: string;
    headers?: Record<string, string>;
    attachments?: Attachment[];
}
export interface SendResult {
    /** The Message-ID header of the sent message. */
    messageId: string;
    /** Recipients the box accepted. */
    accepted: string[];
    /** Recipients refused, e.g. because they are on the suppression list. */
    rejected: string[];
    /** The server's reply. */
    response: string;
}
export interface SendOptions {
    /** smtp://user:pass@host:port; default process.env.SMTP_URL. */
    smtpUrl?: string;
    env?: Env;
    /**
     * How long to keep trying, in milliseconds, while the box's mail server
     * can't be reached (it restarts for a few seconds when Tiffin updates).
     * Only a refused connection is tried again (nothing was sent), so a
     * message is never sent twice. Default 30000; 0 tries once.
     */
    retryFor?: number;
}
export interface RenderOptions {
    /** Render plain text instead of HTML. */
    plainText?: boolean;
    /** Pretty-print the HTML. */
    pretty?: boolean;
}
/** Renders a react-email component to an HTML (or plain-text) string. */
export declare function render(element: ReactElement, options?: RenderOptions): Promise<string>;
/** Sends a message through the box (or captures it in the dev inbox). */
export declare function send(msg: EmailMessage, options?: SendOptions): Promise<SendResult>;
