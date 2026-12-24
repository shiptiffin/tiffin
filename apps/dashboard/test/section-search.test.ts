import { expect, test } from "bun:test";
import { analyticsSearch, searchPageSearch } from "../src/routes/analytics-search";
import { observeSearch } from "../src/components/observe-search";

test("each page's default period stays out of its address", () => {
  expect(analyticsSearch({ period: "7d" }).period).toBeUndefined();
  expect(analyticsSearch({ period: "30d" }).period).toBe("30d");
  expect(searchPageSearch({ period: "28d" }).period).toBeUndefined();
  expect(searchPageSearch({ period: "7d" }).period).toBe("7d");
  // Whole weeks are Search's own periods.
  expect(searchPageSearch({ period: "91d" }).period).toBe("91d");
  expect(analyticsSearch({ period: "91d" }).period).toBeUndefined();
});

test("a filter survives an old link; its tab doesn't", () => {
  const s = analyticsSearch({ tab: "revenue", country: "DE", period: "30d" });
  expect(s).toMatchObject({ country: "DE", period: "30d" });
  expect("tab" in s).toBe(false);
  expect(observeSearch({ tab: "resources", range: "7d", app: "web" })).toEqual({ range: "7d", app: "web" });
  expect(observeSearch({ range: "24h", app: "" })).toEqual({});
});
