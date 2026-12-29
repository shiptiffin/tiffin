# Mailroom

The people who sign up on your site, and the emails they can say no to: a welcome, tips, a
reminder before a date, a nudge about an unfinished checkout, news. Say in `tiffin.config.ts`
what people sign up for and which emails go out by themselves. The box asks people to confirm,
sends at the right time, puts the way out in every email, and keeps who got what and why.

What a person must get, such as a receipt or a sign-in link, is [email](https://shiptiffin.com/docs/email.md). Both go
through the same mail service, whichever you [connected](https://shiptiffin.com/docs/email.md#sending-for-real-the-relay).

## Start a list

**1. Say what people sign up for.**

```ts
// tiffin.config.ts
services: {
  mailroom: {
    topics: {
      tips: { name: "Study tips", about: "One short email a week until your exam." },
    },
    emails: {
      welcome: {
        joins: "tips",
        subject: "Your first tip",
        words: `
          Hi {name|there},

          Do ten questions **before** you read a chapter, not after.

          [Try ten now](/practice)
        `,
      },
    },
  },
},
```

**2. Put a form on the page.** It works on any page, finished (static) ones included, without JavaScript.

```html
<form method="post" action="/_tiffin/mail/tips">
  <input type="email" name="email" autocomplete="email" required>
  <button>Send me study tips</button>
</form>
```

That is all. Whoever fills it in gets an email with a button, and is on the list once they press
it, so nobody can sign up somebody else. The welcome goes out at once. Until you connect a mail
service, everything lands in the project's [dev inbox](https://shiptiffin.com/docs/email.md#the-dev-inbox).

Add `<input type="hidden" name="back" value="/thanks">` to send people to a page of yours, with
`?mail=confirm` in its address, instead of the box's "Check your email". A script can post the same
form with `Accept: application/json` and gets `{ "ok": true, "confirm": true }`.

**3. Look at it** in the dashboard: a project › **Mailroom**. Every email is there as it will look,
on a phone, a computer and in the dark, with who gets it next. Or from a terminal:

```sh
tiffin mailroom status shop
tiffin mailroom test shop welcome --to you@example.com
```

## Emails that go by themselves

Each has one start:

| | Goes to |
|---|---|
| `joins: "tips"` | whoever joins the topic |
| `date: "exam"` | people of the topic that asks for that date, on the day |
| `buys: "pack"` | whoever buys the offer of [payments](https://shiptiffin.com/docs/payments.md); `"any"` for every offer |
| `abandons: "pack"` | whoever leaves its checkout, [having said you may write](#an-unfinished-checkout) |
| `ends: "pack"` | whoever has it, on the day it closes |
| `app: true` | whoever [your code](#from-your-own-code) names |

and says when with `after: "2 days"`, or `before: "7 days"` for a date and an end. Several with the
same start make a series:

```ts
topics: {
  tips: { name: "Study tips", asks: { exam: "date", state: "text" } },
},
emails: {
  welcome:  { joins: "tips", subject: "Your first tip", words: "..." },
  practice: { joins: "tips", after: "3 days", unless: "pack", subject: "...", words: "..." },
  week:     { date: "exam", before: "7 days", subject: "A week to go", words: "Your exam is on {exam}. ..." },
  thanks:   { buys: "pack", after: "2 days", subject: "...", words: "..." },
  ending:   { ends: "pack", before: "3 days", subject: "...", words: "Your pack closes on {until}. ..." },
}
```

- `asks` are more fields of the form, `text`, `date` or `number`: `<input type="date" name="exam">`.
- `unless` leaves out people who have an offer.
- "3 days after" is the same time of day they signed up. Emails about a date go at 15:00 UTC.
- An email that isn't about a date waits a day when the person got another one from you today.
- Right before an email leaves, everything is checked again: they are still on the list, haven't
  bought it, haven't moved the date. What doesn't go says why in the dashboard.
- A new email is for what happens from then on. It never goes to everybody who joined before. One
  about a date or an end goes to everybody whose day is still to come, also if they gave it earlier.
- Change the words and the next one out has them. Take an email away and what was planned goes too.

## The words

Plain text, laid out by the box with your site's name, icon and color:

```
# A heading
Text with **bold**, *slanted* and [a link](/path).

- a list

> a line set apart

![What it shows](/picture.png)

[A button](/path)
```

A link alone in its paragraph is a button. `{name}`, `{email}`, `{site}`, the topic's own fields,
and for buyers `{offer}` and `{until}` are filled in. `{name|there}` says what stands there without
one; a field the form doesn't require needs that, or people who left it empty get nothing. What a
person typed can never become a link.

`name`, `icon`, `color` in `mailroom` say how it looks. Left out, they are the ones in
`payments`, or the project's title.

### Your own design, or your own data

Leave `subject` and `words` out and set `write` to a path on your site. The box asks it for the email of
one person, right before it leaves:

```tsx
// app/api/mail/route.tsx, with mailroom: { write: "/api/mail", ... }
import { letters } from "@shiptiffin/sdk/mailroom";

export const POST = letters({
  weak: async ({ to }) => {
    const topics = await weakTopics(to.email);
    if (!topics.length) return { skip: "nothing to practise" };
    return { subject: `${topics[0]} again?`, words: `Three questions on ${topics[0]}.\n\n[Try them](/practice)` };
  },
  welcome: ({ to }) => ({ subject: "Welcome", react: <Welcome name={to.name} /> }),
});
```

Answer with `words`, a [React Email](https://react.email) component as `react`, or `html` and `text`.
The way out goes under all of them. If your site fails, the box asks again for some hours. The preview in
the dashboard asks the same path, with `preview: true` and somebody made up.

## From your own code

```ts
import { cancel, forget, schedule, subscribe, unsubscribe } from "@shiptiffin/sdk/mailroom";

await subscribe({ email, topic: "tips", about: { exam: "2027-03-01" } }, { request });

// An email with app: true. The same key again moves it.
await schedule({ send: "reminder", key: `booking-${id}`, email, at: dayBefore, data: { room: "4B" } });
await cancel({ send: "reminder", key: `booking-${id}`, email });

// They deleted their account with you: everything about them goes, for good.
await forget({ email });
```

`subscribe` sends the confirmation, as the form does. Pass `confirmed: true` only when you know
the address is theirs and that they asked, such as a signed-in account that ticked a box.
With the visitor's `request`, the signup counts in [Analytics](https://shiptiffin.com/docs/analytics.md) for the page and source
that brought them, as one through the form always does.
`data` fills `{room}` in the words. All of it is safe to repeat.

## An unfinished checkout

```ts
unfinished: { abandons: "pack", after: "1 day", subject: "Still want it?", words: "..." }
```

Goes only to people who said you may write: with such an email in the config, Stripe's page asks
buyers where the law lets it (the United States), and your own form can ask everywhere:

```html
<form method="post" action="/_tiffin/pay/pack">
  <input type="email" name="email" required>
  <label><input type="checkbox" name="remind" value="yes"> Remind me if I don't finish</label>
  <button>Get the pack, $29</button>
</form>
```

Stripe closes a checkout a day after it was opened, so that is the earliest an email can go. It goes once
per person and offer, and not to somebody who bought it since. The dashboard says how many bought
afterwards; some would have anyway.

## Announcements

One email, now or at a time, to everybody on your topics or on one. In the dashboard: **Mailroom ›
Announcements**, write on the left and see it on the right. It says exactly how many people get it,
and can be stopped while it goes out. From a terminal or an agent:

```sh
tiffin mailroom write shop --subject "The new exam" --words "It changes in March. ..."
tiffin mailroom try shop ann_... --to you@example.com
tiffin mailroom send shop ann_... --people 213
```

`--people` is how many you were told get it: when the list has changed since, nothing goes out.
People who only bought something aren't on a topic, and don't get announcements.

## Leaving

Every email has a link to leave, and the button mail programs show beside the sender works too.
The page lists what the person gets, with a way off each and off everything. It counts at once,
also for what was planned, and it doesn't touch receipts or sign-in links. In your own code:
`unsubscribe({ email, topic })`.

A bounce or a complaint takes a person off as well. When 3 people in a day, or 3 in 1,000 over a month,
mark your emails as spam, the project's mailroom stops and tells you.

US law asks for a postal address under these emails, and a PO box will do. Set it once for
the box: `tiffin mailroom address-set --address "..."`, or per project with `mailroom.address`.

## People

**Mailroom › People** has everybody who signed up, bought something or left an address at the
[front desk](https://shiptiffin.com/docs/front-desk.md), once each, with all of it on one line in time: what they signed up for,
where and in which words, what they got, bought and asked. Take one email out of what is planned,
stop all of it, or delete the person. Whoever is deleted isn't brought back by an old order.

```sh
tiffin mailroom people --project shop --search ann@example.com
tiffin mailroom person shop psn_...
tiffin mailroom forget shop psn_...
```

People who never press the button in the confirmation are gone after a week.

## Options

`services.mailroom`:

| | |
|---|---|
| `topics` | What people sign up for: `name`, `about` (what they get and how often, shown when they sign up) and `asks` |
| `emails` | [Emails that go by themselves](#emails-that-go-by-themselves): a start, `after` or `before`, `unless`, `subject`, `preview` (the line an inbox shows next) and `words` |
| `write` | The path that writes the emails without words |
| `name`, `icon`, `color` | How the emails look |
| `address` | The postal address, when it isn't the box's |

## Good to know

- Nobody's opens or clicks are followed, and your mail service's own tracking is switched off for
  these emails.
- Announcements and emails that can wait use at most half of the project's hourly limit, and those
  that answer somebody at once, such as a welcome, up to three quarters. So a sign-in link always
  finds room.
- An email that may have arrived is never sent again, even when the box was cut off in the middle.
- After a restore from a backup, or on a copy of a box, nothing is sent until you say that this is the
  one: `tiffin mailroom release`.
- In `bun dev` and on previews nobody is signed up and nothing is sent; the SDK says in the log what it would have done.
- Buyers count once they paid for real; [test mode](https://shiptiffin.com/docs/payments.md#test-it) sets nothing off.
