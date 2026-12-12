import { db } from "./db";

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const MAX_AGE = { provisioner: 5, storage: 15, monitor: 15, outbox: 10 };
type Service = keyof typeof MAX_AGE;
type Check = { service: string; healthy: boolean; checked_at: Date };

export function missingChecks(checks: Check[], now = new Date()): Service[] {
  return (Object.keys(MAX_AGE) as Service[]).filter((service) => !checks.some((r) =>
    r.service === service && r.healthy && now.getTime() - r.checked_at.getTime() < MAX_AGE[service] * MINUTE));
}

export async function unavailableServices(): Promise<Service[]> {
  try {
    return missingChecks(await db()<Check[]>`select service, healthy, checked_at from cloud_readiness`);
  } catch {
    return missingChecks([]);
  }
}

export type BackupReport = {
  state: "managed" | "disabled" | "custom" | "pending";
  passphraseSaved: boolean;
  lastCopyAt?: string;
  recoveryPointAt?: string;
  stale: boolean;
};

/** Only these facts cross into the account; never store the original payload. */
export function parseBackupReport(v: unknown, now = new Date()): BackupReport | null {
  if (v === null || typeof v !== "object") return null;
  const { state, passphraseSaved, lastCopyAt, recoveryPointAt, stale } = v as Record<string, unknown>;
  if (state !== "managed" && state !== "disabled" && state !== "custom" && state !== "pending") return null;
  const date = (t: unknown) => {
    if (typeof t !== "string" || t.length > 64) return undefined;
    const ms = Date.parse(t);
    return ms > 0 && ms <= now.getTime() + 5 * MINUTE ? new Date(ms).toISOString() : undefined;
  };
  return { state, passphraseSaved: passphraseSaved === true, lastCopyAt: date(lastCopyAt), recoveryPointAt: date(recoveryPointAt), stale: stale === true };
}

// Boxes report every six hours, so allow one reporting interval in addition
// to the copy interval. A legacy box cannot attest to a successful upload.
export function overdueBackup(report: BackupReport | null, ready: Date | null, now = new Date()): boolean {
  if (!report || !ready || report.state === "custom" || report.state === "disabled") return false;
  const point = report.recoveryPointAt ?? report.lastCopyAt;
  const age = now.getTime() - (point ? Date.parse(point) : ready.getTime());
  return point ? report.stale || age > 13 * HOUR : age > 8 * HOUR;
}
