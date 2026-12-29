/** A visitor's request, or its headers. */
export type Visitor = Headers | {
    headers: Headers;
};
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
export declare class PaymentsUnavailable extends Error {
    name: string;
}
/** What the site asked for can't be done: a wrong offer, a missing amount. */
export declare class PaymentsError extends Error {
    readonly status: number;
    name: string;
    constructor(message: string, status: number);
}
/** Everything that is open to the visitor, or to a holder. */
export declare function access(who: Visitor | Holder): Promise<Grant[]>;
/** Whether what an offer gives is open: `hasPaid(request, "pack")`, `hasPaid({ firm: 12 }, "pro")`. */
export declare function hasPaid(who: Visitor | Holder, name: string): Promise<boolean>;
/** Starts a checkout from your own code. Send the buyer to `url`. */
export declare function checkout(visitor: Visitor, offer: string, options?: CheckoutOptions): Promise<Checkout>;
/** Stripe's page to change the card, see invoices, switch plans or cancel. */
export declare function manage(visitor: Visitor, options?: {
    for?: Holder;
    back?: string;
}): Promise<{
    url: string;
}>;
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
export declare function verifySale(request: Request, secret?: string): Promise<Sale | null>;
