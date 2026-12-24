# Experiments

Show visitors two or more versions of something and see which does better. The box shares
visitors out, counts how many reach a goal, and gives one verdict when enough came. You
keep the winner in the code, delete the rest and write down what you learned.

An experiment is a question, such as "does showing the price send more people on?". Each
try at it is a round, with its own versions, dates and verdict. A verdict never changes;
to ask again later, you add a round.

## From question to lesson

**1. Plan it.** Nothing changes for visitors yet.

```sh
tiffin experiments draft shop --key price-on-home \
  --question "Does showing the price send more people on?" \
  --versions "No price" --versions "Price under the button" \
  --pages / --goal page:/start --guard outcome:bought
```

The answer says how long it would take with the visitors those pages have. The first
version is always the site as it is today; the code gets them as `a`, `b`, `c`.

**2. Put the versions in the code.** On the server:

```ts
import { version } from "@shiptiffin/sdk/experiments";

const showPrice = version(request, "price-on-home") === "b";
```

Pass the request or its headers: `await headers()` in Next.js, `Astro.request` in Astro. In
other languages, read the header `X-Tiffin-Experiments: price-on-home=b`.

A finished (static) page needs no code. The box writes the version on the page's `<html>`
tag as it sends it, before the first paint, so there is no flicker:

```css
.price { display: none }
[data-experiment-price-on-home="b"] .price { display: block }
```

**3. Deploy, look, start.** Everyone still gets `a`. Open each version with the address
`experiments show` prints (`?tiffin-version=price-on-home:b`; `=off` ends it). Looking this
way isn't counted. Then:

```sh
tiffin experiments start shop price-on-home
```

**4. Leave it alone.** `experiments show` says how many came, but not who leads: early leads
are mostly chance. The verdict comes by itself, and from then on everyone gets the winner.

**5. Finish.** Keep the winner's code, delete the others and the `version()` call, deploy, then:

```sh
tiffin experiments finish shop price-on-home --lesson "People go on when they know what it costs."
```

## What to measure

| Written | Means |
|---|---|
| `page:/start` | Saw that page |
| `parcel_click` | Sent that event |
| `outcome:signed_up` | Signed up (needs [marketing attribution](https://shiptiffin.com/docs/analytics.md#marketing-attribution)) |
| `outcome:bought` | Paid (needs marketing attribution and Stripe connected) |

- **The goal** should be close to the change. "Clicked on to the next page" happens far more
  often than "bought", so it answers in days instead of months.
- **The guard** is what must not drop. A version that wins the goal and loses the guard is not a
  winner. Payments are a good one.
- **Steps** are what lies between, to see where the versions differ. They decide nothing.
- Visitors count once, from the first time they see one of the experiment's pages. Those whose browser
  said nothing (mostly scrapers) are left out, as in [journeys](https://shiptiffin.com/docs/analytics.md#journeys-and-clicks).

## How many visitors it takes

The box works this out from the last four weeks and refuses to start a round that would take
more than 12. With one in five reaching the goal today, finding half as many again (`--lift
0.5`, the default) takes about 300 visitors for each version. With one in fifty it takes
about 3,800. If it doesn't fit:

- choose a goal nearer to the change;
- try something bolder and say so with a higher `--lift`;
- try it on a page with more visitors, or on several (`--pages "/guides/*"`).

A quiet site can still learn, but only from big changes.

## The verdict

| Verdict | Means |
|---|---|
| `won` | A new version reached the goal more often, and the guard held |
| `lost` | The new versions did worse, or cost the guard |
| `none` | No difference that chance doesn't explain |
| `broken` | The numbers can't be compared: one version got far fewer visitors than it should, which usually means it fails to load |
| `stopped` | You ended it with `experiments stop` |

It is given once, after whole weeks (weekends differ from weekdays), when each version has
the visitors it needs or the time is up. Two versions that are the same are called different
about 1 time in 20. A real change of the size you asked for is found about 4 times in 5. A
version that does far worse ends the round early.

Then `experiments show` has each version's numbers and how sure they are, and
`tiffin analytics journeys --project shop --version price-on-home:b` shows single visits.

## Asking again

`experiments list` marks old answers worth another look: over six months old, or from when the
pages had half the visitors and nothing showed. Draft with the same key to add a round. Say
in `--change` what is different this time.

## Who gets which version

The box works out the version from the visitor: their [first-visit
cookie](https://shiptiffin.com/docs/analytics.md#the-first-visit-cookie) when they have one, otherwise their address and browser. It
sets no cookie of its own, except while you look at a version, and it needs no database, so a visitor keeps theirs during an outage. Someone
who changes network without that cookie can get the other version; when the box can tell that one person had both, it
leaves them out.

Pages with an experiment are sent with `Cache-Control: private, no-cache`. If a CDN in front of
the box caches your HTML whatever that says, everyone there sees one version: let those pages through.
