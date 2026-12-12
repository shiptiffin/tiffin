import { beforeEach, describe, expect, test } from "bun:test";
import { checkCheckoutBox, offsiteSoon, OFFSITE_PENDING_SECONDS, renewable } from "./actions";
import { checkoutHandle, checkoutUrl, type CheckoutAttempt, type CheckoutBox, type CheckoutRepo, type Session } from "./checkout";
import { StripeError } from "./stripe";

// Stripe's idempotency as documented: a key's first request that ran is
// cached (answer or error) and replayed for the same parameters; other
// parameters with that key are refused (idempotency_error); a request
// refused as invalid never ran, so nothing is cached for it.
class FakeStripe {
  cache = new Map<string, { params: string; result?: Session; error?: StripeError }>();
  sessions: Session[] = [];
  calls = 0;
  down = false; // the request never reaches Stripe
  loseAnswer = false; // Stripe runs it; the answer is lost on the way back
  couponGone = false;
  refused: string | null = null; // a parameter Stripe no longer takes
  constructor(readonly clock: () => Date) {}
  async createCheckout(params: Record<string, unknown>, key: string): Promise<Session> {
    this.calls++;
    if (this.down) throw new Error("fetch failed");
    const json = JSON.stringify(params);
    const hit = this.cache.get(key);
    if (hit) {
      if (hit.params !== json) throw new StripeError("Keys for idempotent requests can only be used with the same parameters they were first used with.", 400, undefined, undefined, "idempotency_error");
      if (hit.error) throw hit.error;
      return hit.result!;
    }
    const now = Math.floor(this.clock().getTime() / 1000);
    if (Number(params.expires_at) < now + 30 * 60 - 5) throw new StripeError("expires_at must be at least 30 minutes from now", 400, "parameter_invalid_integer", "expires_at", "invalid_request_error");
    if (this.refused && this.refused in params) throw new StripeError(`The \`${this.refused}\` parameter is no longer supported`, 400, undefined, this.refused, "invalid_request_error");
    if (this.couponGone && params.discounts) {
      const error = new StripeError("This coupon has reached its maximum redemptions", 400, "coupon_expired", "discounts[0][coupon]", "invalid_request_error");
      this.cache.set(key, { params: json, error });
      throw error;
    }
    const n = this.sessions.length + 1;
    // As Stripe answers: a hosted session has a url, an embedded one a client secret and no url.
    const cs: Session =
      params.ui_mode === "embedded_page"
        ? { currency: "usd", amount_subtotal: 1900, total_details: { amount_discount: params.discounts ? 700 : 0 }, id: `cs_${n}`, url: null, client_secret: `cs_${n}_secret_x`, expires_at: Number(params.expires_at) }
        : { id: `cs_${n}`, url: `https://checkout.stripe.test/c/${n}`, expires_at: Number(params.expires_at) };
    this.sessions.push(cs);
    this.cache.set(key, { params: json, result: cs });
    if (this.loseAnswer) {
      this.loseAnswer = false;
      throw new Error("socket hang up");
    }
    return cs;
  }
}

class MemRepo implements CheckoutRepo {
  box: CheckoutBox & { checkout_session_id: string | null } = { id: "box_1", checkout_url: null, checkout_expires_at: null, checkout_attempt: null, checkout_session_id: null };
  failSave = false;
  async locked<T>(_id: string, fn: (b: CheckoutBox, save: (a: CheckoutAttempt) => Promise<void>) => Promise<T>): Promise<T> {
    let pending: CheckoutAttempt | null = null;
    const r = await fn(structuredClone(this.box), async (a) => {
      pending = structuredClone(a);
    });
    if (pending) this.box.checkout_attempt = pending; // committed with the transaction
    return r;
  }
  async saveSession(_id: string, attemptId: string, cs: Session, expires: Date) {
    if (this.failSave) {
      this.failSave = false;
      throw new Error("connection terminated");
    }
    if (this.box.checkout_attempt?.id !== attemptId) return;
    Object.assign(this.box, { checkout_session_id: cs.id, checkout_url: cs.url ?? null, checkout_expires_at: expires });
  }
}

let now: Date;
let stripe: FakeStripe;
let repo: MemRepo;
const clock = () => now;
const later = (min: number) => (now = new Date(now.getTime() + min * 60_000));
// Parameters as startCheckout builds them: expires_at follows the clock.
const build = async () => ({
  params: { mode: "subscription", line_items: [{ price: "price_1", quantity: 1 }], expires_at: Math.floor(now.getTime() / 1000) + 30 * 60, metadata: { box_id: "box_1" }, discounts: [{ coupon: "FOUNDING" }] },
  discounted: true,
});
const url = () => checkoutUrl(repo, stripe, "box_1", build, clock);

beforeEach(() => {
  now = new Date("2026-10-08T12:00:00Z");
  stripe = new FakeStripe(clock);
  repo = new MemRepo();
});

describe("Checkout retries", () => {
  test("Stripe made the session but its answer was lost: a retry minutes later gets that very session", async () => {
    stripe.loseAnswer = true;
    await expect(url()).rejects.toThrow("socket hang up");
    later(3);
    expect(await url()).toBe("https://checkout.stripe.test/c/1");
    expect(stripe.sessions.length).toBe(1);
    expect(repo.box.checkout_session_id).toBe("cs_1");
  });

  test("our database write after Stripe failed: the retry gets the same session, no second one", async () => {
    repo.failSave = true;
    await expect(url()).rejects.toThrow("connection terminated");
    later(1);
    expect(await url()).toBe("https://checkout.stripe.test/c/1");
    expect(stripe.sessions.length).toBe(1);
  });

  test("the request never reached Stripe: the retry sends a fresh expiry under a new key", async () => {
    stripe.down = true;
    await expect(url()).rejects.toThrow("fetch failed");
    const first = repo.box.checkout_attempt!;
    stripe.down = false;
    later(6); // past the 5-minute margin: Stripe refuses the saved expiry
    expect(await url()).toBe("https://checkout.stripe.test/c/1");
    expect(repo.box.checkout_attempt!.id).not.toBe(first.id);
    expect(stripe.sessions.length).toBe(1);
  });

  test("a stored session is handed out again (two tabs, one session); an expired one is replaced", async () => {
    const a = await url();
    expect(await url()).toBe(a);
    expect(stripe.calls).toBe(1);
    later(34);
    expect(await url()).not.toBe(a);
    expect(stripe.sessions.length).toBe(2);
  });

  test("a slow commit before Stripe still leaves the expiry at least 30 minutes away", async () => {
    // Every commit (the saved attempt) takes 20 seconds to reach Stripe.
    const locked = repo.locked.bind(repo);
    repo.locked = async (id, fn) => {
      const r = await locked(id, fn);
      later(20 / 60);
      return r;
    };
    expect(await url()).toBe("https://checkout.stripe.test/c/1");
    expect(stripe.calls).toBe(1);
    const exp = Number(repo.box.checkout_attempt!.params.expires_at);
    // The expiry was fixed when the attempt was made and is the one saved.
    expect(exp).toBe(Math.floor(new Date("2026-10-08T12:00:00Z").getTime() / 1000) + 35 * 60);
    // A retry two minutes later replays the same saved request, still valid at Stripe.
    repo.box.checkout_url = null;
    stripe.cache.clear();
    later(2);
    expect(await url()).toBe("https://checkout.stripe.test/c/2");
    expect(Number(repo.box.checkout_attempt!.params.expires_at)).toBe(exp);
  });

  test("a saved request Stripe now refuses (a parameter from before a deploy) is built again from the current parameters", async () => {
    // Saved by an earlier deploy, never sent (the request didn't reach Stripe).
    const stale = { ...(await build()).params, payment_method_types: ["card"], expires_at: Math.floor(now.getTime() / 1000) + 35 * 60 };
    repo.box.checkout_attempt = { id: "old", key: "checkout:box_1:old", params: stale, at: now.toISOString() };
    stripe.refused = "payment_method_types";
    later(1);
    expect(await url()).toBe("https://checkout.stripe.test/c/1");
    expect(repo.box.checkout_attempt!.id).not.toBe("old");
    expect(repo.box.checkout_attempt!.params.payment_method_types).toBeUndefined();
    // And the next click reuses the session rather than the refused request.
    expect(await url()).toBe("https://checkout.stripe.test/c/1");
    expect(stripe.sessions.length).toBe(1);
  });

  test("the founding coupon ran out between the check and the session: full price", async () => {
    stripe.couponGone = true;
    await url();
    expect(stripe.sessions.length).toBe(1);
    expect(repo.box.checkout_attempt!.params.discounts).toBeUndefined();
  });
});

// A new box pays inside /start, so the page (and the Hetzner key it holds
// in memory) is never left: an embedded session, which has no url.
describe("The payment form inside /start", () => {
  const embedded = async () => ({ ...(await build()), params: { ...(await build()).params, ui_mode: "embedded_page", redirect_on_completion: "never" } });
  const form = () => checkoutHandle(repo, stripe, "box_1", "embedded", embedded, clock);

  for (const reason of ["coupon loss", "request refusal"] as const) {
    test(`two tabs seeing the same ${reason} reuse one replacement and its quote`, async () => {
      const { params } = await embedded();
      repo.box.checkout_attempt = { id: "old", key: "checkout:box_1:old", params, at: now.toISOString(), track: true };
      if (reason === "coupon loss") stripe.couponGone = true;
      else {
        repo.box.checkout_attempt.params.legacy = true;
        stripe.refused = "legacy";
      }
      const load = (track: boolean) => checkoutHandle(repo, stripe, "box_1", "embedded", embedded, clock, { track });
      const create = stripe.createCheckout.bind(stripe);
      let other: Awaited<ReturnType<typeof load>> | undefined;
      let replacement: string | undefined;
      // The first call is in flight outside the row lock. Let another tab
      // finish replacing that same attempt before the first refusal arrives.
      stripe.createCheckout = async (p, key) => {
        stripe.createCheckout = create;
        other = await load(false);
        replacement = repo.box.checkout_attempt?.id;
        return create(p, key);
      };
      const current = await load(true);
      expect(current).toEqual(other);
      expect(current.founding).toBe(reason !== "coupon loss");
      expect(replacement).not.toBe("old");
      expect(repo.box.checkout_attempt?.id).toBe(replacement);
      expect(repo.box.checkout_attempt?.track).toBe(false);
      expect(stripe.sessions).toHaveLength(1);
    });
  }

  test("the replacement lock checks whether another tab has paid before retrying", async () => {
    let paid = false;
    stripe.createCheckout = async () => {
      paid = true;
      throw new StripeError("request refused", 400);
    };
    const check = () => { if (paid) throw new Error("already paid"); };
    await expect(checkoutHandle(repo, stripe, "box_1", "embedded", embedded, clock, { check })).rejects.toThrow("already paid");
  });

  test("an ambiguous coupon error does not replace a possibly completed request", async () => {
    let calls = 0;
    stripe.createCheckout = async () => {
      calls++;
      throw new StripeError("coupon service unavailable", 503);
    };
    await expect(form()).rejects.toThrow("coupon service unavailable");
    expect(calls).toBe(1);
    expect(repo.box.checkout_attempt?.params.discounts).toEqual([{ coupon: "FOUNDING" }]);
  });

  test("a later privacy opt-out applies to the original checkout without recreating it", async () => {
    const load = (track: boolean) => checkoutHandle(repo, stripe, "box_1", "embedded", embedded, clock, { track });
    const session = await load(true);
    expect(repo.box.checkout_attempt?.track).toBe(true);
    expect(await load(false)).toEqual(session);
    expect(await load(true)).toEqual(session);
    expect(repo.box.checkout_attempt?.track).toBe(false);
    expect(stripe.sessions.length).toBe(1);
  });

  test("gives the client secret and stores no url; asking again gets the same session, its secret never stored", async () => {
    const a = await form();
    expect(a).toEqual({ url: null, clientSecret: "cs_1_secret_x", founding: true });
    expect(repo.box.checkout_url).toBeNull();
    expect(repo.box.checkout_session_id).toBe("cs_1");
    expect(JSON.stringify(repo.box)).not.toContain("secret_x");
    // The page is reloaded, or open in two tabs: the saved request is sent again and Stripe answers with the session it made.
    later(5);
    expect(await form()).toEqual(a);
    expect(stripe.sessions.length).toBe(1);
    later(30);
    expect((await form()).clientSecret).toBe("cs_2_secret_x");
  });

  test("never redirects: the session is made with redirect_on_completion never and no return address", async () => {
    await form();
    const p = repo.box.checkout_attempt!.params;
    expect(p.redirect_on_completion).toBe("never");
    expect("success_url" in p || "cancel_url" in p || "return_url" in p).toBe(false);
  });

  test("a hosted session saved before (the old pay-first page) can't serve the form: a new one is made", async () => {
    const old = await url();
    const a = await form();
    expect(a.url).toBeNull();
    expect(a.clientSecret).toBe("cs_2_secret_x");
    // And the other way round: a renewal never gets the form's session.
    expect(await url()).not.toBe(old);
    expect(stripe.sessions.length).toBe(3);
  });
});

test("Renew covers every box whose subscription ended, whatever stage it reached", () => {
  const b = (status: string, plan_status = "canceled", extra = {}) => ({ status, plan_status, first_paid_at: new Date(), refunded_at: null, ...extra }) as any;
  for (const s of ["paid", "provisioning", "cert_pending", "active", "failed"]) expect(renewable(b(s))).toBe(true);
  expect(renewable(b("active", "incomplete_expired"))).toBe(true);
  for (const s of ["awaiting_payment", "deleting", "deleted", "released"]) expect(renewable(b(s))).toBe(false);
  expect(renewable(b("active", "active"))).toBe(false);
  expect(renewable(b("active", "past_due"))).toBe(false);
  expect(renewable(b("failed", "canceled", { refunded_at: new Date() }))).toBe(false);
  expect(renewable(b("paid", "canceled", { first_paid_at: null }))).toBe(false);
});

test("a new paid box waiting for its first off-site credentials checks in again within minutes", () => {
  const now = new Date("2026-10-09T20:00:00Z");
  const fresh = { ready_at: new Date("2026-10-09T19:36:00Z") };
  expect(offsiteSoon(fresh, true, "key", false, now)).toBe(OFFSITE_PENDING_SECONDS);
  expect(offsiteSoon(fresh, true, "key", true, now)).toBeUndefined(); // delivered
  expect(offsiteSoon(fresh, false, "key", false, now)).toBeUndefined(); // not paid
  expect(offsiteSoon(fresh, true, null, false, now)).toBeUndefined(); // no key yet
  expect(offsiteSoon({ ready_at: new Date("2026-10-08T19:00:00Z") }, true, "key", false, now)).toBeUndefined(); // past its first day
});

test("A later tab cannot start payment after its exact box has been paid", async () => {
  const b = { id: "box_1", user_id: "u", status: "awaiting_payment" as const, first_paid_at: null, plan_status: "none", refunded_at: null };
  checkCheckoutBox(b, "u", "box_1", false);
  expect(() => checkCheckoutBox(b, "u", "box_2", false)).toThrow();
  expect(() => checkCheckoutBox(b, "another", "box_1", false)).toThrow();
  await url();
  const check = () => checkCheckoutBox({ ...b, status: "paid" }, "u", "box_1", false);
  await expect(checkoutHandle(repo, stripe, b.id, "hosted", build, clock, { check })).rejects.toThrow("another tab");
  expect(stripe.calls).toBe(1);
});

test("A coupon lost during checkout cannot leave a founding offer beside a full-price form", async () => {
  stripe.couponGone = true;
  const embedded = async () => ({ ...(await build()), params: { ...(await build()).params, ui_mode: "embedded_page" } });
  const cs = await checkoutHandle(repo, stripe, "box_1", "embedded", embedded, clock);
  expect(cs.founding).toBe(false);
  stripe.sessions[0]!.amount_subtotal = 2500;
  await expect(checkoutHandle(repo, stripe, "box_1", "embedded", embedded, clock)).rejects.toThrow("Unexpected monthly");
});
