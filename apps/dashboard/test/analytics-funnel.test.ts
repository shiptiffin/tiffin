import { expect, test } from "bun:test";
import { analyticsSearch, MAX_FUNNEL_STEPS, validFunnelStep } from "@/routes/analytics-search";

test("funnel links preserve visit filters, dates and repeated event names", () => {
  const filters = { app: "web", country: "DE", device: "mobile", entry: "/plans", from: "2026-03-01", to: "2026-03-10" };
  expect(analyticsSearch({ ...filters, funnel: "build" })).toEqual({ ...filters, funnel: "build" });
  expect(analyticsSearch({ ...filters, funnel: " Seen ,Seen,Trial started " })).toEqual({ ...filters, funnel: "Seen,Seen,Trial started" });
  expect(analyticsSearch({ ...filters, funnel: undefined })).toEqual(filters);
});

test("funnel links and the editor accept only valid page and event steps in the API limits", () => {
  const longest = Array(MAX_FUNNEL_STEPS).fill("x".repeat(120)).join(",");
  expect(analyticsSearch({ funnel: longest })).toEqual({ funnel: longest });
  expect(validFunnelStep("é".repeat(60))).toBe(true);
  expect(validFunnelStep("é".repeat(61))).toBe(false);
  expect(validFunnelStep("Plan,Trial")).toBe(false);
  for (const funnel of [null, 1, ["one", "two"], "A", "A,", "A, ,B", "A,pageview", "A,B\nC", `A,${"é".repeat(61)}`, Array(13).fill("A").join(",")]) {
    expect(analyticsSearch({ funnel, period: "30d" })).toEqual({ period: "30d" });
  }
});


test("page views use exact paths and the same length limit as event names", () => {
  const funnel = "page:/,page:/pricing,Signup";
  expect(analyticsSearch({ funnel })).toEqual({ funnel });
  expect(validFunnelStep("page:/" + "a".repeat(114))).toBe(true);
  for (const page of ["page:", "page:pricing", "page://example.test", "page:/a?b", "page:/a#b", "page:/a b", "page:/" + "a".repeat(115)]) {
    expect(analyticsSearch({ funnel: page + ",Signup" })).toEqual({});
  }
});
