# Payments (Cash Register)

Say what is for sale in `tiffin.config.ts`, put a button on the page and ask one question:
has this person paid? The box makes the Stripe checkout, records the sale, lets the buyer
in, emails them a way back, and follows refunds, disputes, renewals and cancellations. You
write no webhook, no table and no Stripe code.

```
buyer -> the button -> Stripe's payment page -> back on your page, open
```

## Sell something

**1. Connect Stripe, once per box.** Every project on the box can then sell.

```sh
tiffin payments connect
```

It asks for an API key and makes the webhook endpoint in Stripe itself. The key is kept
encrypted and never shown again. In the dashboard: a project › **Cash Register** ›
**Connect Stripe**. [Which permissions the key needs](#the-stripe-key).

**2. Say what is for sale.**

```ts
// tiffin.config.ts
services: {
  payments: {
    offers: {
      pack: { price: "29 USD", lasts: "90 days" },
    },
  },
},
```

`tiffin apply` makes the product and price in Stripe. To change a price, change the line:
old buyers keep what they bought.

**3. Add the button.** It works on any page, finished (static) ones included, without JavaScript.

```html
<form method="post" action="/_tiffin/pay/pack">
  <button>Get the pack, $29</button>
</form>
```

The buyer comes back to the page they were on. Add `<input type="hidden" name="back" value="/start">`
to send them elsewhere.

**4. Ask.**

```ts
import { hasPaid } from "@shiptiffin/sdk/payments";

if (!(await hasPaid(request, "pack"))) return Response.redirect(new URL("/pricing", request.url), 303);
```

Pass the request or its headers: `await headers()` in Next.js, `Astro.request` in Astro
(the page must be rendered on demand). A static page can ask from the browser instead:

```js
const { open } = await (await fetch("/_tiffin/pay/access")).json();   // [{ name: "pack", until: "..." }]
```

Use that to show or hide things. What is worth paying for should come from the server,
after `hasPaid`.

## Who has paid

- **Without accounts**, the browser that paid is let in at once. The buyer gets an email
  with a link that opens it on one more device, and `/_tiffin/pay/restore` sends another
  link to the address they paid with. Link to that page from yours ("Already bought?").
- **With [sign-in](https://shiptiffin.com/docs/auth.md)**, a signed-in buyer's purchase belongs to their account and is
  there on every device. Something bought before signing up is theirs too once they sign in
  with the same, verified address.
- **For something of your own**, such as a firm, a team or a document, name it. Check
  yourself that the visitor may act for it:

  ```ts
  const { url } = await checkout(request, "pro", { for: { firm: firm.id } });
  await hasPaid({ firm: firm.id }, "pro");
  ```

Emails go through the project's own [email](https://shiptiffin.com/docs/email.md), so set up its sending domain first:
`tiffin payments status` says when they can't leave the box.

## Memberships

A price that repeats is a subscription:

```ts
offers: {
  monthly: { price: "19 USD / month", gives: "pro", trial: "7 days" },
  yearly:  { price: "190 USD / year", gives: "pro" },
}
```

Both open `pro`, so the code asks `hasPaid(request, "pro")` and never has to know the plan.
`gives` takes a list too: `gives: ["pack", "book"]` for a bundle.

Link members to `/_tiffin/pay/manage`: Stripe's page to change the card, see invoices, switch
between the plans that give the same thing, or cancel. Somebody who subscribes already and
presses another plan's button lands there too, so nobody pays twice.

It stays open to the end of what was paid. When a card fails, it stays open while Stripe
tries again (`grace: false` closes it at once). A trial is given once to an account, a verified
address or a browser.

## Options

`services.payments`:

| | |
|---|---|
| `name`, `icon`, `color` | What the payment page shows: a name, a square picture on your site (`"/icon.png"`) and the button's color. Default: the project's title |
| `statement` | What card statements show after the account's own prefix, at most 12 characters |
| `codes` | `true`: buyers can enter promotion codes made in Stripe |
| `grace` | `false`: a failed renewal closes at once |
| `notify` | A path [told about every sale](#do-something-when-a-sale-happens) |
| `account` | [Another Stripe account](#several-stripe-accounts) by name |
| `test` | `true`: [Stripe's test mode](#test-it) |

Each offer:

| | |
|---|---|
| `price` | `"29 USD"`, `"19 USD / month"`, `"25 USD / 3 months"`, a Stripe price's id, or `"any"`: your code sets it |
| `name`, `description` | What buyers see. Default: from the key |
| `lasts` | `"90 days"`, `"6 months"`, `"1 year"`. Default: for good. Bought again while open, the time is added on |
| `gives` | What it opens. Default: its own key |
| `trial` | `"7 days"` free at the start of a subscription |
| `again` | `true`: somebody who has it can buy it once more (credits) |
| `server` | `true`: only your code can sell it, not a plain form |

## Sell from your own code

For a price worked out per sale, something bought for a firm, or a reference of your own:

```ts
import { checkout } from "@shiptiffin/sdk/payments";

const { url } = await checkout(request, "quote", {   // quote: { price: "any" }
  amount: "149.50 USD",
  name: "Parcel report, 12 Main St",
  ref: report.id,                                    // comes back in access() and notices
  back: `/reports/${report.id}`,
});
return Response.redirect(url, 303);
```

Also `until`, `quantity`, `email`, `trialEnd`, `again`, `codes`, `tax`, `address`, `locale` and
`message`. The answer's `state` is `"checkout"`, `"have"` (they have it already; `url` goes
back to your page) or `"manage"` (they subscribe already).

`access(request)` gives everything that is open, with `until`, `renews`, `failing`, `quantity` and
`ref`. Things sold one by one, such as reports, each come with their own `ref`, the latest first:
sell them with `again: true`, or the second one is refused as already bought. `manage(request, { for })` gives the address of Stripe's page for a holder of your own.

If the box can't answer for a moment, the SDK tries again, then trusts a yes it got in the
last ten minutes, then throws `PaymentsUnavailable`. Show "please try again" for that, never
"please pay".

## Do something when a sale happens

Most sites need nothing here: `hasPaid` is enough. To add credits, ship a box or write to your
own table, give a path. The box posts to it, signed, and keeps trying until it answers `2xx`:

```ts
// tiffin.config.ts: payments: { notify: "/api/paid", ... }
import { verifySale } from "@shiptiffin/sdk/payments";

export async function POST(request: Request) {
  const sale = await verifySale(request);
  if (!sale) return new Response(null, { status: 401 });
  if (sale.event === "paid" && sale.offer === "credits") await addCredits(sale.for, sale.quantity, sale.id);
  return new Response(null, { status: 204 });
}
```

`event` is `paid`, `changed` (and it is open) or `ended`, with a `reason`. A notice can arrive twice, so act on
each `id` once, and ignore a `version` lower than the last one you saw for that order. After
restoring your database to an earlier day, `tiffin payments resend shop --since ...` sends
the notices again with the ids they had.

To write to buyers, or to people who left the checkout and said you may, see
[Mailroom](https://shiptiffin.com/docs/mailroom.md#an-unfinished-checkout).

## Look after buyers

The dashboard's **Cash Register** page lists orders and finds them by email. The same from a
terminal or an agent:

```sh
tiffin payments status shop                       # what is on sale, and anything in the way
tiffin payments orders shop --find ann@example.com
tiffin payments refund shop order_...             # all of it; --amount 500 gives back $5
tiffin payments end shop order_...                # close it now, and cancel the subscription
tiffin payments give shop --offer pack --email ann@example.com
```

Refunding or cancelling in Stripe works as well: the box follows. A full refund or a lost
dispute closes what was bought, and part of a refund leaves it open. A subscription whose
dispute is lost is cancelled too, so nobody pays for what they can't open.

## Test it

In `bun dev` nobody has paid. `TIFFIN_PAYMENTS_DEV=pack` opens what it names.

For the whole way through, connect the account's test mode beside the live one
(`tiffin payments connect` with a key that starts with `rk_test_`) and set `test: true` in a
second project. Card `4242 4242 4242 4242` pays. Test and live orders never mix: a test
purchase opens nothing once `test` is gone.

Previews can't sell, and they see nobody's purchases.

## Several Stripe accounts

One account is the usual case, however many projects sell through it: each project's
orders, prices and events stay apart by themselves, and several boxes can share an account.
For another account, connect it under a name and use that name:

```sh
tiffin payments connect --name studio
```

```ts
payments: { account: "studio", offers: { ... } }
```

Moving a project to another account changes new sales only. Old ones stay where they were
made, and refund and renew there.

## Coming from your own Stripe code

A shared Stripe [webhook source](https://shiptiffin.com/docs/hooks.md#one-source-for-many-projects) with a key can sell as it
is, with nothing to reconnect: `tiffin payments connect --existing <source>`. Bring each old sale
in by its id in Stripe, and it opens for that buyer as if it was sold here:

```sh
tiffin payments import shop --offer pack --session cs_live_...      # or --payment-intent, --subscription
```

Buyers aren't written to. They get in by signing in, or from the restore page. Then delete
the checkout route, the webhook route, the table and the Stripe secrets.

To keep code of your own, take Stripe's events through a [webhook](https://shiptiffin.com/docs/hooks.md).

## The Stripe key

Make a restricted key in Stripe (Developers › API keys) with:

- **Write:** Checkout Sessions, Customer portal, Products, Prices, Subscriptions, Charges and
  Refunds, Webhook Endpoints
- **Read:** Customers, PaymentIntents, Disputes, Invoices, Events, Balance Transactions

`tiffin payments connect`, the plan of a project that starts to sell and `tiffin payments
status` name what the key lacks. Add it to the key in Stripe: it counts at once, and nothing
has to be connected again.

Without write access to Charges and Refunds everything works but the refund button, which
then says where to refund in Stripe.

## What it leaves to Stripe

- **Receipts and invoices.** Turn on Stripe's own emails for them.
- **Tax.** Set up Stripe Tax, then pass `tax: true` to `checkout`.
- **Card details** never touch the box.

Where buyers came from and what they brought in is in [analytics](https://shiptiffin.com/docs/analytics.md#revenue-with-stripe).
