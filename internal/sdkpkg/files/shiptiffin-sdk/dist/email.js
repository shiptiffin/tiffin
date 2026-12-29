/** Renders a react-email component to an HTML (or plain-text) string. */
export async function render(element, options) {
    let mod;
    try {
        mod = (await import("@react-email/render"));
    }
    catch {
        throw new Error("render() needs @react-email/render: bun add @react-email/render react react-dom");
    }
    return await mod.render(element, options);
}
function list(v) {
    if (v === undefined)
        return [];
    return Array.isArray(v) ? v : [v];
}
/** Sends a message through the box (or captures it in the dev inbox). */
export async function send(msg, options) {
    const env = options?.env ?? process.env;
    const url = options?.smtpUrl ?? env.SMTP_URL;
    if (!url) {
        throw new Error("SMTP_URL is not set: add services.email to tiffin.config.ts (the box then sets it for every app), or pass smtpUrl");
    }
    const from = msg.from ?? env.EMAIL_FROM;
    if (!from)
        throw new Error("no from address: pass from, or set EMAIL_FROM");
    if (list(msg.to).length === 0)
        throw new Error("to: at least one recipient is required");
    let { html, text } = msg;
    if (msg.react) {
        html ??= await render(msg.react);
        text ??= await render(msg.react, { plainText: true });
    }
    let { headers } = msg;
    if (msg.words !== undefined) {
        if (html || text)
            throw new Error("words are laid out by the box: leave out html, text and react");
        if (!msg.words.trim())
            throw new Error("words: say something");
        if (!env.TIFFIN_EMAIL_WORDS)
            throw new Error("this box can't lay out words yet: update Tiffin and deploy the app again, or send react, html or text");
        text = msg.words;
        const values = Object.fromEntries(Object.entries(msg.values ?? {}).map(([k, v]) => [k, String(v)]));
        headers = { ...headers, "X-Tiffin-Words": Buffer.from(JSON.stringify(values)).toString("base64").replace(/.{70}(?=.)/g, "$& ") };
    }
    else if (msg.values) {
        throw new Error("values fill in words: send those, or fill them in yourself");
    }
    if (!html && !text)
        throw new Error("send words, html, text or react");
    if (headers)
        msg = { ...msg, headers };
    const nodemailer = await import("nodemailer");
    const until = Date.now() + (options?.retryFor ?? 30_000);
    for (let wait = 250;; wait = Math.min(wait * 2, 4000)) {
        const transport = nodemailer.createTransport(url);
        try {
            return await submit(transport, msg, from, html, text);
        }
        catch (err) {
            if (!unreached(err) || Date.now() + wait > until)
                throw err;
            await new Promise((r) => setTimeout(r, wait));
        }
        finally {
            transport.close();
        }
    }
}
/**
 * Whether the server surely never took the message: the connection was
 * refused (nothing listens: the box's mail server is restarting), or the
 * server greeted with 421 (not available now). A connection that drops
 * later is not tried again, even before an answer: the message may have
 * arrived, and a second try could send it twice.
 */
function unreached(err) {
    const e = err;
    return (e.code === "ESOCKET" && /\bECONNREFUSED\b/.test(e.message ?? "")) || (e.responseCode === 421 && e.command === "CONN");
}
async function submit(transport, msg, from, html, text) {
    const info = await transport.sendMail({
        from,
        to: list(msg.to),
        cc: list(msg.cc),
        bcc: list(msg.bcc),
        ...(msg.replyTo ? { replyTo: msg.replyTo } : {}),
        subject: msg.subject,
        ...(html ? { html } : {}),
        ...(text ? { text } : {}),
        ...(msg.headers ? { headers: msg.headers } : {}),
        attachments: (msg.attachments ?? []).map((a) => ({
            filename: a.filename,
            content: typeof a.content === "string" ? a.content : Buffer.from(a.content),
            ...(a.contentType ? { contentType: a.contentType } : {}),
        })),
    });
    const addr = (x) => (typeof x === "string" ? x : x.address);
    return {
        messageId: info.messageId,
        accepted: (info.accepted ?? []).map(addr),
        rejected: (info.rejected ?? []).map(addr),
        response: info.response,
    };
}
