import { describe, expect, test } from "bun:test";
import { CHALLENGE, challengeRefusal } from "./acme";

const box = (over: Record<string, unknown> = {}) =>
  ({
    status: "active",
    plan_status: "active",
    first_paid_at: new Date(),
    extras_paused_at: null,
    generation: 3,
    ipv4: "203.0.113.5",
    ipv6: "2001:db8::5",
    killed_at: null,
    name: "shop",
    ...over,
  }) as Parameters<typeof challengeRefusal>[0];

describe("a box's wildcard certificate answer", () => {
  test("is published for a paid box, from its own address, with its current licence", () => {
    expect(challengeRefusal(box(), { gen: 3 }, "203.0.113.5")).toBeNull();
    expect(challengeRefusal(box(), { gen: 3 }, "2001:db8::5")).toBeNull();
    // A new box asks while it is still being set up, and while its certificate is pending.
    expect(challengeRefusal(box({ status: "provisioning" }), { gen: 3 }, "203.0.113.5")).toBeNull();
    expect(challengeRefusal(box({ status: "cert_pending" }), { gen: 3 }, "203.0.113.5")).toBeNull();
    // Stripe is still retrying a payment of a box that paid before.
    expect(challengeRefusal(box({ plan_status: "past_due" }), { gen: 3 }, "203.0.113.5")).toBeNull();
  });

  test("is refused for anyone else", () => {
    const no = (b: ReturnType<typeof box>, gen: number | undefined, ip: string | null) => challengeRefusal(b, { gen }, ip)?.status;
    expect(no(null, 3, "203.0.113.5")).toBe(403);
    expect(no(box(), 2, "203.0.113.5")).toBe(403); // a licence from an earlier setup
    expect(no(box(), undefined, "203.0.113.5")).toBe(403);
    expect(no(box(), 3, "198.51.100.9")).toBe(403); // not the box's address
    expect(no(box(), 3, null)).toBe(403);
    expect(no(box({ killed_at: new Date() }), 3, "203.0.113.5")).toBe(403);
    for (const status of ["released", "deleting", "deleted"]) expect(no(box({ status }), 3, "203.0.113.5")).toBe(403);
    for (const status of ["awaiting_payment", "paid", "failed"]) expect(no(box({ status }), 3, "203.0.113.5")).toBe(409);
    expect(no(box({ name: null }), 3, "203.0.113.5")).toBe(409);
  });

  test("stops with the subscription, and says what happens instead", () => {
    for (const b of [box({ plan_status: "canceled" }), box({ plan_status: "unpaid" }), box({ extras_paused_at: new Date() }), box({ plan_status: "past_due", first_paid_at: null })]) {
      const r = challengeRefusal(b, { gen: 3 }, "203.0.113.5");
      expect(r?.status).toBe(402);
      expect(r?.why).toContain("Each app gets its own certificate");
    }
  });

  test("an answer is 43 base64url characters and nothing else", () => {
    expect(CHALLENGE.test("LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0")).toBe(true);
    for (const bad of ["", "short", "LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0x", "LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX.", 'LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEu"0', "v=spf1 include:example.com -all 0123456789ab", "LoqXcYV8q5ONbJQxbmR7SCTNo3tiAXDfowyjxAjEuX0\n"]) {
      expect(CHALLENGE.test(bad)).toBe(false);
    }
  });
});
