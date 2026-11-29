/**
 * `@shiptiffin/sdk/hooks`: read a webhook event your box delivered.
 *
 * The box takes webhooks at `/_tiffin/hooks/<source>`, checks the sender's
 * signature, stores each event once and delivers the ones routed to your
 * project as a job on the `_hooks` queue: POSTed to the hook's path, signed
 * with your project's signing secret like any job, retried until you answer
 * 2xx. Answer 489 to stop retrying.
 *
 * ```ts
 * import { verifyHook } from "@shiptiffin/sdk/hooks";
 *
 * export async function POST(req: Request) {
 *   const hook = await verifyHook(req, process.env.TIFFIN_QUEUE_SIGNING_SECRET!);
 *   if (!hook) return new Response("bad signature", { status: 401 });
 *   if (hook.type === "checkout.session.completed") await fulfil(hook.event);
 *   return new Response(null, { status: 204 });
 * }
 * ```
 *
 * Delivery is at least once: an event's `id` stays the same on every retry
 * and replay, so use it to skip duplicates.
 */
import { MAX_CALL_BYTES, verifyRequest } from "./verify.js";
/**
 * Checks a hook delivery's Tiffin-Signature and returns its event, or null
 * when the signature is missing, wrong or stale, the body is too large, or
 * the call is not a hook delivery (answer 401).
 */
export async function verifyHook(req, secret, toleranceSeconds = 300) {
    const call = await verifyRequest(req, secret, toleranceSeconds, MAX_CALL_BYTES);
    if (!call || call.queue !== "_hooks" || !call.payload || typeof call.payload.id !== "string")
        return null;
    return call.payload;
}
