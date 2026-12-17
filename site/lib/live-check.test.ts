import { expect, test } from "bun:test";
import { liveCheck } from "./live-check";

const start = "2026-12-17T08:41:22.249Z";
const end = "2026-12-17T08:54:55.540903551Z";
const now = Date.parse("2026-12-17T09:00:00Z");

test("reads the filtered production status with Tiffin's nanosecond timestamps", () => {
  expect(liveCheck(`live ${start} ${end}\n`, now)).toEqual({ created: Date.parse(start), seconds: 813 });
});

test("rejects incomplete, failed, reversed, invalid, future and unfiltered status", () => {
  for (const line of ["", "live", `preview ${start} ${end}`, `failed ${start} ${end}`,
    `live ${end} ${start}`, `live 2026-02-31T08:00:00Z ${end}`,
    `live ${start} 2027-01-01T00:00:00Z`, `live ${start} ${end} extra`, '{"status":"live"}',
  ]) expect(liveCheck(line, now)).toBeNull();
});
