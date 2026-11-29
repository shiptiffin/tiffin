import { expect, test } from "bun:test";
import { createHmac } from "node:crypto";
import { verifyHook } from "../src/hooks";

const SECRET = "tqs_test";

function delivery(body: unknown, secret = SECRET): Request {
  const raw = JSON.stringify(body);
  const t = Math.floor(Date.now() / 1000);
  const v1 = createHmac("sha256", secret).update(`${t}.${raw}`).digest("hex");
  return new Request("http://app/hooks/stripe", { method: "POST", body: raw, headers: { "tiffin-signature": `t=${t},v1=${v1}` } });
}

const event = {
  id: "hook_7",
  source: "payments",
  provider: "stripe",
  eventId: "evt_1",
  type: "checkout.session.completed",
  receivedAt: "2026-11-29T00:00:00Z",
  routing: { key: "shop", via: "metadata" },
  event: { id: "evt_1", type: "checkout.session.completed" },
};
const call = (payload: unknown, queue = "_hooks") => ({ type: "job", id: "job_1", queue, attempt: 1, maxAttempts: 8, enqueuedAt: "", payload });

test("verifyHook returns the event of a signed hook delivery", async () => {
  const hook = await verifyHook<{ id: string }>(delivery(call(event)), SECRET);
  expect(hook?.id).toBe("hook_7");
  expect(hook?.routing.via).toBe("metadata");
  expect(hook?.event.id).toBe("evt_1");
});

test("verifyHook refuses a wrong signature and other jobs", async () => {
  expect(await verifyHook(delivery(call(event), "tqs_other"), SECRET)).toBeNull();
  expect(await verifyHook(delivery(call(event, "emails")), SECRET)).toBeNull();
  expect(await verifyHook(delivery(call({ hello: 1 })), SECRET)).toBeNull();
});
