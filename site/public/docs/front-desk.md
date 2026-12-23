# Front desk

A support assistant for your apps' pages: a chat button in the corner that answers
visitors from what your site says, day and night, and keeps every question so you
learn what people want. It answers with Claude Haiku and needs an
[Anthropic API key](https://platform.claude.com/settings/keys).

```sh
tiffin desk key --key "$ANTHROPIC_API_KEY"   # once for the box; or --from PROJECT to copy that project's (or paste it on the project's Front desk page)
tiffin desk set shop --enabled               # the button is on; the site is being read
tiffin desk ask shop --question "How much does it cost?"
```

No code or deploy is needed: the edge adds the button to the project's pages.

## What it knows

It reads up to 40 of the site's public pages (pricing, help and similar first), and again
every three days. Run `tiffin desk learn shop` after changing prices. Add what the pages
don't say with `--notes`: how to do things in the product, policies, answers to common
questions. Visitors can get it to repeat the notes, so keep secrets out of them.

It answers only from these. When it doesn't know, it says so and offers a reply by email;
an address left there is sent to the box's owner as a notification.

## Making it yours

```sh
tiffin desk set shop --name "Shop help" --greeting "Hi! What are you looking for?" \
  --suggestions "Do you ship abroad?","How do returns work?" --color "#0f766e" --side left \
  --hide "/app/*",/checkout
```

`--only /,/pricing,/guides/*` keeps the button to those pages, for sites where the other
pages belong to your customers and their guests.

Without settings it uses the site's name and the page's `theme-color`. The same settings,
and everything below, are on the project's **Front Desk** page in the dashboard.

## What people ask

```sh
tiffin desk topics --project shop            # what they ask about, and what had no answer
tiffin desk chats --project shop --unanswered   # word for word
tiffin desk chats --project shop --contacts     # who wants a reply
```

Each message is sorted into a question, a problem, a request, feedback or other. A problem
a visitor reports also becomes an [issue](https://shiptiffin.com/docs/observe.md#errors).

## Limits and cost

A question costs a fraction of a cent. All front desks together spend at most $2 a day
(`tiffin desk limits --daily-dollars 5`); each visitor gets 6 messages a minute and 40 a
day, each project 400 a day, each conversation 30. Past a limit, and whenever Claude can't be reached,
visitors can still leave a message.

## Privacy

Conversations are kept for a year after their last message, and deleted with the project
or with `tiffin desk chat-delete ID`. Visitors are told they are saved. Questions are sent
to Anthropic to be answered; IP addresses are never stored. Say so in your
privacy policy.
