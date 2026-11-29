# Taking payments with Stripe

Tiffin has no payments module. Stripe Checkout takes the payment, the box's
[webhook inbox](hooks.md) takes Stripe's event and hands it to your app, a route
records it in your Postgres, and your app reads that table. Nothing here needs more
than a route handler, a SQL file and two secrets. The examples use Web `Request` and
`Response`, so they fit Next route handlers, Astro endpoints and Hono alike.

```
buyer -> POST /api/checkout -> Stripe Checkout -> buyer pays
Stripe -> /_tiffin/hooks/shop.stripe -> POST /api/stripe/event -> row in `access` -> app checks `access`
```

## Secrets

Make a restricted key in Stripe (Developers › API keys › Create restricted key) with
only these permissions: Checkout Sessions write, Customers write, Products read,
Prices read, PaymentIntents read, Charges read. Make the prices in Stripe and note
their ids. The webhook's signing secret goes to the box, not to your app (see
[Webhook](#webhook)).

```bash
tiffin secrets set shop STRIPE_SECRET_KEY --value "$(pbpaste)"      # rk_live_... on the clipboard
tiffin secrets set shop STRIPE_PRICE_PRO --value price_1Abc...      # ids are not secret
```

Copy the value to your clipboard in the Stripe dashboard and run the command. The
value never appears in a transcript or in shell history, and an agent can run the same
line without seeing the key. For a second app on the same Stripe account, move the
values inside the box:

```bash
tiffin secrets copy blog --from shop --names STRIPE_SECRET_KEY
```

Use `rk_test_` keys and test prices until you go live. See [secrets in agents](agents.md#starting-a-new-project-from-what-you-have).

```ts
// lib/stripe.ts
import Stripe from "stripe";
export const stripe = new Stripe(process.env.STRIPE_SECRET_KEY!, { apiVersion: "<the version your stripe package pins>", maxNetworkRetries: 2 });
```

Pin the API version so a Stripe-side default change never alters what your app reads.

## Checkout

Send the buyer to a Checkout Session. No account is needed first: the email they type
at Checkout is their access, and they sign in with it afterwards.

```ts
// POST /api/checkout
export async function POST(request: Request) {
  const { plan } = await request.json();                      // validate against your own list
  const price = { once: process.env.STRIPE_PRICE_ONCE, pro: process.env.STRIPE_PRICE_PRO }[plan as string];
  if (!price) return Response.json({ error: "unknown_plan" }, { status: 400 });

  const origin = new URL(process.env.TIFFIN_URL!).origin;     // this deploy's own address
  const session = await stripe.checkout.sessions.create({
    mode: plan === "pro" ? "subscription" : "payment",        // one-time or recurring
    line_items: [{ price, quantity: 1 }],
    allow_promotion_codes: true,
    metadata: { app: "shop", plan },                          // read again in the webhook
    ...(plan === "pro"
      ? { subscription_data: { metadata: { app: "shop", plan } } }
      : { customer_creation: "always", payment_intent_data: { metadata: { app: "shop", plan } } }),
    success_url: `${origin}/welcome?session_id={CHECKOUT_SESSION_ID}`,
    cancel_url: `${origin}/pricing`,
  });
  return Response.json({ url: session.url });                 // the browser goes to session.url
}
```

`TIFFIN_URL` is the public URL of the deploy that handles the request, production or
preview, so the buyer comes back to the host they started on. A plain HTML form can post
to the route too; answer `303` with `Location: session.url`.

If the buyer is already signed in with a verified email, pass `customer_email` so
Checkout fills it in. Never trust the success page as proof of payment: it only says
the buyer came back. The webhook grants access.

`metadata.app` on the session, its payment intent and its subscription lets every later
event (a refund, a renewal) find this app when one Stripe account serves several.

## Webhook

Declare a Stripe hook in `tiffin.config.ts`. The box checks Stripe's signature, keeps
each event once and POSTs it to your route as a signed job, retried until it answers
`2xx`.

```ts
hooks: { stripe: { verify: "stripe", path: "/api/stripe/event" } }
```

Apply, then add the endpoint in Stripe (Developers › Webhooks) at
`https://<your box>/_tiffin/hooks/shop.stripe` and subscribe it to the events below.
`tiffin hooks status` prints the URL. Give the box the endpoint's `whsec_`:

```bash
tiffin hooks sources set-secret shop.stripe --value "$(pbpaste)"
```

Until it is set, the box answers Stripe `503` and Stripe retries, so nothing is lost.
Several apps on one Stripe account share one endpoint instead: see
[one source for many projects](hooks.md#one-source-for-many-projects).

Keep the route **outside `/api/auth/`**. The box reserves that path and requests under it
never reach your app.

```ts
// POST /api/stripe/event
import type Stripe from "stripe";
import { verifyHook } from "@shiptiffin/sdk/hooks";

export async function POST(request: Request) {
  const hook = await verifyHook<Stripe.Event>(request, process.env.TIFFIN_QUEUE_SIGNING_SECRET!);
  if (!hook) return new Response("bad signature", { status: 401 });
  const event = hook.event;                                   // Stripe's event, as Stripe sent it

  switch (event.type) {
    case "checkout.session.completed":
    case "checkout.session.async_payment_succeeded": {
      const s = event.data.object;
      if (s.metadata?.app !== "shop") break;                  // the Stripe account may serve other products
      if (s.payment_status !== "paid" && s.payment_status !== "no_payment_required") break; // bank debits finish later
      const email = (s.customer_details?.email ?? s.customer_email ?? "").trim().toLowerCase();
      if (!email) break;
      const pi = typeof s.payment_intent === "string" ? s.payment_intent : s.payment_intent?.id ?? null;
      await sql`
        insert into access (email, plan, stripe_session_id, stripe_payment_intent, amount, currency)
        values (${email}, ${s.metadata.plan}, ${s.id}, ${pi}, ${s.amount_total ?? 0}, ${s.currency ?? "usd"})
        on conflict (stripe_session_id) do nothing`;           // deliveries repeat: safe to run twice
      break;
    }
    case "charge.refunded": {
      const c = event.data.object;
      const pi = typeof c.payment_intent === "string" ? c.payment_intent : c.payment_intent?.id;
      if (pi && c.refunded) await sql`update access set refunded_at = now() where stripe_payment_intent = ${pi} and refunded_at is null`;
      break;                                                  // a partial refund (c.refunded false) keeps access
    }
  }
  return new Response(null, { status: 204 });                 // a throw above answers 500: the box retries
}
```

Answer `2xx` for events you ignore and `489` for one you never want again. Any other
answer, or a crash, retries with backoff; an event that runs out of retries is
dead-lettered and `tiffin hooks replay <id>` sends it again.

**Recurring plans** need more events. Add `customer.subscription.updated`,
`customer.subscription.deleted`, `invoice.paid` and `invoice.payment_failed`, and store the
subscription id and its `current_period_end`. Access then lasts until the period end
you last saw, and each `invoice.paid` moves it forward.

## The access table

A plain SQL migration, run by the app's `release` command, which gets
`DIRECT_DATABASE_URL` (see [Migrations and preview databases](apps.md#migrations-and-preview-databases)).

```sql
-- db/migrations/001_access.sql
create table if not exists access (
  id bigserial primary key,
  email text not null check (email = lower(email)),
  plan text not null,
  stripe_session_id text not null unique,        -- the idempotency key
  stripe_payment_intent text,
  amount integer not null default 0,             -- smallest currency unit
  currency text not null default 'usd',
  expires_at timestamptz,                        -- null: never expires
  refunded_at timestamptz,
  created_at timestamptz not null default now()
);
create index if not exists access_email_idx on access (email);
create index if not exists access_payment_intent_idx on access (stripe_payment_intent);
```

```ts
apps: { web: { framework: "next", release: "node scripts/migrate.mjs" } }
```

`scripts/migrate.mjs` reads `db/migrations/*.sql` in name order and applies each file
once in a transaction, recording it in a table of your own (`schema_migrations`). Use
any migration tool you like instead; the table is the part that matters.

Connect from the app through the pooled `DATABASE_URL` with postgres.js and
`prepare: false`, as in [Connecting from your app](data.md#connecting-from-your-app).
Never create objects in the `tiffin_auth` schema or with a `tiffin` prefix: they belong to the box.

## Linking a payment to a signed-in user

The webhook does not need a user. It records the buyer's verified, lowercased email.
At request time, the rule is: the signed-in user's **verified** email has a row that is
not refunded and not expired.

```ts
import { getSession } from "@shiptiffin/sdk/auth";

export async function hasAccess(request: Request) {
  const s = await getSession(request);
  if (!s?.user?.emailVerified) return false;                   // an unverified address proves nothing
  const rows = await sql`
    select 1 from access
    where email = ${String(s.user.email).toLowerCase()} and refunded_at is null
      and (expires_at is null or expires_at > now()) limit 1`;
  return rows.length > 0;
}
```

The buyer pays, then signs in (or signs up) with the same address, and the row is
found. Checking the verified flag matters: otherwise anyone could sign up with someone
else's address and claim their purchase.

If you would rather create the account when the payment arrives, so the buyer gets a
sign-in email straight away, `@shiptiffin/sdk/auth` has `getUserByEmail(email)` and
`createUser({ email, name?, emailVerified? })` for calling from the webhook. This is
new; see [sign-in](auth.md) for how accounts work before relying on it. Matching by
email at request time needs neither and is the simpler default.

## Organizations and seats

For per-seat plans, make the subscription belong to an organization (see
[sign-in](auth.md), `organizations: true`). Store the organization id in the Checkout
metadata, set `quantity` to the member count, and when members join or leave call
`stripe.subscriptions.update` with the new quantity. Check access by the user's
active organization, not by email.

## Testing

- **Previews use the project's secrets**, so a preview with a live key takes real
  money. Each preview gets its own copy of the database unless the project sets
  `previews: "shared"`; the secrets are shared either way. Use test keys while building.
- **Sign-in mail from a preview** reaches real users like production's ([previews](auth.md#previews)). Sign in on a preview with an address you own.
- **Test a live price** with a 100% promotion code (a coupon that makes the total zero). Checkout then reports `payment_status: "no_payment_required"` and the webhook grants access, which the handler above allows for.
- **Webhook events go to production**, not to previews. The URL is the box's, so it stays the same when the app's domain changes. To try the handler first, send a test event from Stripe and read it with `tiffin hooks events show <id>`.

## What the box does not do

- No tax. Turn on Stripe Tax and set `automatic_tax: { enabled: true }` on the session if you must collect it.
- No invoices, receipts or dunning beyond what Stripe sends. Configure them in Stripe.
- No refund button. Refund in the Stripe dashboard; the `charge.refunded` event reaches your webhook and closes access.
- No customer portal. Create a Stripe billing portal session yourself if buyers need to manage a subscription.
- No stored card data. It never touches the box.
