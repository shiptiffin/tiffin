import { expect, test } from "bun:test";
import { checkFit, limits, supported } from "./supabase-fit";
import { loadDoc } from "./docs";

test("no quickstart for empty selections or any combination with a blocker", () => {
  expect(checkFit([]).compatible).toBe(false);
  for (const limit of limits) {
    expect(checkFit([limit.label]).compatible).toBe(false);
    const mixed = checkFit([...supported.map(item => item.label), limit.label]);
    expect(mixed.compatible).toBe(false);
    expect(mixed.blockers).toEqual([limit]);
  }
  expect(checkFit(limits.map(item => item.label)).blockers).toEqual(limits);
});

test("compatible choices return only the relevant guides", () => {
  for (const item of supported) {
    expect(checkFit([item.label])).toEqual({ compatible: true, guides: [item], blockers: [] });
  }
  expect(checkFit(supported.map(item => item.label)).guides).toEqual(supported);
});

test("the quickstart and matched docs still contain the linked sections", async () => {
  for (const href of ["/docs/quickstart#3-ship-your-first-project", ...supported.map(item => item.href)]) {
    if (!href.startsWith("/docs/")) continue;
    const [slug, anchor] = href.slice(6).split("#");
    const doc = await loadDoc(slug);
    expect(doc?.headings.some(item => item.id === anchor)).toBe(true);
  }
});
