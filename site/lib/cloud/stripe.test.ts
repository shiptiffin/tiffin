import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { PRICE_LOOKUP_KEY, stripeClient } from "./stripe";

const monthly = {
  id: "price_box", active: true, currency: "usd", unit_amount: 1900, billing_scheme: "per_unit",
  recurring: { interval: "month", interval_count: 1, usage_type: "licensed" },
};
const founding = {
  valid: true, times_redeemed: 5, max_redemptions: 100, currency: "usd", amount_off: 700,
  duration: "repeating", duration_in_months: 24,
};

describe("Stripe plan configuration", () => {
  const original = globalThis.fetch;
  const configured = process.env.STRIPE_PRICE_MONTHLY;
  const client = () => stripeClient("fixture", "https://stripe.invalid/v1");
  let price: unknown, coupon: unknown, calls: string[];
  beforeEach(() => {
    delete process.env.STRIPE_PRICE_MONTHLY;
    price = monthly;
    coupon = founding;
    calls = [];
    globalThis.fetch = (async (url: string) => {
      const u = new URL(url);
      calls.push(u.pathname);
      if (u.pathname === "/v1/prices" && u.searchParams.get("lookup_keys[0]") === PRICE_LOOKUP_KEY) return Response.json({ data: [price] });
      if (u.pathname === "/v1/prices/price_box") return Response.json(price);
      if (u.pathname === "/v1/coupons/founding") return Response.json(coupon);
      throw new Error("Unexpected request");
    }) as typeof fetch;
  });
  afterEach(() => {
    globalThis.fetch = original;
    if (configured === undefined) delete process.env.STRIPE_PRICE_MONTHLY;
    else process.env.STRIPE_PRICE_MONTHLY = configured;
  });

  test("lookup and explicitly configured prices are both verified before caching", async () => {
    const s = client();
    expect(await s.monthlyPrice()).toBe(monthly.id);
    expect(await s.monthlyPrice()).toBe(monthly.id);
    process.env.STRIPE_PRICE_MONTHLY = monthly.id;
    expect(await s.monthlyPrice()).toBe(monthly.id);
    expect(calls).toEqual(["/v1/prices", "/v1/prices/price_box"]);
  });

  test("an incompatible price cannot start a monthly subscription", async () => {
    for (const fixed of ["", monthly.id]) {
      process.env.STRIPE_PRICE_MONTHLY = fixed;
      for (const change of [
        { unit_amount: 1800 }, { currency: "cad" }, { active: false }, { recurring: null },
        { recurring: { ...monthly.recurring, interval: "year" } },
        { recurring: { ...monthly.recurring, interval_count: 3 } },
        { recurring: { ...monthly.recurring, usage_type: "metered" } },
        { transform_quantity: { divide_by: 2, round: "down" } },
      ]) {
        price = { ...monthly, ...change };
        await expect(client().monthlyPrice()).rejects.toThrow("monthly plan");
      }
    }
  });

  test("the founding offer requires a redeemable $7 discount for exactly 24 months", async () => {
    const s = client();
    expect(await s.couponOpen("founding")).toBe(true);
    for (const change of [
      { valid: false }, { times_redeemed: 100 }, { currency: "eur" }, { amount_off: 600 },
      { duration: "once" }, { duration: "forever" }, { duration_in_months: 12 }, { duration_in_months: null },
    ]) {
      coupon = { ...founding, ...change };
      expect(await s.couponOpen("founding")).toBe(false);
    }
  });
});
