// POST /api/stripe/webhook: Stripe's events for box subscriptions. The
// signature is checked over the raw body; each event is handled once, by
// retrieving the subscription from Stripe (lib/cloud/billing.ts). The
// endpoint in Stripe: https://shiptiffin.com/api/stripe/webhook with
// checkout.session.completed, checkout.session.async_payment_succeeded,
// checkout.session.async_payment_failed, customer.subscription.created,
// customer.subscription.updated, customer.subscription.deleted, invoice.paid,
// invoice.payment_failed and charge.refunded.
import { readText } from "@/lib/cloud/body";
import { after } from "next/server";
import { drainOutbox, stripe } from "@/lib/cloud/actions";
import { handleEvent, type StripeEvent } from "@/lib/cloud/billing";
import { pgBilling, tablesReady } from "@/lib/cloud/db";
import { verifyStripeSignature } from "@/lib/cloud/stripe";

export const dynamic = "force-dynamic";

export async function POST(request: Request) {
  const secret = process.env.STRIPE_WEBHOOK_SECRET?.trim();
  if (!secret) return new Response("webhooks are not set up", { status: 503 });
  const raw = await readText(request, 512_000);
  if (raw === null) return new Response("too big", { status: 413 });
  if (!verifyStripeSignature(raw, request.headers.get("stripe-signature"), secret)) {
    return new Response("bad signature", { status: 400 });
  }
  let ev: StripeEvent;
  try {
    ev = JSON.parse(raw);
  } catch {
    return new Response("bad body", { status: 400 });
  }
  if (!(await tablesReady())) return new Response("not ready", { status: 503 }); // Stripe retries
  try {
    await handleEvent(pgBilling(), stripe(), ev);
  } catch (e) {
    console.error("stripe webhook", ev.type, ev.id, e instanceof Error ? e.message : e);
    return new Response("failed; retry", { status: 500 });
  }
  // Emails and Stripe actions the event asked for, once Stripe has its answer
  // (they are committed in the outbox; the cron retries what fails).
  after(async () => {
    try {
      await drainOutbox();
    } catch (e) {
      console.error("outbox", e instanceof Error ? e.message : e);
    }
  });
  return Response.json({ received: true });
}
