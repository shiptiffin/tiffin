// A server the customer already has, at any provider, becomes their managed
// box by enrolling itself (the provisioner's side: internal/cloud/enroll.go).
// After payment /start shows one command with a one-time code. Run on the
// customer's computer, it has the server ask here, from its own address, with
// the code; the provisioner points <name>.shiptiffin.app at that address and
// signs a licence; the server fetches it and installs Tiffin as a managed
// box. We never get a login to the server, and hold no key for its provider.
// Only the code's hash is stored, and the code stops working after an hour
// or at the box's first check-in, whichever comes first.
import { createHash, randomBytes } from "node:crypto";
import { isIPv4 } from "node:net";
import { extrasOn, UNMANAGED } from "./billing";
import * as q from "./db";
import { boxDomain } from "./names";

/** How long an enrol command works. */
export const ENROLL_MINUTES = 60;

export const ENROLL_CODE = /^tfe_[a-f0-9]{40}$/;
export const newEnrollCode = () => `tfe_${randomBytes(20).toString("hex")}`;
export const enrollHash = (code: string) => createHash("sha256").update(code).digest("hex");

const NOT_PUBLIC: [number, number][] = (
  [
    ["0.0.0.0", 8], ["10.0.0.0", 8], ["100.64.0.0", 10], ["127.0.0.0", 8], ["169.254.0.0", 16], ["172.16.0.0", 12], ["192.0.0.0", 24], ["192.0.2.0", 24],
    ["192.168.0.0", 16], ["198.18.0.0", 15], ["198.51.100.0", 24], ["203.0.113.0", 24], ["224.0.0.0", 3],
  ] as [string, number][]
).map(([ip, bits]) => [toInt(ip), bits]);

function toInt(ip: string): number {
  return ip.split(".").reduce((n, part) => n * 256 + Number(part), 0);
}

/** Whether ip is an IPv4 address the internet can reach (the provisioner checks the same: PublicIPv4). */
export function publicIPv4(ip: string | null | undefined): ip is string {
  if (!ip || !isIPv4(ip)) return false;
  const n = toInt(ip);
  return !NOT_PUBLIC.some(([base, bits]) => Math.floor(n / 2 ** (32 - bits)) === Math.floor(base / 2 ** (32 - bits)));
}

export type EnrollAnswer =
  | { state: "pending"; step?: string }
  | { state: "failed"; error: string }
  | { state: "ready"; name: string; domain: string; managed: Record<string, unknown> };
export type EnrollRefusal = { status: number; why: string };

type EnrollBox = Pick<
  q.BoxRow,
  "name" | "status" | "provider" | "plan_status" | "first_paid_at" | "killed_at" | "ready_at" | "enroll_expires_at" | "enroll_ip" | "enroll_config"
>;

const BAD_CODE = "This code is not valid, or it ran out. Get a new command at shiptiffin.com/start.";

/**
 * What a server's request means (pure). start: the server asks to become
 * the box. poll: it asks how far that is. "start": record its address and
 * queue the enrolment. "read": answer from the row. busy: a job of the box
 * is queued or running.
 */
export function enrollDecision(box: EnrollBox | null, op: unknown, ip: string | null | undefined, busy: boolean, now = new Date()): EnrollRefusal | "start" | "read" {
  if (op !== "start" && op !== "poll") return { status: 400, why: "op must be start or poll." };
  if (!box || box.provider !== "own" || !box.name || !box.enroll_expires_at || box.enroll_expires_at <= now || UNMANAGED.has(box.status)) return { status: 403, why: BAD_CODE };
  if (!publicIPv4(ip)) {
    return { status: 400, why: `The request came from ${ip ?? "an unknown address"}. The server has to ask over IPv4, from a public address of its own.` };
  }
  if (box.killed_at) return { status: 403, why: "This box was turned off after an abuse report. Write to hello@shiptiffin.com." };
  if (box.ready_at || box.status === "active") return { status: 409, why: "This box is already set up." };
  if (!extrasOn(box.plan_status, Boolean(box.first_paid_at))) return { status: 402, why: "This box's subscription is not active. Renew it at shiptiffin.com/account." };
  const same = box.enroll_ip === ip;
  if (op === "poll") {
    if (box.status === "paid" || (box.status === "failed" && !box.enroll_ip)) return { status: 409, why: "Ask to start first." };
    return same ? "read" : { status: 403, why: "Another server asked for this box since. Get a new command at shiptiffin.com/start." };
  }
  if (box.status !== "paid" && box.status !== "failed" && same) return "read"; // the same server asked again
  if (busy) return { status: 409, why: "Something is still running for this box. Try again in a minute." };
  return "start";
}

/** The answer for a box whose enrolment is under way or over (pure). */
export function enrollState(box: Pick<q.BoxRow, "name" | "status" | "enroll_config">, job: Pick<q.JobRow, "status" | "steps" | "error"> | null): EnrollAnswer {
  if (box.status === "failed") {
    const last = job?.steps.at(-1)?.text.replace(/^Stopped: /, "");
    return { state: "failed", error: job?.error ?? last ?? "The enrolment stopped." };
  }
  if (box.status === "cert_pending" && box.enroll_config) {
    try {
      return { state: "ready", name: box.name!, domain: boxDomain(box.name!), managed: JSON.parse(box.enroll_config) };
    } catch {}
  }
  return { state: "pending", step: job?.steps.at(-1)?.text };
}

/** A server asks, with its code, from the address ip. */
export async function enrollAsk(code: unknown, op: unknown, ip: string | null | undefined): Promise<EnrollAnswer | EnrollRefusal> {
  if (typeof code !== "string" || !ENROLL_CODE.test(code)) return { status: 403, why: BAD_CODE };
  const s = q.db();
  const [box] = await s<q.BoxRow[]>`select * from cloud_boxes where enroll_hash = ${enrollHash(code)}`;
  const d = enrollDecision(box ?? null, op, ip, box ? await q.jobsBusy(box.id) : false);
  if (typeof d === "object") return d;
  if (d === "start") {
    const started = await s.begin(async (tx) => {
      const rows = await tx`update cloud_boxes set status = 'provisioning', enroll_ip = ${ip!}, enroll_config = null, updated_at = now()
        where id = ${box!.id} and enroll_hash = ${enrollHash(code)} and provider = 'own' and ready_at is null
          and status in ('paid', 'failed', 'provisioning', 'cert_pending') returning id`;
      if (rows.length === 0) return false;
      await q.enqueue(box!.id, "enroll", { name: box!.name, ip }, null, tx);
      return true;
    });
    return started ? { state: "pending" } : { status: 409, why: "This box changed meanwhile. Run the command again." };
  }
  return enrollState(box!, await q.latestJob(box!.id, ["enroll"]));
}
