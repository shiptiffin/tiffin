import { test, expect } from "bun:test";
import { parseBackupReport, missingChecks, overdueBackup } from "./readiness";

const now = new Date("2026-11-16T23:00:00.000Z");
const hoursAgo = (n: number) => new Date(now.getTime() - n * 3_600_000);

test("Paid setup needs a fresh positive observation of every service", () => {
  const checks = ["provisioner","storage","monitor","outbox"].map(service => ({ service, healthy: true, checked_at: now }));
  expect(missingChecks(checks, now)).toEqual([]);
  checks[0]!.checked_at = hoursAgo(1);
  checks[1]!.healthy = false;
  expect(missingChecks(checks.slice(0, 3), now)).toEqual(["provisioner","storage","outbox"]);
});

test("A grant does not prove an upload, and only box-level facts are stored", () => {
  expect(parseBackupReport({ state: "other" })).toBeNull();
  const pending = parseBackupReport({ state: "managed", lastCopyAt: hoursAgo(-1).toISOString(), key: "private" }, now);
  expect(pending?.lastCopyAt).toBeUndefined();
  expect(JSON.stringify(pending)).not.toContain("private");
  expect(overdueBackup(pending, hoursAgo(9), now)).toBe(true);
  expect(overdueBackup(pending, hoursAgo(2), now)).toBe(false);
  for (const state of ["custom","disabled"]) expect(overdueBackup(parseBackupReport({ state }), hoursAgo(10), now)).toBe(false);
  expect(overdueBackup(null, hoursAgo(100), now)).toBe(false);
  const copy = parseBackupReport({ state: "managed", lastCopyAt: hoursAgo(1).toISOString(), recoveryPointAt: hoursAgo(14).toISOString() }, now)!;
  expect(overdueBackup(copy, hoursAgo(48), now)).toBe(true);
  expect(overdueBackup({ ...copy, recoveryPointAt: hoursAgo(2).toISOString() }, hoursAgo(48), now)).toBe(false);
});
