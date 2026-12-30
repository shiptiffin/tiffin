# Front desk

A support assistant for your apps' pages: a chat button in the corner that answers
visitors from what your site says, day and night, and keeps every question so you
learn what people want. It answers with Claude Haiku unless you
[choose another model](#models), and needs an
[Anthropic API key](https://platform.claude.com/settings/keys).

```sh
tiffin desk key --key "$ANTHROPIC_API_KEY"   # once for the box; or --from PROJECT to copy that project's (or paste it on the project's Front desk page)
tiffin desk set shop --enabled               # the button is on; the site is being read
tiffin desk ask shop --question "How much does it cost?"
```

No code or deploy is needed: the edge adds the button to the project's pages.
On a phone the chat fills the screen. The button stays in place while someone scrolls,
and steps aside only while they type in a field.

## What it knows

It reads up to 40 of the site's public pages (pricing, help and similar first), and again
every three days. Run `tiffin desk learn shop` after changing prices. Add what the pages
don't say with `--notes`: how to do things in the product, policies, answers to common
questions. Visitors can get it to repeat the notes, so keep secrets out of them.

It speaks as you do about your own business, "we" and "our", in a warm, polite and relaxed way:
it greets people, answers in the first sentence, and links the page that has more. It promises
nothing your pages don't.

It answers only from these. When it doesn't know, it says so and offers a reply by email;
an address left there is sent to the box's owner as a notification, and is among the
project's [people](https://shiptiffin.com/docs/mailroom.md#people).

## Models

```sh
tiffin desk models --project shop            # what there is, and roughly what an answer costs here
tiffin desk set shop --set-model claude-sonnet-5-6
```

| Model | Good for |
|---|---|
| `claude-haiku-5-5` (default), `gpt-6-luna` | Everyday questions, a fraction of a cent each |
| `gpt-6.1-terra` | Fast, clear writing |
| `claude-sonnet-5-6`, `claude-sonnet-5-5`, `gpt-6.2-sol` | Harder questions, about 20 times the price |
| `claude-opus-5-6`, `gpt-6.3-astra` | The hardest questions, 40 to 80 times the price |

The OpenAI models need an [OpenAI API key](https://platform.openai.com/api-keys), once for the
box: `tiffin desk key --key "$OPENAI_API_KEY"`. The box tells whose key it is. Asked
who it is, the chat says it is an AI assistant, without the model or its maker; say who that
is in your privacy policy. New models come with Tiffin updates; when a model is withdrawn, its front
desks go back to the default.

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

### A face

Open the chat and a friendly drawn face is at the top and beside every answer: a man unless
you choose otherwise.

```sh
tiffin desk set shop --avatar woman          # man, woman, own or none
tiffin desk set shop --picture @me.jpg       # your own picture: PNG, JPEG or WebP, cut to a square
tiffin desk set shop --name Sam              # a name, if you like
tiffin desk set shop --tagline "Your hat expert"   # the line under it
```

The line under the name is "Your AI assistant" unless you write your own. Whatever it says,
the chat tells anyone who asks that it is an AI assistant.

### So people notice it

On a computer the button says "Ask a question"; on a phone it is an icon.

```sh
tiffin desk set shop --bubble "Do you ship abroad?"
```

Each visitor sees that question once, in a small bubble by the button, after eight seconds
on a page. A click opens the chat with the question ready to send. It goes away by itself, waits
while someone types, covers no button or field, and stays off checkout and sign-in pages.
The browser remembers that it was shown. With `--bubble-test` half the visitors get
it: compare the visits with the events `Chat bubble shown` and `Chat bubble held back`.

A link to `/#ask` anywhere on the site, such as the footer or beside a price, opens the chat too.

## What people ask

```sh
tiffin desk topics --project shop            # what they ask about, and what had no answer
tiffin desk chats --project shop --show unanswered   # word for word; --search and --kind narrow it
tiffin desk chats --show waiting             # who wants a reply, on every site
```

Each message is sorted into a question, a problem, a request, feedback or other. A problem
a visitor reports also becomes an [issue](https://shiptiffin.com/docs/observe.md#errors).

## Answering people yourself

**Front Desk** in the dashboard's main menu lists the conversations of every project; each
project's own Front Desk lists its own. Search them, filter them, and open one to read it
and write back by email. From the command line:

```sh
tiffin desk reply ID --text "It's fixed. Thank you for telling us."
tiffin desk chat-set ID --waiting=false      # done, without an email
```

The email comes from the project's own [sender](https://shiptiffin.com/docs/email.md), quotes the question, and shows
whether it was delivered. The visitor's answer goes to that address, so it has to be a
mailbox you read; if it isn't, name one with `tiffin desk set shop --reply-to you@example.com`.
Their answer arrives there, not in the Front Desk.

## Limits and cost

A question costs a fraction of a cent with the default model. All front desks together spend at most $2 a day
(`tiffin desk limits --daily-dollars 5`); each visitor gets 6 messages a minute and 40 a
day, each project 400 a day, each conversation 30. One project gets at most a quarter of the $2 (an even share when fewer than
four have a front desk), so a flood at one site leaves the others theirs. Past a limit, and
whenever the model can't be reached, visitors can still leave a message.

A plain "hi" or "thanks" gets a fixed, friendly reply and never reaches the model.

### Bots

Before a message is sent, the visitor's browser solves a small puzzle in the background, in
well under a second and with nothing to click. A script that posts messages without opening
the page has no solution, so it gets no answer, costs nothing and can't have you emailed.
Browsers that say they are automated (Playwright, Selenium) don't solve it either. A bot that
runs a full browser and hides it can still get through; the limits above are what stop it.

## Privacy

Conversations are kept for a year after their last message, and deleted with the project
or with `tiffin desk chat-delete ID`. Visitors are told they are saved. Questions are sent
to the maker of the model (Anthropic or OpenAI) to be answered; IP addresses are never stored.
A conversation is linked to the visit it was part of, so [journeys](https://shiptiffin.com/docs/analytics.md#journeys-and-clicks)
show what led to it, unless the visitor asked not to be tracked. Say so in your
privacy policy.
