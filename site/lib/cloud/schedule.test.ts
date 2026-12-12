import { test, expect } from "bun:test";
import postgres from "postgres";
import { scheduled } from "./schedule";

test.skipIf(!process.env.TIFFIN_QUOTA_TEST_DB)("timers share leases, retain failed readiness and reject stale completions", async () => {
  const sql = postgres(process.env.TIFFIN_QUOTA_TEST_DB!, { max: 1, prepare: false, onnotice() {} });
  try {
    await sql`create temp table cloud_schedule(task text primary key, run_id uuid, started_at timestamptz, due_at timestamptz)`;
    await sql`create temp table cloud_readiness(service text primary key, healthy boolean, checked_at timestamptz)`;
    let runs = 0;
    const good = async () => { runs++; return { failed: 0 }; };
    const status = async () => (await sql`select healthy from cloud_readiness where service = 'monitor'`)[0]?.healthy;
    await Promise.all([scheduled("monitor", good, sql), scheduled("monitor", good, sql), scheduled("outbox", good, sql)]);
    expect(runs).toBe(2);
    expect(await status()).toBe(true);
    await sql`update cloud_schedule set due_at = now() where task = 'monitor'`;
    await expect(scheduled("monitor", async () => { throw new Error("offline"); }, sql)).rejects.toThrow("offline");
    expect(await status()).toBe(false);
    await sql`update cloud_schedule set due_at = now() where task = 'monitor'`;
    await scheduled("monitor", async () => {
      await sql`update cloud_schedule set run_id = gen_random_uuid() where task = 'monitor'`;
      return { failed: 0 };
    }, sql);
    expect(await status()).toBe(false);
  } finally {
    await sql.end();
  }
});
