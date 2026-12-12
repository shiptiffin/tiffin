// The control plane's tables in the website's Postgres. The provisioner
// (Go) creates them (internal/cloud/schema.sql) and runs the jobs queued
// here; this file is the website's half.
import { randomBytes } from "node:crypto";
import type postgres from "postgres";
import { sql } from "../early-access-pg";
import type { BillingPatch, BillingRepo, BoxBilling } from "./billing";
import type { CheckoutAttempt, CheckoutRepo } from "./checkout";
import type { OutboxRow, OutboxStore } from "./outbox";
import type { BackupReport } from "./readiness";
import type { Call } from "./hetzner";

type Sql = postgres.Sql;
type Tx = postgres.TransactionSql;

export function db(): Sql {
  const s = sql();
  if (!s) throw new Error("no DATABASE_URL");
  return s;
}

let tablesSeen = false;
/** Whether the worker has created the tables yet. */
export async function tablesReady(): Promise<boolean> {
  if (tablesSeen) return true;
  const s = sql();
  if (!s) return false;
  try {
    // The worker applies the schema; this build needs its newest columns too.
    const [r] = await s`select to_regclass('public.cloud_jobs') is not null and to_regclass('public.cloud_outbox') is not null
      and exists (select 1 from information_schema.columns where table_name = 'cloud_boxes' and column_name = 'enroll_config') as ok`;
    tablesSeen = Boolean(r?.ok);
  } catch {
    return false;
  }
  return tablesSeen;
}

export function newBoxId(): string {
  const a = "abcdefghijklmnopqrstuvwxyz234567";
  const b = randomBytes(14);
  let s = "box_";
  for (const x of b) s += a[x % 32];
  return s;
}

export type BoxStatus = "awaiting_payment" | "paid" | "provisioning" | "cert_pending" | "active" | "failed" | "deleting" | "deleted" | "released";

export type BoxRow = {
  id: string;
  user_id: string;
  email: string;
  name: string | null;
  status: BoxStatus;
  plan_status: string;
  cancel_at_period_end: boolean;
  current_period_end: Date | null;
  first_paid_at: Date | null;
  extras_paused_at: Date | null;
  stripe_customer_id: string | null;
  stripe_subscription_id: string | null;
  checkout_session_id: string | null;
  checkout_url: string | null;
  checkout_expires_at: Date | null;
  checkout_attempt: CheckoutAttempt | null;
  refunded_at: Date | null;
  founding: boolean;
  hetzner_server_id: string | null;
  hetzner_volume_id: string | null;
  hetzner_firewall_id: string | null;
  server_type: string | null;
  location: string | null;
  ipv4: string | null;
  ipv6: string | null;
  generation: number;
  token_fingerprint: string | null;
  signin_code: string | null;
  signin_expires_at: Date | null;
  dns_state: "none" | "pending" | "live" | "removed" | "parked" | "killed";
  last_heartbeat_at: Date | null;
  last_heartbeat_ip: string | null;
  heartbeat_refused_at: Date | null;
  heartbeat_refused_why: string | null;
  last_version: string | null;
  failing: string[];
  health_failures: number;
  health_checked_at: Date | null;
  ready_at: Date | null;
  installed_at: Date | null;
  attention: string | null;
  attention_at: Date | null;
  handoff_closed_at: Date | null;
  signin_requested_at: Date | null;
  down_alerted_at: Date | null;
  heartbeat_alerted_at: Date | null;
  killed_at: Date | null;
  kill_reason: string | null;
  released_at: Date | null;
  /** When the delete_server job finished; data_deleted: whether the data volume went too. */
  deleted_at: Date | null;
  data_deleted: boolean | null;
  /** The latest paid invoice (from Stripe's events): amount in cents, currency, when. */
  last_charge_cents: number | null;
  last_charge_currency: string | null;
  last_charge_at: Date | null;
  /** When the subscription ended, as Stripe says. */
  plan_ended_at: Date | null;
  /** The public half of the box's own X25519 key, from its check-ins: off-site credentials are sealed to it. */
  backup_key: string | null;
  backup_report: BackupReport | null;
  /** Off-site backup credentials the provisioner sealed to backup_key (we can't read them), and when they expire. */
  offsite_sealed: string | null;
  offsite_expires_at: Date | null;
  /** When the box's off-site folder is emptied (7 days after it was deleted or released), and when it was. */
  offsite_purge_after: Date | null;
  offsite_purged_at: Date | null;
  /** The owner's SSH keys installed at setup (public keys' facts only), as the worker recorded them. */
  ssh_keys: InstalledKey[];
  /** The server's host keys seen during setup, as known_hosts lines (for <name>.shiptiffin.app and the IPv4). */
  host_keys: string | null;
  /** Whether the box's firewall lets port 22 in (to keys only): set at setup with keys, or by the open-ssh job. */
  ssh_open: boolean;
  /** hetzner: a server we made in the customer's Hetzner project. own: a server they already had, which enrolled itself. */
  provider: "hetzner" | "own";
  /** An enrolment (lib/cloud/enroll.ts): the hash of its one-time code, when the code runs out, the address the server asked from, and the settings the provisioner signed for it. */
  enroll_hash: string | null;
  enroll_expires_at: Date | null;
  enroll_ip: string | null;
  enroll_config: string | null;
  created_at: Date;
};

/** One of cloud_boxes.ssh_keys: what the box was given, never a private key. */
export type InstalledKey = { type: string; fingerprint: string; bits?: number; source: string; added: string };

export type JobRow = {
  delete_data: boolean;
  id: number;
  box_id: string;
  kind: string;
  status: "queued" | "running" | "done" | "failed";
  steps: { at: string; text: string }[];
  error: string | null;
  created_at: Date;
  finished_at: Date | null;
};

export type CallRow = { at: Date; method: string; path: string; status: number | null; ms: number | null; error: string | null; purpose: string };

export const boxesFor = (userId: string) =>
  db()<BoxRow[]>`select * from cloud_boxes where user_id = ${userId} order by created_at`;

export async function boxFor(id: string, userId: string): Promise<BoxRow | null> {
  const [b] = await db()<BoxRow[]>`select * from cloud_boxes where id = ${id} and user_id = ${userId}`;
  return b ?? null;
}

export async function boxById(id: string): Promise<BoxRow | null> {
  const [b] = await db()<BoxRow[]>`select * from cloud_boxes where id = ${id}`;
  return b ?? null;
}

/** A box waiting for its first payment, made fresh or reused (one per account: a unique index settles two tabs). */
export async function pendingBox(userId: string, email: string): Promise<BoxRow> {
  const s = db();
  await s`insert into cloud_boxes (id, user_id, email) values (${newBoxId()}, ${userId}, ${email.toLowerCase()}) on conflict do nothing`;
  const [b] = await s<BoxRow[]>`select * from cloud_boxes where user_id = ${userId} and status = 'awaiting_payment'`;
  return b!;
}

export async function customerFor(userId: string): Promise<string | null> {
  const [c] = await db()`select stripe_customer_id from cloud_customers where user_id = ${userId}`;
  return (c?.stripe_customer_id as string | undefined) ?? null;
}

export async function foundingCount(): Promise<number> {
  const [r] = await db()`select count(*)::int as n from cloud_founding_claims`;
  return Number(r?.n ?? 0);
}

export async function nameTaken(name: string): Promise<boolean> {
  const [r] = await db()`select 1 from cloud_boxes where name = ${name}`;
  return Boolean(r);
}

/** Queues a job (a sealed token travels with it until the job ends, two hours at most). */
export async function enqueue(boxId: string, kind: string, args: Record<string, unknown>, tokenSealed: string | null, tx?: Tx): Promise<number> {
  const s = tx ?? db();
  const [j] = await s`insert into cloud_jobs (box_id, kind, args, token_sealed, token_expires_at)
    values (${boxId}, ${kind}, ${s.json(args as any)}, ${tokenSealed}, ${tokenSealed ? new Date(Date.now() + 2 * 3_600_000) : null}) returning id`;
  return Number(j!.id);
}

export async function latestJob(boxId: string, kinds?: string[]): Promise<JobRow | null> {
  const s = db();
  const [j] = kinds
    ? await s<JobRow[]>`select id, box_id, kind, status, steps, error, created_at, finished_at, coalesce(args->'deleteData' = 'true'::jsonb, false) as delete_data from cloud_jobs where box_id = ${boxId} and kind = any(${kinds}) order by id desc limit 1`
    : await s<JobRow[]>`select id, box_id, kind, status, steps, error, created_at, finished_at, coalesce(args->'deleteData' = 'true'::jsonb, false) as delete_data from cloud_jobs where box_id = ${boxId} order by id desc limit 1`;
  return j ?? null;
}

export async function verifiedInventory(jobId: number): Promise<boolean> {
  const [row] = await db()`select 1 from cloud_jobs where id = ${jobId} and kind = 'delete_server' and (checkpoint ? 'verified_inventory' or args->'resume' = 'true'::jsonb)`;
  return Boolean(row);
}

export async function jobsBusy(boxId: string): Promise<boolean> {
  const [r] = await db()`select 1 from cloud_jobs where box_id = ${boxId} and status in ('queued', 'running') limit 1`;
  return Boolean(r);
}

export const callsFor = (boxId: string, limit = 200) =>
  db()<CallRow[]>`select at, method, path, status, ms, error, purpose from cloud_hetzner_calls where box_id = ${boxId} order by at desc, id desc limit ${limit}`;

export async function recordCall(boxId: string, purpose: string, c: Call): Promise<void> {
  try {
    await db()`insert into cloud_hetzner_calls (box_id, purpose, at, method, path, status, ms, error)
      values (${boxId}, ${purpose}, ${c.at}, ${c.method}, ${c.path}, ${c.status}, ${c.ms}, ${c.error})`;
  } catch (e) {
    console.error("record a Hetzner call", e instanceof Error ? e.message : e);
  }
}

/** Stripe customer id and box id per account, for the billing portal. */
export async function portalCustomer(userId: string): Promise<string | null> {
  const [r] = await db()`select coalesce((select stripe_customer_id from cloud_customers where user_id = ${userId}),
    (select stripe_customer_id from cloud_boxes where user_id = ${userId} and stripe_customer_id is not null order by created_at desc limit 1)) as c`;
  return (r?.c as string | null) ?? null;
}

/** Queues an email or Stripe action once per (box, kind, key); true the first time. */
export async function outbox(boxId: string, kind: string, key: string, params: Record<string, unknown> = {}, tx?: Tx | Sql): Promise<boolean> {
  const s = tx ?? db();
  const rows = await s`insert into cloud_outbox (box_id, kind, key, params) values (${boxId}, ${kind}, ${key}, ${s.json(params as any)}) on conflict do nothing returning 1`;
  return rows.length > 0;
}

/** An outbox row's state: done means sent (the mail server accepted it), failed means given up on, dropped means not sent on purpose. */
export async function outboxState(boxId: string, kind: string, key: string): Promise<{ status: "queued" | "done" | "failed" | "dropped"; doneAt: Date | null } | null> {
  const [r] = await db()`select status, done_at from cloud_outbox where box_id = ${boxId} and kind = ${kind} and key = ${key}`;
  return r ? { status: r.status, doneAt: r.done_at ?? null } : null;
}

/** Tries a failed outbox row again from the start. */
export async function retryOutbox(boxId: string, kind: string, key: string): Promise<void> {
  await db()`update cloud_outbox set status = 'queued', attempts = 0, next_attempt_at = now(), done_at = null
    where box_id = ${boxId} and kind = ${kind} and key = ${key} and status = 'failed'`;
}

/**
 * Use the committed payment event as proof of consent for that subscription.
 * The worker's durable failure notice catches a setup retried between polls.
 * A managed upload is confirmed by the sanitized heartbeat's last successful
 * copy, independently of whether the owner saved their passphrase.
 * The unique outbox key makes concurrent monitor passes safe.
 */
export async function queueMilestones(s: Tx | Sql = db()): Promise<number> {
  const rows = await s`insert into cloud_outbox (box_id, kind, key)
    select b.id, milestone.kind, ''
    from cloud_boxes b
    join cloud_outbox paid on paid.box_id = b.id and paid.kind = 'checkout_completed'
      and paid.key = b.stripe_subscription_id and paid.status <> 'dropped'
    cross join lateral (values
      ('box_live', b.status = 'active' or b.ready_at >= paid.created_at),
      ('box_setup_failed', b.status = 'failed' or exists (
        select 1 from cloud_outbox f where f.box_id = b.id and f.kind = 'setup_failed' and f.created_at >= paid.created_at
      )),
      ('first_managed_backup', b.status = 'active' and b.backup_report->>'state' = 'managed'
        and b.backup_report->>'lastCopyAt' ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z$')
    ) as milestone(kind, confirmed)
    where b.checkout_attempt->'track' = 'true'::jsonb and milestone.confirmed
    on conflict (box_id, kind, key) do nothing returning 1`;
  return rows.length;
}

export function pgOutbox(): OutboxStore {
  const s = db();
  return {
    async claim(limit) {
      return s<OutboxRow[]>`with due as (select id from cloud_outbox where status = 'queued' and next_attempt_at <= now() order by id limit ${limit} for update skip locked),
        claimed as (update cloud_outbox o set next_attempt_at = now() + interval '10 minutes' from due where o.id = due.id returning o.*)
        select c.id::int as id, c.box_id, c.kind, c.key, c.params, c.attempts, coalesce(b.email, '') as email, b.name, b.last_heartbeat_at, b.extras_paused_at,
          b.kill_reason, b.stripe_subscription_id, b.status as box_status,
          b.checkout_attempt->'track' = 'true'::jsonb as analytics_allowed,
          b.deleted_at, b.founding, b.first_paid_at, b.refunded_at, b.last_charge_cents, b.last_charge_currency, b.last_charge_at, b.plan_ended_at, b.ssh_keys, b.provider,
          c.created_at from claimed c left join cloud_boxes b on b.id = c.box_id order by c.id`;
    },
    async done(id) {
      await s`update cloud_outbox set status = 'done', done_at = now(), attempts = attempts + 1, last_error = null where id = ${id}`;
    },
    async retry(id, attempts, next, error) {
      await s`update cloud_outbox set attempts = ${attempts}, next_attempt_at = ${next}, last_error = ${error} where id = ${id}`;
    },
    async fail(id, attempts, error) {
      await s`update cloud_outbox set status = 'failed', attempts = ${attempts}, last_error = ${error}, done_at = now() where id = ${id}`;
    },
    async drop(id, why) {
      await s`update cloud_outbox set status = 'dropped', last_error = ${why}, done_at = now() where id = ${id}`;
    },
    queue: (boxId, kind, key, params) => outbox(boxId, kind, key, params, s),
    async requeueStripe() {
      const rows = await s`update cloud_outbox set status = 'queued', next_attempt_at = now(), done_at = null
        where status = 'failed' and left(kind, 7) = 'stripe_' returning 1`;
      return rows.length;
    },
  };
}

/** Checkout attempts and sessions (checkout.ts). */
export function pgCheckout(userId: string): CheckoutRepo<BoxRow> {
  const s = db();
  return {
    locked: (boxId, fn) =>
      s.begin(async (tx) => {
        const [b] = await tx<BoxRow[]>`select * from cloud_boxes where id = ${boxId} and user_id = ${userId} for update`;
        if (!b) throw new Error("no such box");
        return fn(b, async (a) => {
          await tx`update cloud_boxes set checkout_attempt = ${tx.json(a as any)}, updated_at = now() where id = ${boxId}`;
        });
      }) as any,
    async saveSession(boxId, attemptId, cs, expires) {
      await s`update cloud_boxes set checkout_session_id = ${cs.id}, checkout_url = ${cs.url ?? null}, checkout_expires_at = ${expires}, updated_at = now()
        where id = ${boxId} and checkout_attempt->>'id' = ${attemptId}`;
    },
  };
}

// ---- billing ----

type BillingRow = BoxRow;

const toBilling = (b: BillingRow): BoxBilling => ({
  id: b.id,
  userId: b.user_id,
  email: b.email,
  name: b.name,
  status: b.status,
  planStatus: b.plan_status,
  firstPaidAt: b.first_paid_at,
  extrasPausedAt: b.extras_paused_at,
  dnsState: b.dns_state,
  generation: Number(b.generation),
  stripeCustomerId: b.stripe_customer_id,
  stripeSubscriptionId: b.stripe_subscription_id,
  founding: b.founding,
  trackCheckout: b.checkout_attempt?.track === true,
});

function pgBillingTx(tx: Tx | Sql): BillingRepo {
  const repo: BillingRepo = {
    transaction: async (fn) => fn(repo),
    async firstTime(id, type, created) {
      const rows = await tx`insert into cloud_stripe_events (id, type, created) values (${id}, ${type}, ${created}) on conflict do nothing returning 1`;
      return rows.length > 0;
    },
    async lockBox({ boxId, subscriptionId }) {
      // Locked for the rest of the event, so two events for one box run one after the other.
      const [b] = await tx<BillingRow[]>`select * from cloud_boxes
        where (${boxId ?? null}::text is not null and id = ${boxId ?? null}) or (${subscriptionId ?? null}::text is not null and stripe_subscription_id = ${subscriptionId ?? null})
        order by (id = ${boxId ?? ""}) desc limit 1 for update`;
      return b ? toBilling(b) : null;
    },
    async update(boxId, p: BillingPatch) {
      const set: Record<string, unknown> = {};
      if (p.status !== undefined) set.status = p.status;
      if (p.planStatus !== undefined) set.plan_status = p.planStatus;
      if (p.firstPaidAt !== undefined) set.first_paid_at = p.firstPaidAt;
      if (p.extrasPausedAt !== undefined) set.extras_paused_at = p.extrasPausedAt;
      if (p.stripeCustomerId !== undefined) set.stripe_customer_id = p.stripeCustomerId;
      if (p.stripeSubscriptionId !== undefined) set.stripe_subscription_id = p.stripeSubscriptionId;
      if (p.founding !== undefined) set.founding = p.founding;
      if (p.cancelAtPeriodEnd !== undefined) set.cancel_at_period_end = p.cancelAtPeriodEnd;
      if (p.currentPeriodEnd !== undefined) set.current_period_end = p.currentPeriodEnd;
      if (p.refundedAt !== undefined) set.refunded_at = p.refundedAt;
      if (p.lastCharge) Object.assign(set, { last_charge_cents: p.lastCharge.cents, last_charge_currency: p.lastCharge.currency, last_charge_at: p.lastCharge.at });
      if (p.planEndedAt !== undefined) set.plan_ended_at = p.planEndedAt;
      if (Object.keys(set).length === 0) return;
      set.updated_at = new Date();
      await tx`update cloud_boxes set ${tx(set as any)} where id = ${boxId}`;
    },
    async claimFounding(boxId) {
      await tx`insert into cloud_founding_claims (box_id) values (${boxId}) on conflict do nothing`;
    },
    async saveCustomer(userId, email, customerId) {
      await tx`insert into cloud_customers (user_id, email, stripe_customer_id) values (${userId}, ${email}, ${customerId})
        on conflict (user_id) do update set stripe_customer_id = excluded.stripe_customer_id, email = excluded.email`;
    },
    async enqueue(boxId, kind, args = {}) {
      await tx`insert into cloud_jobs (box_id, kind, args) values (${boxId}, ${kind}, ${tx.json(args as any)})`;
    },
    outbox: (boxId, kind, key, params) => outbox(boxId, kind, key, params, tx),
    async log(boxId, what, subscriptionId, detail = {}) {
      await tx`insert into cloud_billing_log (box_id, what, subscription_id, detail) values (${boxId}, ${what}, ${subscriptionId}, ${tx.json(detail as any)})`;
    },
  };
  return repo;
}

/** The billing repo: each event in its own transaction. */
export function pgBilling(): BillingRepo {
  const s = db();
  const outer = pgBillingTx(s);
  return { ...outer, transaction: (fn) => s.begin((tx) => fn(pgBillingTx(tx))) as any };
}
