// One sliding window per action and account (or visitor). PostgreSQL locks
// the matching row during the upsert, including across rolling deployments.
// Only accepted timestamps are kept. No IP, account ID or request data.
import { createHmac } from "node:crypto";
import { sql } from "../early-access-pg";

type DB = NonNullable<ReturnType<typeof sql>>;
const installs = new WeakMap<DB, Promise<void>>();

async function ensure(db: DB) {
  let ready = installs.get(db);
  if (!ready) {
    ready = db.begin(async tx => {
      await tx`select pg_advisory_xact_lock(810254341, 1)`;
      await tx`create table if not exists website_request_windows (
        bucket text primary key, hits timestamptz[] not null, expires_at timestamptz not null
      )`;
      await tx`create index if not exists website_request_windows_expiry on website_request_windows (expires_at)`;
    }).then(() => {}, err => {
      installs.delete(db);
      throw err;
    });
    installs.set(db, ready);
  }
  await ready;
}

export async function pruneWindows(db = sql()) {
  if (!db) return;
  await ensure(db);
  await db`delete from website_request_windows where expires_at <= now()`;
}

export function quota(scope: string, max: number, windowMs: number) {
  return async (key: string, db = sql()): Promise<boolean> => {
    if (!db) return false;
    await ensure(db);
    // A database credential rotation also retires the previous opaque keys.
    const bucket = createHmac("sha256", process.env.DATABASE_URL ?? "isolated-test")
      .update(JSON.stringify(["website-quota-v1", scope, key])).digest("hex");
    const result = await db`
      insert into website_request_windows as w (bucket, hits, expires_at)
      values (${bucket}, array[statement_timestamp()], statement_timestamp() + ${windowMs} * interval '1 millisecond')
      on conflict (bucket) do update set
        hits = array(select t from unnest(w.hits) t where t > statement_timestamp() - ${windowMs} * interval '1 millisecond')
               || excluded.hits,
        expires_at = greatest(w.expires_at, excluded.expires_at)
      where (select count(*) from unnest(w.hits) t where t > statement_timestamp() - ${windowMs} * interval '1 millisecond') < ${max}
      returning 1`;
    return result.length === 1;
  };
}
