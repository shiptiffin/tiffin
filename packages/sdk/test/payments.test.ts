import { afterEach, beforeEach, expect, test } from "bun:test";
import { access, checkout, hasPaid, manage, PaymentsError, PaymentsUnavailable } from "../src/payments";

type Call = { path: string; key: string | null; body: any };
let calls: Call[] = [];
let answer: (c: Call) => Response = () => Response.json({ open: [] });
const server = Bun.serve({
  port: 0,
  async fetch(r) {
    const c = { path: new URL(r.url).pathname, key: r.headers.get("authorization"), body: await r.json() };
    calls.push(c);
    return answer(c);
  },
});

beforeEach(() => {
  globalThis.fetch = Bun.fetch; // other tests replace it
  calls = [];
  process.env.TIFFIN_PAYMENTS_URL = `http://localhost:${server.port}/v1`;
  process.env.TIFFIN_PAYMENTS_KEY = "tpk_shop_1";
});
afterEach(() => {
  delete process.env.TIFFIN_PAYMENTS_URL;
  delete process.env.TIFFIN_PAYMENTS_DEV;
});

const visitor = (cookie = "__Host-tiffin-pay=abc") => new Request("https://shop.test/x", { headers: { cookie, host: "shop.test" } });
const pack = { name: "pack", offer: "pack", order: "order_1", quantity: 1 };

test("one question per request, for the visitor or a holder", async () => {
  answer = () => Response.json({ open: [pack] });
  const r = visitor();
  expect(await hasPaid(r, "pack")).toBe(true);
  expect(await hasPaid(r, "pro")).toBe(false);
  expect(calls).toEqual([{ path: "/v1/access", key: "Bearer tpk_shop_1", body: { host: "shop.test", cookie: "__Host-tiffin-pay=abc" } }]);
  await hasPaid({ firm: 12 }, "pro");
  expect(calls[1]!.body).toEqual({ for: "firm:12" });
  expect(() => access({})).toThrow(PaymentsError);
  expect(() => access({ firm: "" })).toThrow(PaymentsError);
});

test("a box that is away: tries again, then a recent yes, never a no", async () => {
  let n = 0;
  answer = () => (n++ ? Response.json({ open: [pack] }) : Response.json({ error: "starting" }, { status: 503 }));
  expect(await hasPaid(visitor("a=1"), "pack")).toBe(true);
  expect(calls.length).toBe(2);
  answer = () => new Response("", { status: 503 });
  expect(await hasPaid(visitor("a=1"), "pack")).toBe(true);
  expect(hasPaid(visitor("a=2"), "pack")).rejects.toThrow(PaymentsUnavailable);
}, 15000);

test("a kept yes ends when it would have", async () => {
  answer = () => Response.json({ open: [{ ...pack, until: new Date(Date.now() + 200).toISOString() }] });
  expect(await hasPaid(visitor("b=1"), "pack")).toBe(true);
  answer = () => new Response("", { status: 503 });
  expect(await hasPaid(visitor("b=1"), "pack")).toBe(false);
}, 15000);

test("checkout and manage", async () => {
  answer = () => Response.json({ url: "https://checkout.stripe.com/1", order: "order_1", state: "checkout" });
  expect((await checkout(visitor(), "quote", { for: { firm: 12 }, amount: "9 USD", back: "/b", ref: "q" })).url).toBe("https://checkout.stripe.com/1");
  expect(calls[0]).toMatchObject({ path: "/v1/checkout", body: { offer: "quote", for: "firm:12", amount: "9 USD", back: "/b", ref: "q", host: "shop.test" } });
  await manage(visitor(), { back: "/billing" });
  expect(calls[1]).toMatchObject({ path: "/v1/manage", body: { back: "/billing", host: "shop.test" } });
  answer = () => Response.json({ error: "nothing called x" }, { status: 404 });
  expect(checkout(visitor(), "x")).rejects.toThrow("nothing called x");
});

test("without a box", async () => {
  delete process.env.TIFFIN_PAYMENTS_URL;
  expect(await hasPaid(visitor(), "pack")).toBe(false);
  process.env.NODE_ENV = "production";
  expect(hasPaid(visitor(), "pack")).rejects.toThrow(PaymentsError);
  process.env.TIFFIN_PREVIEW = "pr-1";
  expect(await hasPaid(visitor(), "pack")).toBe(false);
  delete process.env.TIFFIN_PREVIEW;
  process.env.NODE_ENV = "test";
  process.env.TIFFIN_PAYMENTS_DEV = "pack, pro";
  expect(await hasPaid(visitor(), "pro")).toBe(true);
});
