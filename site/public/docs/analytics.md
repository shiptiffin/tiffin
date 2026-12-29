# Analytics

The box counts visits to every app of every project: analytics is always there
(list it in `services` only to set `retentionDays`). Page views need no script, nothing is sent to anyone else,
and no cookie banner is needed for it: there are no cookies.

```ts
// tiffin.config.ts
services: { analytics: { retentionDays: 365 } },  // how long visits are kept (default 365)
```

That is **Basic** analytics, on for every project. **Marketing attribution**, off until a
person turns it on, adds campaign tags, the source of each sign-up and, with Stripe
connected, of each payment: see [Marketing attribution](#marketing-attribution).

## How it counts

- **Page views come from the box's edge.** Every request to an app passes the
  edge, which logs it. A request counts as a page view when it is a `GET` for a
  top-level page (`Sec-Fetch-Dest: document`) that answered 2xx or 304 and is not
  a prefetch or prerender. Markdown copies of pages (`.md`, fetched by AI
  agents) are files, not page views. Server-rendered and static pages count without any
  code, and ad blockers cannot hide them.
- **Bots are dropped**: crawlers, link previews, monitors, headless browsers and
  scripts, matched by user agent with the [isbot](https://github.com/omrilotan/isbot)
  list plus a few heuristics (a link in the user agent, no `Accept-Language`
  header, which every browser sends). So are requests from the IP ranges of cloud
  and hosting providers (AWS, Google Cloud, Azure, DigitalOcean, Hetzner, Linode,
  Oracle, OVH, Alibaba), where crawlers, AI agents and scrapers run and people
  rarely browse from; loopback and private addresses still count. Visits sent by
  sites on [Matomo's referrer spam list](https://github.com/matomo-org/referrer-spam-list)
  are dropped too. The script sends nothing from browsers driven by test tools
  (WebDriver, Selenium, Cypress). `tiffin status` shows how many were dropped.
- **Scrapers dressed as browsers are dropped at the edge.** Some send a browser's
  user agent and headers from home IP addresses, a new one for each page. How
  they speak HTTP gives them away, so an edge page view is not counted when:
  it came over HTTP/1.0 or 1.1 on HTTPS (every browser uses HTTP/2 or 3 there;
  not checked when a proxy or CDN sits in front of the edge); its
  `Accept-Encoding` is written without spaces (`gzip,deflate,br`), as HTTP
  libraries do and browsers never do; it has `Sec-Fetch-Dest` but no
  `Sec-Fetch-Site` (browsers send both); its `Sec-CH-UA` names
  `HeadlessChrome`; it is a typed address loaded with `Cache-Control: no-cache`
  by Chromium on Linux that names no browser brand (headless Chromium with its
  cache off); or it followed a link on the project's
  pages (its `Referer` is one of them) from an IP address and browser that had
  loaded nothing from the project in the last 6 to 12 hours. The last check is
  off for the first half hour after the box starts. A person whose IP address
  changes in the middle of a visit (a phone switching networks, iCloud Private
  Relay) loses the page views after the change, but was already counted as a
  visitor. People behind a corporate proxy or antivirus that rewrites HTTPS
  traffic as HTTP/1.1 are not counted from the edge.
- **Visitors** are a hash of the project, the IP address and the user agent with
  a salt that changes every day and is deleted after 48 hours, so a person on two
  apps of a project is one visitor of the project. The IP and user agent are
  never stored. A visitor on two different days counts as two visitors, by
  design: days cannot be linked, and a period's visitors are the sum of each
  day's.
- **Sessions** end after 30 minutes without a page view; one going on at
  midnight UTC carries on into the new day. Bounce rate is the share of sessions
  with one page view; visit duration is the time from a session's first to its
  last page view.
- **Sources**: a visit from another of the project's own apps or hosts is not a
  referral, and neither is coming back from a payment provider's checkout or billing
  page (Stripe, Lemon Squeezy, Polar, Paddle, PayPal, Dodo, GoCardless): the visit keeps
  the source that brought it. Google and Yandex mean their search pages;
  `mail.google.com` or `docs.google.com` show as themselves.
- Browsers that send [Global Privacy Control](https://globalprivacycontrol.org)
  are not counted at all (page views, script events and `track()` with a
  request). Do Not Track is not read: browsers have dropped it.
- Query strings are dropped. With marketing attribution, `utm_*` and `ref` tags are kept
  (Basic analytics keeps no campaign tags). Countries come from
  [DB-IP Lite](https://db-ip.com) (IP Geolocation by DB-IP, CC BY 4.0); browsers,
  systems and devices from [uap-core](https://github.com/ua-parser/uap-core).
- Days are UTC.

## Journeys and clicks

The edge adds one small script to every app's pages, so clicks, forms and time on a page
are recorded without any code or deploy:

```sh
tiffin analytics paths --project shop --period 7d       # landing pages, exits, clicks, forms, sources
tiffin analytics journeys --project shop --outcome bounced   # single visits, step by step
tiffin analytics journeys --project shop --who customers     # people who had bought before
tiffin analytics box-journeys                                # every project, a line each
```

`paths` adds the visits up: how far they got and whether they were by new or returning
people; the same for each landing page, source and campaign; how long pages were read, how
far down they were seen and where people went next; the pages visits end on; the buttons
and links clicked, with those clicked again and again because nothing happened; and forms
begun against forms sent. `journeys` follows single visits from page to page, with the
details of custom events (which plan, which exam) and questions to the
[front desk](https://shiptiffin.com/docs/front-desk.md). Both take the same filters as the overview, and `--version KEY:b`
keeps the visits that were given one version of an [experiment](https://shiptiffin.com/docs/experiments.md). In the dashboard
they are under **Analytics › Journeys**, and every project's together under **Journeys**.

Each visit counts once, at the furthest it got:

| Outcome | Means |
|---|---|
| `bounced` | Saw one page and did nothing on it |
| `left` | Looked around and left |
| `goal` | Reached the last step of the project's funnel |
| `signed_up` | Sent a `Signup`, `Subscribe`, `Lead` or similar event |
| `bought` | Sent a `Purchase` or similar event, or Stripe reported its checkout paid |

- Events a page sends by itself don't count as doing something: those in its first three
  seconds, and names such as `offer_seen` or `pricing_view`. Loading a page again is
  still one page.
- Journeys and [marketing attribution](#marketing-attribution) read the same visits.
  Attribution says which source, ad or link brought each buyer; journeys say what they did
  on the way. With the [first-visit cookie](#the-first-visit-cookie) a visit also shows
  whether its visitor had been here, signed up or bought before. Without it, or for
  visitors in the EU, EEA and UK, visits on different days stay unlinked.
- Only visits where a browser said what happened are in them. One that loaded pages and said
  nothing is counted apart, as `silent`: mostly scrapers that call themselves Chrome, with
  the few people who asked not to be tracked. The overview still counts it.
- Recorded: the words on a button or link (long numbers and email addresses masked), where a link goes, a
  form's name, seconds in view, scroll depth and errors in the browser, which also become
  [issues](https://shiptiffin.com/docs/observe.md#errors). Never recorded: what people type, or the page's content.
- A label that repeats what the visitor typed on the page, or a file's name, is not
  recorded. Put `data-tiffin-private` on lists of people or other private data that your
  server sends, to keep clicks inside them out.
- Browsers sending Global Privacy Control or Do Not Track, visitors who used the site's
  opt-out link (`/_tiffin/opt-out`), and test tools record nothing.
- The script is `/_tiffin/site.js` on the app's own host. The edge adds it only to HTML pages it loads
  for a visitor, and not where the page's content security policy would refuse it. An app
  opts out by answering with the header `X-Tiffin-Scripts: off`.

## The script (optional)

For single-page apps, custom events, outbound link clicks and file downloads, add
the optional script to your pages. Run `tiffin analytics setup --project shop`
for your exact tag and examples.

```html
<script defer src="https://t.<box domain>/script.js"></script>
```

Give a button or link a fixed label for the action it starts.

```html
<button type="button" data-tiffin-event="signup_clicked">Sign up</button>
```

Start with a letter and use up to 120 ASCII letters, digits, underscores
or hyphens. The name `pageview` is reserved. The nearest tag wins over
an automatic outbound or download event. The tag sends the event name
with the page origin and path. Keep form values and user identifiers
out of names and properties.

For a custom action, call the tracker when the action succeeds. Record
the same outcome in one place to avoid counting it twice.

```js
tiffin.track("Signup", { plan: "pro" })
```

The script reports client-side navigations only; the first load of each page is
already counted at the edge. A navigation is a change of path: a change to the
query string alone (filters, search) is not a page view. If a page is *not*
served by the box (a static site elsewhere), add `data-initial` to the tag so the
script counts the first load too; a page the browser prerenders counts once the
visitor opens it. It uses no cookies and no storage.

## Server events

Apps of the project get `TIFFIN_ANALYTICS_URL`, `TIFFIN_ANALYTICS_KEY` and
`TIFFIN_ANALYTICS_SCRIPT`:

```ts
import { track } from "@shiptiffin/sdk/analytics";

await track("Signup", { plan: "pro" }, { request }); // joins the visitor's session
await track("Invoice paid", { amount: 49 });        // an event without a visitor
```

`track()` never throws and does nothing when analytics is off, so the same code
runs in development. An event sent without a request (no IP address or user
agent) counts as a visitor and a visit of its own.

## Sign-ups

Projects with sign-in (`services.auth`) count a `Signup` event for every new account,
with no code: the box's sign-in engine reports it, and it joins the visit it happened
in, so the events view and every filter (source, page, country) show where sign-ups
come from. In Basic analytics it is only an event, linked to no account.

## Marketing attribution

```ts
services: { analytics: { attribution: {} } },  // campaigns and signups on, no cookie
services: { analytics: { attribution: { signups: false, firstVisitCookie: "outside-eu" } } },
```

Attribution answers "which sources and campaigns bring us customers". With it on:

- **Campaigns** (`campaigns`, default on): `utm_source`, `utm_medium`, `utm_campaign`
  (and `utm_term`, `utm_content`) and `ref` tags are kept, and filter everything like any
  other dimension. A tag that names a known site is that site: `utm_source=google` and a
  click from google.com are both Google.
- **Sign-ups** (`signups`, default on): each new account keeps where the visit it signed
  up in came from: the source, the referrer site, the campaign tags, the first page and
  the country. A visit is found when the sign-up comes from the same browser and network
  within 30 minutes of its last page; moving between the project's apps is one visit. An
  account made with a sign-in link opened elsewhere (another device) has no visit. Your
  server code reads it with the app's analytics key:

  ```ts
  import { attribution } from "@shiptiffin/sdk/analytics";
  const a = await attribution(user.id); // { visit: { source, utmCampaign, landing, ... }, first?, matched } or null
  ```

  Deleting an account deletes its attribution.
- **Payments**: connect Stripe and every payment is linked to the account (or the visit)
  that paid: see [Revenue](#revenue).
- **First-visit cookie** (`firstVisitCookie`, default `"off"`): see
  [The first-visit cookie](#the-first-visit-cookie).

**Only a person turns it on.** It links visits to people, so API keys can plan the
change but not apply it (`403`, "an API key can't turn on marketing attribution"); people
in the dashboard and the owner token can. The plan step says it is turning
attribution on and names the privacy text's version, so History records what the person
was shown. Turning it off stops it and disconnects Stripe. The payments stay; what links
visits, sign-ups and payments to people is deleted 30 days later, as the privacy text
says, unless you turn it on again. `tiffin analytics delete shop --what people` (or
`sales`) removes it at once. Anyone whose browser sends Global Privacy Control is left
out of all of it.

**Your privacy policy has to say so.** Attribution is marketing measurement, which the
cookie-free exemption for audience measurement doesn't cover (CNIL, 2025). The box writes
the text for your settings:

```bash
tiffin analytics privacy --project shop   # Markdown, its version and a hash that changes with the text
```

The dashboard shows it when you turn attribution on, and again whenever a setting changes it.

### Revenue

Connect Stripe and every payment is linked to the account, or the visit, that paid, so
revenue, new customers, conversion rate and revenue per visitor break down by source,
campaign, first page and country. It needs attribution on.

**A project that sells with [payments](https://shiptiffin.com/docs/payments.md)** needs none of the steps below: its sales
count by themselves, except those in Stripe's test mode.

With Stripe code of your own, revenue reads Stripe through the project's Stripe [hook](https://shiptiffin.com/docs/hooks.md): its own source, or
its share of a box-wide one.

1. Add a Stripe hook to `tiffin.config.ts` and apply. Without a `path`, events stay on
   the box for analytics and are not sent to the app:

   ```ts
   hooks: { stripe: { verify: "stripe" } }    // or { source: "payments" } for a shared source
   ```

   Add `https://<your box>/_tiffin/hooks/shop.stripe` as an endpoint in Stripe and set its
   secret with `tiffin hooks sources set-secret shop.stripe`.
2. Give the source a **restricted key**: Developers › API keys › Create restricted key,
   then **Powering an integration you built** and **Choose your own**. Set **Read** on
   Events, PaymentIntents, Charges and Refunds, Invoices, Subscriptions, Checkout Sessions,
   Products, Balance and Customers, and leave everything else at None:

   ```bash
   tiffin hooks sources set-key shop.stripe --value "$(pbpaste)"
   ```

3. Connect:

   ```bash
   tiffin analytics stripe connect --project shop
   ```

The box then counts each Stripe event routed to the project and imports the last 12
months of payments, refunds and subscriptions with the source's key. On a shared source
it imports only what routes to this project. `tiffin analytics stripe status` shows the
connection, the import and any warning. Connecting again runs a failed import again.
`tiffin analytics stripe disconnect` stops counting; the payments, the hook and its key stay.

Connections made before hooks created their own webhook endpoint at `/_tiffin/stripe`.
That path now answers `410`. Connect again once the project has a Stripe hook: the old
endpoint is deleted from Stripe and the revenue already imported stays.

**One Stripe account, several apps.** A project's own Stripe source sees all of the
account's payments. A shared source with `metadata.app` routing (see [hooks](https://shiptiffin.com/docs/hooks.md))
splits them by app. To narrow further, choose which products count: **Counts › Change** on the Revenue tab, or

```bash
tiffin analytics stripe products --project shop                                  # the products, their payments, which count
tiffin analytics stripe products set --project shop --products prod_123,prod_456 # only these (add --no-product for payments with none)
tiffin analytics stripe products set --project shop --all                        # every payment again (the default)
```

A payment's products come from its subscription, invoice or Checkout line items; a charge
made outside them has none. Refunds and MRR follow the choice, and changing it takes effect
at once: nothing is imported again. With **Products: Read** the list shows every product by
name.

**How a payment finds its customer**, in order (each payment records which one worked):

1. `metadata.tiffin_user` on the Checkout Session and its subscription: the account id.
   Set it and matching is exact. `client_reference_id` counts too, but only when it is an
   account of the project: apps often keep their own ids there (an order, a cart).

   ```ts
   await stripe.checkout.sessions.create({
     ...,
     metadata: { tiffin_user: session.user.id },
     subscription_data: { metadata: { tiffin_user: session.user.id } },
   });
   ```

2. The Stripe customer's email, matched to an account of the project's sign-in.
3. The visit the buyer came back to from Checkout (a page with `?session_id=cs_...`, as
   Stripe's success URL sends): credited to that visit, with no account.
4. An earlier payment by the same Stripe customer: credited like the first.

A payment is a **renewal** when it continues a subscription. Buying again is a new payment.

The rest show as unmatched, with the reason; `tiffin analytics revenue match` tries again
(after you add `metadata.tiffin_user`, say).

```bash
tiffin analytics revenue --project shop --period 30d                # last touch: the visit that paid
tiffin analytics revenue --project shop --period 30d --touch first  # first touch: where each customer first came from
```

Amounts are in the Stripe account's currency: a payment in another currency counts as
what Stripe settled it for (its balance transaction), so totals never mix currencies.
Refunds count against the payment they refund. MRR is the active subscriptions'
prices per month, less their discounts while those last: a subscription with a discount
counts at the share of its list price its latest invoice billed (a free plan counts
nothing). Agents get `analytics_revenue` and the `analytics_stripe_*` tools.

**Other payment providers**: send each payment from your server instead. It is ignored
while Stripe is connected, so nothing counts twice:

```ts
import { revenue } from "@shiptiffin/sdk/analytics";
await revenue({ id: order.id, amount: 1999, currency: "eur", user: user.id }, { request });
```

`amount` is in the currency's smallest unit; `refund: "<id of the payment>"` records a
refund, `renewal: true` a subscription going on. Without `user`, the request's visit gets the credit.

### The first-visit cookie

Without a cookie, a visitor who came from Hacker News on Monday and signs up on Thursday
is credited to Thursday's visit (often "direct" or Google). `firstVisitCookie` remembers
the first visit for 90 days:

- The box's edge sets one first-party cookie, `tiffin_first_visit` (a random code;
  `HttpOnly`, `Secure`, `SameSite=Lax`, 90 days), on page loads. Your app's code doesn't
  change. The account then keeps both: where its first visit came from (`first`) and where
  its sign-up visit came from (`visit`).
- **`"outside-eu"`**: never set for visitors in the EU, EEA or UK (or anywhere the country
  database doesn't know). No banner is needed.
- **`"ask-eu"`**: visitors there get it only once they agree. Add the prompt to your pages;
  it shows only to visitors who need asking and haven't answered, and
  `tiffinConsent.open()` shows it again for a "Change my choice" link:

  ```html
  <script defer src="/_tiffin/consent.js"></script>
  ```

- Never with Global Privacy Control. `/_tiffin/opt-out` on every host of the app stops it
  and deletes what it remembered; the privacy text links it.
- It also tells [journeys](#journeys-and-clicks) which visits are one person's: whether they
  had been here before, and signed up or bought. Opting out unlinks them,
  `tiffin analytics delete --what people` unlinks everyone, and after 90 days visits are
  unlinked by themselves.
- Turning it on needs a person, like attribution itself.

## Web Vitals

How fast pages feel to real visitors: Largest Contentful Paint (LCP), Interaction
to Next Paint (INP), Cumulative Layout Shift (CLS), First Contentful Paint (FCP)
and Time to First Byte (TTFB). In Next.js, render `<WebVitals />` once in the
root layout:

```tsx
// app/layout.tsx
import { WebVitals } from "@shiptiffin/sdk/next/vitals";

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <body>
        <WebVitals />
        {children}
      </body>
    </html>
  );
}
```

It takes Next's own measurements (`useReportWebVitals`) and reports each page
under its route (`/products/[id]`, not `/products/42`). Anywhere else, call
`reportWebVitals()` from `@shiptiffin/sdk/vitals` in browser code; it measures with the
browser's performance observers, no library needed.

Both send one beacon per page load, when the page is hidden, to `/_tiffin/vitals`
on the page's own origin: the box answers that path on every app host, so there
is no extra host, no CORS and nothing for an ad blocker to match. A beacon is
JSON, `{"path": "/pricing", "metrics": {"LCP": 1840, "CLS": 0.02}}` (milliseconds;
CLS has no unit), at most 4 KB. Bots are dropped, and one address may send 60
beacons a minute (6,000 for the whole box). Query strings are dropped and IDs in
paths become `[id]`.

The box keeps no raw samples: each sample adds one to a bucket 5% wide, per app,
day, page and metric, so the 75th percentile (the figure Google rates) and the
share of good samples come from a few small rows a day, accurate to about 2.5%.
Each app keeps at most 200 pages a day; more count as `(other)`. They follow the
service's `retentionDays`.

```bash
tiffin analytics vitals --project shop --period 30d   # p75 and rating per metric, per page and per day
```

## Reading it

The dashboard's Analytics page shows a period (24 hours to 90 days, or days you
choose) against the one before it, by hour or by day, for the whole project or
one app. Choosing a row anywhere (a page, a source, a country, a browser)
filters the whole page; filters stay in the address, so a filtered view can be
shared. Filters select whole visits: a source or UTM tag by the visit's first
page view, entry and exit pages by its first and last page, a page by any page
it viewed (and then only that page's views are counted), and country, browser,
system and device by the visitor.

```bash
tiffin analytics overview --project shop --period 7d   # today, yesterday, 24h, 7d, 30d, 90d, 12mo, or --from/--to
tiffin analytics overview --project shop --period 30d --country DE --source Google --interval hour
tiffin analytics realtime --project shop               # the last 5 and 30 minutes
tiffin analytics events --project shop --period 30d    # custom events and their properties
```

Agents get the same as MCP tools (`analytics_overview`, `analytics_box`, `analytics_realtime`,
`analytics_events`, `analytics_next`, `analytics_funnel`, `analytics_vitals`, `analytics_setup`, `analytics_privacy`). Paths, referrers and event names come from
visitors, so tools mark their output as untrusted data.

### What happened next?

Open **Analytics → Overview** and select a page or event under **What
happened next?** You can also use the arrow on a page or event row.
For example, do people who check an answer try another exercise, read
the explanation, or visit pricing? You can start with pages alone.

```bash
tiffin analytics next --project school --app web --after page:/practice --period 7d

tiffin analytics next --project school --app web --after answer_checked \
  --entry /practice --events explanation_opened,next_exercise,checkout_started --json
```

Agents can call `analytics_next` directly. The dashboard, CLI and MCP use
the same read operation at `GET /v1/analytics/next`. Choose a public path
with the exact trailing slash or a fixed event name. Keep names free of
identifiers. Paths with sensitive segments, long identifiers and other
unsupported observations are grouped as unclassified.

* **Reach** counts visits with the starting step at least once, out of
  visits with a recorded page in the chosen range. Each app is separate.
  `withoutPage` counts excluded groups such as unlinked server events.
* **Next** counts the next different page or selected action after the
  first occurrence in each reached visit. Repeats of the starting step
  are skipped. The optional `events` list selects up to 30 custom events.
  Pages always count. Use `entry` to choose a landing audience. The
  single-page filter would hide later steps, so the dashboard clears
  it for this report and the API rejects it.
* **Later** is an ordered funnel. Choose two steps to check whether a
  visit eventually reached the second, even with other activity between.

Each reached visit contributes exactly one outcome. The report groups
the tail after 20 named outcomes. It separates simultaneous steps with
unclear order, visits still open, visits cut off by the end of the range,
and visits with no further observation after 30 minutes of inactivity.
Even unselected events extend activity. Results reflect recorded times.
A blocked request or a return on another device can leave a gap.

Check source coverage separately. A retained campaign tag, a referral
and an unknown source partition the reached visits. Unknown includes
direct arrivals. These counts cannot establish paid clicks or revenue.
Read the ad platform for spend and the payment ledger for orders.

If the app sends a second event for the same action, add only those
exact copies to `services.analytics.excludedEvents`, for example
`excludedEvents: ["paid_answer_checked"]`. This setting skips them only
in next-step reports. Collection and ordered funnels stay unchanged.
No prefix is reserved. Configuring journeys leaves retention, cookies
and Attribution as they were.

### Ordered funnels

In **Analytics → Overview**, open **Funnel** in the Events panel. Choose
2 to 12 steps in the order you expect visitors to take them. You can start
with pages alone. Basic analytics already counts page views. Add custom
events to see what happens on a page, such as adding an item to a cart.
Copy the dashboard URL to share the steps and filters with a teammate
who has project access.

```bash
tiffin analytics funnel --project shop --app web --period 7d \
  --steps page:/,page:/pricing,page:/start

tiffin analytics funnel --project shop --app web --period 7d \
  --steps page:/product,add_to_cart,checkout_start
```

The CLI reserves `page:` for an exact path, including any trailing slash.
Use the path shown in Overview without a host, query or fragment. Separate
steps with commas. Each step is case-sensitive and can use up to 120 bytes
including the prefix. Commas in paths or event names are unsupported.

Each row counts visits that reached that step after all earlier steps. If 100
visits viewed a product, 40 added an item and 30 started checkout, the last row
shows 30 `sessions`, 10 `dropped`, a `stepRate` of 0.75 and a `conversionRate`
of 0.30 from the first step. A zero denominator gives a rate of zero.

All steps must occur in one app session inside the chosen range. A visit
counts once per step. Other activity may happen in between. Repeating a
step requires another occurrence. A drop means the next step was missing
in the recorded order. Visitors may take another route, return later or
block a request. Requests sent together can arrive out of order.

Use `--entry` to select visits by landing page. A `--page` filter keeps only
hits on that path, so clear it when measuring a journey across pages.
Overview filters also work on `GET /v1/analytics/funnel`. Filtering by
campaign requires that campaign tags were being kept during those visits.
Building a funnel does not change your Attribution settings.

### A primary funnel for the project

Decide what counts as success. For a practice app it might be the first
completed exercise. For a paid plan, use a confirmed payment from your
payment system. A checkout click measures intent. An asynchronous webhook
can arrive outside the visit, so reconcile revenue separately.

Try the sequence with `--steps`. To show one funnel on Overview and let
agents read it by default, merge the following field into the existing
`services.analytics` in `tiffin.config.ts`. Keep the surrounding settings.

```ts
funnel: {
  name: "First exercise",
  steps: ["page:/practice", "first_answer", "exercise_completed"],
},
```

Review the config with `tiffin plan` and apply through your normal project
workflow. This describes a query over existing data. It adds no collection
and can be changed without deleting events. The last step is the conversion.
Changing a definition recomputes both periods with the new steps.

```bash
tiffin analytics funnel --project shop --period 7d --json
tiffin analytics funnel --project shop --period 7d --device mobile --json
```

Agents can call `analytics_funnel` directly in the default MCP tool set.
Other analytics tools are available through `run` or `tiffin mcp --tools all`.
Pass `steps` to `analytics_funnel` to explore another route
without saving it. If a project has no definition, inspect the pages in
`analytics_overview` and names in `analytics_events` first. The
`analytics_setup` tool provides the project's script and examples.

Read `summary.started` and `summary.completed` before the rate. Compare
`previous` over equally complete periods. The `largestDrop` value picks
the transition that lost the most visits by count, with the first winning
ties. Each step's `observedSessions` counts visits reaching that step in
any order. Zero calls for a check of tags, filters, traffic and dates.
A large difference from `sessions` can reveal an alternate path. Verify
the path, test one change and measure it again with the same definition.

### Every project at once

The dashboard's **Analytics** page (in the main menu, beside Usage) shows the
whole box: visitors and page views for the last 24 hours, 7 days or 30 days
against the period before, a chart of them over time, and one row per project,
most visitors first, with its trend, visitors, page views, change and top
source. A project nobody visited is listed at zero. A row opens that project's
own Analytics page.

```bash
tiffin analytics box                # the last 7 days
tiffin analytics box --period 30d   # 24h, 7d or 30d
```

Each project's numbers are the ones its own overview gives for the same
period. Visitors are counted per project, so a person who visits two projects
counts in both, and the box's total is the sum of its projects. It mixes every
project's data, so it needs a key for all projects.

## Privacy

You can link this section from your privacy policy, or copy it.

This section covers Basic analytics. With marketing attribution on, use the text
`tiffin analytics privacy` prints instead: it adds what attribution keeps.

**What is collected.** For each page view: the page's address without its query
string, the site that sent the visitor (its name
only, such as "news.ycombinator.com", never the full address), the country, the
kind of browser, operating system and device, and the time. Custom events add
their name and the properties the site's own code sends. Visitors are told apart
by a code computed from the site, the visitor's IP address and browser string,
and a secret that changes every day; the code can't be turned back into either,
and each day's secret is deleted within 48 hours, so visits on different days
can't be linked, even by us, unless the [first-visit cookie](#the-first-visit-cookie) is on.

**What is not collected.** Unless you turn the first-visit cookie on, no cookies, and
nothing else is stored on or read back from the visitor's device. No IP addresses or browser strings are stored.
No location finer than the country. No names, email addresses or account IDs
(in page addresses, email addresses become `[email]`, IDs `[id]` and codes in private
links `[private]`; links followed out of the site are kept without their query string or fragment). No tracking
across sites: the same person on two sites is two unrelated visitors. Bots are
not counted, and neither is anyone whose browser sends Global Privacy Control. While the site
tries versions of a page ([experiments](https://shiptiffin.com/docs/experiments.md)), a visit also notes which it was shown.

**Where it is kept, and for how long.** On the server that runs the site, and
nowhere else: nothing is sent to Tiffin or to any other company. Visits are kept
for `retentionDays` (365 by default) and then deleted. Turning analytics off stops it and
keeps them until then; `tiffin analytics delete`, or destroying the project, deletes all of
them.

**Your part.** Custom events hold whatever your code sends: don't send user IDs,
email addresses or anything else that identifies a person, unless your privacy
policy covers it. Separately from analytics, the box keeps request logs for
debugging and security (IP address, path without query, browser string) for 30
days by default (`logsRetention` in the box's observe settings); mention them
as you would any server's logs.

**How this fits EU rules.** Under the GDPR the IP address is processed for a
moment, in memory, to make the daily code and the country, which suits
legitimate interest (Article 6(1)(f)); what is stored is statistics about
visits, not about people. Page views counted at the edge read only what every
browser sends with every request. The optional script sends events from the
browser, which the ePrivacy rules (Article 5(3), as the EDPB reads it in its
Guidelines 2/2023) may treat as reaching into the device. Basic analytics is
built to meet the conditions the French CNIL set for audience measurement
without consent (its 2025 self-assessment): for the site's own statistics only,
no campaign tags or customer IDs collected, referrers as a site name only,
anonymous figures, no cross-site tracking, no sharing, no third-party tools,
country-level location, kept well under 25 months, and an easy way to object
(Global Privacy Control). The CNIL asks for figures rounded to the nearest ten
or an analysis showing they are anonymous; the box shows exact counts, because
what it stores can't single anyone out: one-way daily visitor codes, no IP
addresses, no per-visitor views, no account links. Marketing attribution is
outside that exemption by design (it measures acquisition and links sign-ups
to accounts): turn it on only with the privacy text it comes with. Say in your privacy policy that you
measure visits this way. This is how the design maps to the rules, not legal
advice; your own circumstances may differ.

**On Tiffin's hosted service** the server is run by Tiffin on your behalf, so
Tiffin is your processor: we provide a data processing agreement covering the
visit statistics and the request logs.

## Storage and limits

Events, visits, people and sales live in the box's Postgres, in the platform's own
database (`tiffin_platform`), written in batches every second and backed up with the
rest of it. No app can read that database. The realtime view is kept in memory and
rebuilt when the box restarts. This comfortably handles side-project traffic (hundreds
of thousands of events a day). Deleting the project deletes its analytics data;
shortening `retentionDays` deletes older events.

While Postgres is down your sites keep being counted: page views wait in the access
log, Stripe events in the webhook inbox, clicks, sign-ups and Web Vitals in memory. Only
those in memory are lost if the box also restarts before Postgres is back.

A box from before v0.44 moves its analytics over from the SQLite files it used, in the
first start after the update. It asks both sides every question the dashboard asks, and
stays on the files if one answer differs. `tiffin doctor` says which it is on.

What analytics doesn't do yet: see [What works and what doesn't](https://shiptiffin.com/docs/limits.md#analytics).
