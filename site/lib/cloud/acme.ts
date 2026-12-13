// A managed box's wildcard certificate (internal/mod/managed/challenge.go).
// The box asks for one certificate for *.<name>.shiptiffin.app; the CA wants
// proof in DNS, and the zone is ours. The box sends the answer here, with
// its licence; the provisioner, which alone holds the zone's token, publishes
// it at _acme-challenge.<name>.shiptiffin.app and removes it afterwards
// (cloud_acme, internal/cloud/worker.go RunChallenges). The name comes from
// the box's row, never from the request, so a box can only ever write that
// one record of its own.
import { extrasOn, UNMANAGED } from "./billing";
import * as q from "./db";
import type { Licence } from "./licence";
import { fromBox } from "./monitor";

/** A DNS-01 answer: the base64url of a SHA-256 digest, nothing else. */
export const CHALLENGE = /^[A-Za-z0-9_-]{43}$/;
/** Answers one box may have waiting or published at once (a certificate needs one or two). */
export const MAX_CHALLENGES = 6;

/** How long a failed answer is reported as failed before asking again retries it. */
export const RETRY_SECONDS = 30;

export type ChallengeState = "pending" | "live" | "failed" | "removed";
export type ChallengeAnswer = { state: ChallengeState; error?: string };
export type ChallengeRefusal = { status: number; why: string };

type ChallengeBox = Pick<q.BoxRow, "status" | "plan_status" | "first_paid_at" | "extras_paused_at" | "generation" | "ipv4" | "ipv6" | "killed_at" | "name">;

/**
 * Why a box gets no answer published, or null when it does. The same rules as
 * a check-in that counts (the current setup's licence, from the box's own
 * address), plus a paid subscription: the wildcard is one of the managed extras.
 * A box still being set up asks too: it wants its certificate before its first check-in.
 */
export function challengeRefusal(box: ChallengeBox | null, l: Pick<Licence, "gen">, ip: string | null | undefined): ChallengeRefusal | null {
  if (!box || UNMANAGED.has(box.status)) return { status: 403, why: "This box is not managed by ShipTiffin." };
  if ((l.gen ?? 0) !== Number(box.generation)) return { status: 403, why: "This box's ShipTiffin licence was replaced by a newer setup." };
  if (!fromBox(ip, box.ipv4, box.ipv6)) return { status: 403, why: "The request did not come from the box's own address." };
  if (box.killed_at) return { status: 403, why: "This box's shiptiffin.app address is turned off." };
  if (!box.name) return { status: 409, why: "The box has no name yet." };
  if (box.status !== "provisioning" && box.status !== "cert_pending" && box.status !== "active") return { status: 409, why: `The box is ${box.status}.` };
  if (!extrasOn(box.plan_status, Boolean(box.first_paid_at)) || box.extras_paused_at) {
    return { status: 402, why: "The ShipTiffin subscription is not active. Each app gets its own certificate instead; renew at shiptiffin.com/account." };
  }
  return null;
}

let tableSeen = false;
/** Whether the provisioner has created cloud_acme yet (it applies the schema when it starts). */
export async function challengesReady(): Promise<boolean> {
  if (tableSeen) return true;
  try {
    const [r] = await q.db()`select to_regclass('public.cloud_acme') is not null as ok`;
    tableSeen = Boolean(r?.ok);
  } catch {
    return false;
  }
  return tableSeen;
}

const shown = (state: string, error: string | null): ChallengeAnswer =>
  state === "live" ? { state: "live" } : state === "failed" ? { state: "failed", error: error ?? "It could not be published." } : { state: "pending" };

/**
 * set: asks for an answer to be published and says how far that is. Asking
 * again for the same answer only reads its state (the box asks every two
 * seconds until it is live); half a minute after a failure it tries again.
 * remove: asks for it to be removed. Removing needs only the box's own
 * licence and address: it only ever takes a record away.
 */
export async function challenge(l: Licence, ip: string | null | undefined, op: unknown, value: unknown): Promise<ChallengeAnswer | ChallengeRefusal> {
  if (op !== "set" && op !== "remove") return { status: 400, why: "op must be set or remove." };
  if (typeof value !== "string" || !CHALLENGE.test(value)) return { status: 400, why: "value is not a DNS-01 answer." };
  const box = await q.boxById(l.box);
  const s = q.db();
  if (op === "remove") {
    if (!box || (l.gen ?? 0) !== Number(box.generation) || !fromBox(ip, box.ipv4, box.ipv6)) return { status: 403, why: "Not this box." };
    await s`update cloud_acme set state = 'remove', updated_at = now() where box_id = ${box.id} and value = ${value}`;
    return { state: "removed" };
  }
  const no = challengeRefusal(box, l, ip);
  if (no || !box) return no ?? { status: 403, why: "This box is not managed by ShipTiffin." };
  const [n] = await s`select count(*)::int as n from cloud_acme where box_id = ${box.id} and value <> ${value}`;
  if (Number(n?.n ?? 0) >= MAX_CHALLENGES) return { status: 429, why: "Too many certificate answers are waiting for this box. They clear within the hour." };
  const [made] = await s`insert into cloud_acme (box_id, generation, value) values (${box.id}, ${Number(box.generation)}, ${value})
    on conflict (box_id, value) do nothing returning id`;
  if (made) return { state: "pending" };
  const [row] = await s`select state, error, updated_at < now() - make_interval(secs => ${RETRY_SECONDS}) as old from cloud_acme where box_id = ${box.id} and value = ${value}`;
  if (!row) return { state: "pending" };
  // A failure is told for a while (the box stops asking when it hears it); a later ask tries again.
  if (row.state === "remove" || (row.state === "failed" && row.old)) {
    await s`update cloud_acme set state = 'wanted', error = null, claimed_at = null, generation = ${Number(box.generation)}, updated_at = now()
      where box_id = ${box.id} and value = ${value} and state = ${row.state as string}`;
    return { state: "pending" };
  }
  return shown(String(row.state), (row.error as string | null) ?? null);
}
