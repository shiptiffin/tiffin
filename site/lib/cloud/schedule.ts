import { randomUUID } from "node:crypto";
import { drainOutbox, runMonitor } from "./actions";
import { db, tablesReady } from "./db";
import { pruneWindows } from "./quota";

export const intervals = { monitor: 300, outbox: 120 } as const;
export type Task = keyof typeof intervals;

// The background app and the signed timer can overlap across a rolling
// deployment. Claim a bounded lease, without holding a connection during
// the work. A late finisher cannot renew readiness for a replacement.
export async function scheduled(
  task: Task,
  work: () => Promise<{ failed: number }>,
  sql = db(),
) {
  const id = randomUUID();
  const got = await sql`insert into cloud_schedule as s (task, run_id, started_at, due_at)
    values (${task}, ${id}, now(), now() + interval '6 minutes')
    on conflict (task) do update set run_id = excluded.run_id, started_at = excluded.started_at, due_at = excluded.due_at
    where s.due_at <= now() returning 1`;
  if (!got.length) return { skipped: "already scheduled", failed: 0 };
  let success = false;
  try {
    const result = await work();
    success = result.failed === 0;
    return result;
  } finally {
    const delay = success ? intervals[task] : 30;
    await sql`with finished as (
      update cloud_schedule set due_at = started_at + ${delay} * interval '1 second'
      where task = ${task} and run_id = ${id} returning task
    ) insert into cloud_readiness (service, healthy, checked_at)
      select task, ${success}, now() from finished
      on conflict (service) do update set healthy = excluded.healthy, checked_at = excluded.checked_at`;
  }
}

export async function runTask(task: Task) {
  if (!(await tablesReady())) return { skipped: "not ready", failed: 1 };
  return scheduled(task, async () => {
    if (task === "outbox") return drainOutbox();
    await pruneWindows().catch(() => console.error("Could not prune request quotas."));
    return runMonitor();
  });
}
