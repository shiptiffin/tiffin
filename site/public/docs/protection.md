# Protection

On by default:

- **Rate limits** apply per client address and project. Apps and aliases in one
  project share an allowance. IPv6 addresses share a bucket within each /64.
  Across the box one client gets at most four times the app limit for pages and
  API calls. Sign-in endpoints have an additional limit and the dashboard has
  its own allowance. Every write to a sign-in path counts, a Next.js Server
  Action posted from a page such as `/sign-in` included: no header can show a request is a
  real Server Action, and other frameworks ignore it.
  Fingerprinted build files (`/_next/static/...`, `main.3f9a2c1d.js`) count toward their own
  limit, ten times the app limit, so a page that loads dozens of them leaves a visitor's
  budget for pages and API calls untouched.
- **Security headers** on every response: `X-Content-Type-Options`, `Referrer-Policy`,
  HSTS, and no framing (`X-Frame-Options: DENY`, plus a `frame-ancestors 'none'` CSP when
  the app sends no CSP) unless the app sends its own `X-Frame-Options` or a CSP with
  `frame-ancestors`.
- **CrowdSec** reads the edge's access log and bans scanners and brute-forcers; bans are
  enforced at the edge. `tiffin protect unban <ip>`.
- **Slow clients:** a connection whose request body stops arriving, or whose client stops
  reading the response, for 5 minutes is closed (a slowloris attack holds connections
  open that way). Request headers must arrive within a minute, and an idle keep-alive
  connection closes after 5 minutes. A quiet app is never cut for it: each request may
  take up to its app's time limit (`timeoutSeconds`, 15 minutes by default, up to 24
  hours; see [Apps](https://shiptiffin.com/docs/apps.md#programs-folders-and-long-requests)), and a stream may pause
  for as long as it likes within it.
- **Firewall:** only SSH and the edge ports are open (plus UDP 443 for HTTP/3 on a
  server); everything else the box runs is private.

## When a crowd arrives

Per-address limits don't see a crowd that comes from thousands of addresses, whether bots
or a link that got popular. An app that takes on every request then runs out of memory and
goes down for everyone. So each copy of an app works on up to 20 page requests at once
(`concurrency` in `tiffin.config.ts`, 1-1000). 20 more wait in line, first come first
served, for up to a second. The rest get a busy page at once (`503` with `Retry-After`),
which the app never sees and which asks people to try again in a few seconds. Someone who
sent a form is told that it didn't go through. Programs get JSON with `"code": "busy"`.

- **What counts:** pages, API calls and form posts, until the app has finished them.
- **What doesn't:** files, by their name (`/logo.png`), image resizing routes such as
  `/_next/image`, and live connections (WebSockets, server-sent events) and downloads
  once they have begun. Cron calls, queue jobs and [webhooks the box receives](https://shiptiffin.com/docs/hooks.md)
  reach the app another way and never wait.
- **An app that calls its own public address** while it answers a request takes two
  places. Call the code itself instead.

A new box only counts: nothing is held back, and `tiffin protect crowds` shows for each app
the most requests it had at once, and how many would have waited or got the busy page.
Turn the limit on, or off again, for the whole box with `PUT /v1/protect`. It takes effect
at once, with no deploy.

```json
{"busy":"on"}
```

`on` holds the limit, `count` only counts and `off` does neither. While visitors are being
turned away, the app has one open [issue](https://shiptiffin.com/docs/observe.md#errors) with a count.

## When traffic rises

Use **Protection › Recent app traffic** or `GET /v1/protect/traffic` to see the ten
largest groups by response bytes. Groups combine host, route family and crawler
purpose. The sample uses the last 512 KiB of the active access log, up to 15 minutes.
It includes bots that Analytics filters out after the response. Time adds up request
durations, including transfer time. Cache hits count only explicit `HIT` responses
in `X-Cache` or `X-Nextjs-Cache`. An app can return 403 and 429 too. The report
contains no visitor IPs, paths or headers.

For a busy endpoint, add a per-address budget under **Protection**. This example
for `PUT /v1/protect` allows 30 requests per minute to one exact path. Sending
`budgets` replaces the whole list. The project and box limits still apply.

```json
{"budgets":[{"host":"shop.example.com","path":"/api/events","limit":{"requests":30,"windowSeconds":60},"exemptPost":true}]}
```

Use `exemptPost` only for endpoints that authenticate the caller themselves, such
as a webhook that verifies a signature. It skips the browser check on that exact POST.
Existing `challenge.exemptPaths` rules apply to path prefixes across all challenged hosts.

**Under-attack mode** adds a browser proof of work and tighter limits. In Protection,
select the affected app hosts and review which callbacks, crawlers and API clients
might be interrupted. A successful browser check normally grants 24 hours of clearance.
Clients without JavaScript may need an exemption. For one host, use
`POST /v1/protect/under-attack` with this body.

```json
{"on":true,"minutes":60,"hosts":["shop.example.com"]}
```

An empty or omitted host list applies to every app, as does
`tiffin protect under-attack --on --minutes 60`. The dashboard stays accessible.
The emergency ends automatically. Persistent challenge rules stay in place.

If a policy fails to load, the edge tries the previous working policy with the new
routes. At first boot it uses default request limits. Check **Protection** for active
and requested revisions and a degraded warning. A saved change takes effect once
the edge confirms it. The box sends a notice through configured alert channels.

## Optional controls

- **WAF:** Coraza with the OWASP Core Rule Set, opt-in (`PUT /v1/protect {waf: true}`).
  It inspects the first 12.5 MB of a request body and passes the rest through, so
  uploads of any size still reach the app.

On a server, Cloudflare in front absorbs large attacks; that upgrade comes later.
