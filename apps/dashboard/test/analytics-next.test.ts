import { expect, test } from "bun:test";
import { mod2 } from "@/api/modules";
import { analyticsSearch, MAX_NEXT_EVENTS, validNextStep } from "@/routes/analytics-search";

test("a journey link preserves the scope, distinguishes page names and keeps an optional ordered funnel", () => {
  const filters = { app: "site", entry: "/practice/", country: "US", period: "30d", after: "first_answer", funnel: "first_answer,done" };
  expect(analyticsSearch({ ...filters, events: "done, done,Checkout started" })).toEqual({ ...filters, events: "done,Checkout started" });
  expect(analyticsSearch(filters)).toEqual(filters);
  expect(analyticsSearch({ after: "page:/", events: "Outbound Link: Click" })).toEqual({ after: "page:/", events: "Outbound Link: Click" });
  expect(analyticsSearch({ events: "done" })).toEqual({});
});

test("only fixed public paths and eligible actions are offered as origins", () => {
  for (const s of ["page:/", "page:/practice-test/wastewater-treatment/grade-1/", "page:/pass/welcome", "page:/order/", "paid_interest", "Checkout started", "Outbound Link: Click"]) {
    expect(validNextStep(s)).toBe(true);
  }
  for (const s of [
    "pageview", "page:", "page://host", "page:/a//", "page:/go?p=q", "page:/go#token", "page:/a/b/c/d/e/f", "page:/pricing/../private",
    "page:/host/ticket", "page:/return/link", "page:/parcel/location", "page:/make/ticket", "page:/users/alice", "page:/en/Checkout/secret", "page:/pass/welcome/private", "page:/pass/private", "page:/downloads/123", "page:/api/test",
    "page:/billing/receipt", "page:/a123456", "page:/a@example.com", "page:/hey/abcd1234-ABCD-text", "page:/a" + "b".repeat(19),
    "private@example.com", " order", "A\nB", "foo,bar", "invoice123456", "g".repeat(41), "X_".repeat(41),
  ]) {
    expect(validNextStep(s)).toBe(false);
    expect(analyticsSearch({ after: s, events: "Signup" })).toEqual({});
  }
});

test("a bad selection cannot silently turn into a broader next-step query", () => {
  const names = Array.from({ length: MAX_NEXT_EVENTS }, (_, k) => "step_" + k).join(",");
  const after = "page:/start";
  expect(analyticsSearch({ after, events: names })).toEqual({ after, events: names });
  for (const events of ["page:/", "Signup,,Test", "abc@xyz.com", names + ",other", ["Signup"], 9]) {
    expect(analyticsSearch({ after, events, device: "mobile" })).toEqual({ device: "mobile" });
  }
});

test("next-step reads keep visit filters and omit the path-only and chart options", async () => {
  const original = globalThis.fetch;
  let requested = "";
  const ac = new AbortController();
  globalThis.fetch = (async (url: unknown, init?: RequestInit) => {
    requested = String(url);
    expect(init?.method).toEqual("GET");
    expect(init?.signal).toBe(ac.signal);
    return Response.json({});
  }) as unknown as typeof fetch;
  try {
    const scope = { app: "site", entry: "/practice/", source: "Google", country: "US", from: "2026-11-20", to: "2026-11-30" };
    await mod2.next("hello", { ...scope, page: "/other", interval: "hour" }, "page:/practice/", "Signup,Answer", ac.signal);
    const url = new URL(requested, "http://localhost");
    expect(url.pathname).toEqual("/v1/analytics/next");
    expect(Object.fromEntries(url.searchParams)).toEqual({ ...scope, project: "hello", after: "page:/practice/", events: "Signup,Answer" });
  } finally {
    globalThis.fetch = original;
  }
});
