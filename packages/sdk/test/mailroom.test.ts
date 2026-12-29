import { afterEach, beforeEach, expect, test } from "bun:test";
import { createHmac } from "node:crypto";
import { createElement } from "react";
import { cancel, forget, letters, MailroomError, schedule, subscribe, unsubscribe } from "../src/mailroom";

type Call = { path: string; key: string | null; body: any };
let calls: Call[] = [];
let answer: (c: Call) => Response = () => Response.json({});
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
  process.env.TIFFIN_MAILROOM_URL = `http://localhost:${server.port}/v1`;
  process.env.TIFFIN_MAILROOM_KEY = "tmk_shop_1";
  process.env.TIFFIN_QUEUE_SIGNING_SECRET = "s3cret";
});
afterEach(() => {
  delete process.env.TIFFIN_MAILROOM_URL;
  delete process.env.TIFFIN_QUEUE_SIGNING_SECRET;
});

test("signs up, schedules and takes back", async () => {
  answer = () => Response.json({ state: "confirm", person: "pers_1" });
  expect(await subscribe({ email: "a@example.com", topic: "tips", about: { exam: "2027-03-01" } })).toEqual({ state: "confirm", person: "pers_1" });
  expect(calls[0]).toEqual({ path: "/v1/subscribe", key: "Bearer tmk_shop_1", body: { email: "a@example.com", topic: "tips", about: { exam: "2027-03-01" } } });
  await schedule({ send: "reminder", key: "booking-1", email: "a@example.com", at: new Date(0) });
  expect(calls[1]).toMatchObject({ path: "/v1/schedule", body: { send: "reminder", key: "booking-1", at: "1970-01-01T00:00:00.000Z" } });
  await cancel({ send: "reminder", key: "booking-1", email: "a@example.com" });
  await unsubscribe({ email: "a@example.com" });
  await forget({ email: "a@example.com" });
  expect(calls.slice(2).map((c) => c.path)).toEqual(["/v1/cancel", "/v1/unsubscribe", "/v1/forget"]);
});

test("a signup joins the visitor's visit, unless they asked not to be counted", async () => {
  answer = () => Response.json({ state: "confirm", person: "pers_1" });
  const from = (headers: Record<string, string>) => ({ request: new Request("https://shop.test/", { headers: { "x-forwarded-for": "10.0.0.1, 203.0.113.9", "user-agent": "Firefox", ...headers } }) });
  await subscribe({ email: "a@example.com" }, from({}));
  await subscribe({ email: "a@example.com" }, from({ "sec-gpc": "1" }));
  await subscribe({ email: "a@example.com" }, from({ dnt: "1" }));
  await subscribe({ email: "a@example.com" }, from({ cookie: "a=b; tiffin_consent=no" }));
  expect(calls.map((c) => c.body.visitor)).toEqual([{ ip: "203.0.113.9", ua: "Firefox" }, undefined, undefined, undefined]);
});

test("asks again while the box starts, not when it says no", async () => {
  let n = 0;
  answer = () => (n++ ? Response.json({ state: "joined" }) : Response.json({ error: "starting" }, { status: 503 }));
  expect((await subscribe({ email: "a@example.com" })).state).toBe("joined");
  answer = () => Response.json({ error: 'there is no topic "x"' }, { status: 400 });
  calls = [];
  expect(subscribe({ email: "a@example.com", topic: "x" })).rejects.toThrow(MailroomError);
  await Bun.sleep(20);
  expect(calls.length).toBe(1);
});

const POST = letters({
  hello: ({ to, facts }) => ({ subject: `Hello ${to.name}`, words: `Your exam is ${facts.exam}.` }),
  own: ({ to }) => ({ subject: "Hi", react: createElement("h1", null, `Hi ${to.name}`) }),
  none: () => null,
});
const asked = (body: object, secret = "s3cret") => {
  const raw = JSON.stringify(body);
  const t = Math.floor(Date.now() / 1000);
  const sig = createHmac("sha256", secret).update(`${t}.${raw}`).digest("hex");
  return POST(new Request("https://shop.test/api/mail", { method: "POST", body: raw, headers: { "tiffin-signature": `t=${t},v1=${sig}` } }));
};
const mail = (email: string) => ({ type: "email", id: "send_1", email, to: { id: "pers_1", email: "a@example.com", name: "Ann" }, facts: { exam: "2027-03-01" } });

test("writes the emails the box asks for", async () => {
  expect(await (await asked(mail("hello"))).json()).toEqual({ subject: "Hello Ann", words: "Your exam is 2027-03-01." });
  const own = await (await asked(mail("own"))).json();
  expect(own.html).toContain("<h1>Hi Ann</h1>");
  expect(own.text).toContain("HI ANN");
  expect((await (await asked(mail("none"))).json()).skip).toBeTruthy();
  expect((await asked(mail("toString"))).status).toBe(404);
  expect((await asked(mail("hello"), "wrong")).status).toBe(401);
});
