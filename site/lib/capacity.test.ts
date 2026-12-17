import { expect, test } from "bun:test";
import { estimate, fields, keys, type Workload } from "./capacity";

const sample = Object.fromEntries(keys.map(key => [key, fields[key].initial])) as Workload;

test("35-project example adds only the new workload to the measured baseline", () => {
  expect(estimate(sample)).toEqual({
    total: 8000, current: 5200, processes: 500, build: 500, used: 6200,
    reserved: 1600, free: 1800, headroom: 200,
  });
});

test("static sites, exact reserve, insufficient reserve and physical overrun", () => {
  expect(estimate({ ...sample, count: 0, build: 0 })?.headroom).toBe(1200);
  expect(estimate({ ...sample, build: 700 })?.headroom).toBe(0);
  expect(estimate({ ...sample, build: 701 })?.headroom).toBe(-1);
  expect(estimate({ ...sample, ram: 4, usage: 100, reserve: 0 })?.free).toBe(-1000);
  expect(estimate({ ...sample, ram: 16 })?.headroom).toBe(1400);
});

test("reject invalid inputs without clamping the estimate", () => {
  for (const key of keys) {
    for (const invalid of [NaN, Infinity, 1.5, fields[key].min - 1, fields[key].max + 1]) {
      expect(estimate({ ...sample, [key]: invalid })).toBeNull();
    }
  }
});
