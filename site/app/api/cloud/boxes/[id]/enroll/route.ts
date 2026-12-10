// POST /api/cloud/boxes/:id/enroll {name}: for a box on a server the customer
// already has. Reserves the name and answers with a one-time code (shown
// once, stored as a hash, good for an hour) for the command that enrols the
// server. Called by /start the moment its payment form completes, so like
// create it confirms the payment with Stripe first; 402 means Stripe hasn't
// confirmed it yet.
import { after } from "next/server";
import { track } from "@shiptiffin/sdk/analytics";
import { ActionError, drainOutbox, enrollBox } from "@/lib/cloud/actions";
import { actionLimit, json, problem, readJson, sameOrigin } from "@/lib/cloud/http";
import { currentAccount } from "@/lib/cloud/session";

export const dynamic = "force-dynamic";

export async function POST(request: Request, { params }: { params: Promise<{ id: string }> }) {
  if (!sameOrigin(request)) return problem(403, "Cross-site request refused.");
  const acct = await currentAccount({ fresh: true });
  if (!acct) return problem(401, "Sign in first.");
  if (!actionLimit(acct.id)) return problem(429, "Too many tries. Wait a few minutes.");
  const body = await readJson<{ name?: unknown }>(request, 1024);
  if (!body) return problem(400, "Bad request.");
  try {
    const { code, name, expires, paidNow } = await enrollBox(acct, (await params).id, body);
    if (paidNow) {
      void track("checkout_completed", undefined, { request });
      after(() => drainOutbox().catch((e) => console.error("outbox", e instanceof Error ? e.message : e)));
    }
    void track("box_enroll_code", undefined, { request });
    return json({ ok: true, code, name, expires });
  } catch (e) {
    if (e instanceof ActionError) return problem(e.status, e.message);
    console.error("enroll box", e instanceof Error ? e.message : e);
    return problem(500, "That didn't work. Try again in a minute.");
  }
}
