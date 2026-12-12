import { expect, test } from "bun:test";
import { readText, readForm } from "./body";
import { readJson } from "./http";
import { quota, pruneWindows } from "./quota";
import postgres from "postgres";

function streamed(parts: string[], cancelled = () => {}) {
  const body = new ReadableStream({
    pull(controller) {
      const part = parts.shift();
      if (part === undefined) controller.close();
      else controller.enqueue(new TextEncoder().encode(part));
    },
    cancel: cancelled,
  });
  return new Request("https://example.org/", { method: "POST", body, duplex: "half" } as RequestInit);
}

test("wire byte limits hold for streamed chunks, unknown length, Unicode and exact sizes", async () => {
  let cancelled = false;
  expect(await readText(streamed(["ab", "é", "cd", "ef"], () => { cancelled = true; }), 3)).toBeNull();
  expect(cancelled).toBe(true);
  expect(await readText(streamed(["ab", "é"]), 4)).toBe("abé");
  expect(await readJson(streamed(['{"x":', '"é"}']), 9)).toBeNull();
  expect(await readJson(streamed(['{"x":', '"é"}']), 10)).toEqual({ x: "é" });
  expect(await readForm(streamed(["a=b", "c"]), 3)).toBeNull();
  const data = new FormData();
  data.append("name", "Ada");
  expect((await readForm(new Request("https://example.org/", { method: "POST", body: data })))?.get("name")).toBe("Ada");
});

// Supply an isolated, disposable database to exercise concurrent workers.
test.skipIf(!process.env.TIFFIN_QUOTA_TEST_DB)("shared quota is atomic, segregated by action and expires", async () => {
  const db = postgres(process.env.TIFFIN_QUOTA_TEST_DB!, { prepare: false, onnotice() {} });
  const other = postgres(process.env.TIFFIN_QUOTA_TEST_DB!, { prepare: false, onnotice() {} });
  try {
    const scope = crypto.randomUUID();
    const allow = quota(scope, 5, 60_000);
    const tries = await Promise.all(Array.from({ length: 20 }, (_, i) => allow("same", i % 2 ? db : other)));
    expect(tries.filter(Boolean)).toHaveLength(5);
    expect(await allow("same", db)).toBe(false);
    expect(await allow("different", db)).toBe(true);
    expect(await quota(scope + ":other", 5, 60_000)("same", db)).toBe(true);
    const expires = quota(scope + ":short", 1, 10);
    expect(await expires("same", db)).toBe(true);
    await db`select pg_sleep(0.02)`;
    expect(await expires("same", other)).toBe(true);
    await pruneWindows(db);
    expect(await allow("same", other)).toBe(false);
  } finally {
    await Promise.all([db.end(), other.end()]);
  }
});
