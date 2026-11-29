/** One webhook event, as the box delivers it. */
export interface HookEvent<T = unknown> {
    /** The inbox's id for the event, e.g. hook_42. */
    id: string;
    /** The source it came in on: a shared source's name, or <project>.<hook>. */
    source: string;
    /** How its signature was checked. */
    provider: "stripe" | "standard" | "github" | "hmac";
    /** The sender's own event id (Stripe's evt_..., webhook-id, X-GitHub-Delivery). */
    eventId: string;
    /** The event's type (Stripe's type, a Standard Webhooks type, GitHub's event with .action). */
    type: string;
    receivedAt: string;
    /** How the event found your project. */
    routing: {
        key: string;
        via: string;
    };
    /** The event's body, as the sender sent it. */
    event: T;
}
/**
 * Checks a hook delivery's Tiffin-Signature and returns its event, or null
 * when the signature is missing, wrong or stale, the body is too large, or
 * the call is not a hook delivery (answer 401).
 */
export declare function verifyHook<T = unknown>(req: Request, secret: string, toleranceSeconds?: number): Promise<HookEvent<T> | null>;
