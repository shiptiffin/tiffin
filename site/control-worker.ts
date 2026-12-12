// Runs in a supervised worker app, independent of the public Next.js app.
// Separate loops keep an overdue probe from holding up billing retries.
import { setTimeout as sleep } from "node:timers/promises";
import { runTask, type Task } from "./lib/cloud/schedule";
import { db } from "./lib/cloud/db";

const stop = new AbortController();
for (const signal of ["SIGTERM", "SIGINT"]) process.once(signal, () => stop.abort());

async function loop(task: Task) {
  do {
    try {
      const result = await runTask(task);
      if (result.failed) console.error(task, "failed", result.failed);
      else if (!("skipped" in result)) console.info(task, "complete");
      if (result.failed && once) process.exitCode = 1;
    } catch {
      console.error(task, "could not complete");
      if (once) process.exitCode = 1;
    }
    if (once || stop.signal.aborted) return;
    await sleep(15_000, undefined, { signal: stop.signal }).catch(() => {});
  } while (!stop.signal.aborted);
}

const once = process.argv.includes("--once");
await Promise.all([loop("monitor"), loop("outbox")]);
if (process.env.DATABASE_URL) await db().end({ timeout: 5 });
