# Managed boxes (ShipTiffin)

A managed box is a Tiffin box that **shiptiffin.com** looks after on a server you own. It
can be a server you already have, at any provider
([below](#a-server-you-already-have)), or a new one ShipTiffin sets up in your own Hetzner
Cloud account. The server, its disk and everything on it are yours, on your provider's bill.
ShipTiffin charges $19 a month per box ($12 for the first 100 customers, locked for 24 months) for the
managed extras:

- Tiffin installed, then kept up to date (the box installs signed releases itself);
- monitoring from outside, with an email when the box stops answering;
- backups copied off your server every 6 hours, encrypted with a key only you hold; kept 30
  days ([below](#off-site-backups));
- a free `<name>.shiptiffin.app` address with HTTPS;
- resizing from your account (servers ShipTiffin made at Hetzner);
- support by email.

Our fee doesn't change with traffic. Hetzner's server price includes 20 TB of outgoing traffic
a month in Europe (at least 1 TB in the US, depending on the size); past that, Hetzner charges
for the extra.

A box made with `tiffin up` is not managed and none of this runs on it.

## How setup works

/start first asks where the box should run. These are the steps for a new Hetzner server.
The steps for a server you already have are in the next section.

1. **Account.** Sign in at shiptiffin.com/start with an email link, Google or GitHub. No
   password.
2. **Connect Hetzner.** In the Hetzner Cloud Console make a **new project just for
   ShipTiffin**, then Security → API tokens → Generate API token → **Read & Write**, and
   paste it. The page checks it at once: that Hetzner accepts it, that it can write (with
   one request that creates nothing), how many servers the project already holds, and
   which sizes Hetzner sells you where, at your account's prices and stock. Nothing has
   been charged yet: if Hetzner can sell your account none of the sizes, the page says so
   and you never reach payment.
3. **Choose.** A name (your address is `<name>.shiptiffin.app`), a size and a place. We
   suggest `cx23` in the first EU location that has stock, then `cax11`, `cx33` and
   `cax21`; US locations offer CPX sizes. Each comes with a 40 GB data volume. Add an SSH public key or
   choose **Continue without SSH**, then select **Continue to payment**.
4. **Pay.** One subscription per box, by card, in Stripe's payment form inside the same
   page. The page is never left, so the token it holds in memory is still there when the
   payment goes through, and setup starts at once. A stale tab must resume the original box.
   If two payments still reach the same box, the extra subscription is cancelled
   and its payment is refunded. If the founding offer ends while you are setting up,
   you can review the new price before continuing. If you close the page between paying and
   setup starting, open /start again and paste the token once more: it was never stored.
5. **Create.** A worker on ShipTiffin's own box makes the server, firewall, volume and a
   setup SSH key in your project (all labelled `tiffin-box=<name>` and
   `shiptiffin-box=<box id>`; it never touches anything without that second label), points
   the address at the server, installs Tiffin the way `tiffin up --provider hetzner` does,
   then removes its access (below). The page shows each step live; it takes about five
   minutes. If setup fails before Tiffin is installed, it removes the address first and
   then deletes what it made (the server only once the address is gone), and you get an
   email. Once Tiffin is installed nothing is ever deleted: a later step that fails leaves
   the server, its data and the address, marks the box *needs attention* in your account
   and emails you and us.
6. **Ready.** The box is ready once its dashboard answers over HTTPS with a valid
   certificate. Until then the page says *certificate pending*; we check every minute and
   email you when it's ready.
7. **Open your dashboard.** Until you first sign in, the button signs you in with a
   one-time link your box made (below). Add a passkey on the box then: after that you sign
   in on the box itself, and the button just opens its sign-in page.

Then make your first project in the dashboard (New project), or connect the `tiffin` CLI
and your coding agent with an API key: see
[the quickstart](quickstart.md#2-connect-your-computer-and-your-agent).

## A server you already have

Any provider works. The server needs Ubuntu 26.04 (24.04 also works), a public IPv4
address, ports 80 and 443 open to the internet, and SSH access for you as root or a user
with sudo. We test on 4 GB of memory and up.

1. **Name and pay.** On /start choose **On a server you already have**, pick a name and
   pay. The page then shows one command with a one-time code.
2. **Run the command on your computer.**

   ```bash
   tiffin go-live root@YOUR_SERVER_IP --name <name> --code <code>
   ```

   It connects to the server over your own SSH. The server asks ShipTiffin for the name
   with the code, so ShipTiffin learns the server's address from that request and from
   nowhere else. ShipTiffin points `<name>.shiptiffin.app` at that address, signs the
   box's licence and hands both back. The command then installs Tiffin the way
   `tiffin up --provider ssh` does, with the managed extras on.
3. **Ready.** The box is ready once its dashboard answers over HTTPS. The command prints a
   one-time sign-in link, and the page and your account show the box as running.

What is different from a Hetzner box we made:

- **ShipTiffin never connects to the server.** There is no setup key, no firewall rule
  for us and no provider token. Everything on the server is done by your own command.
- **The code works once, for an hour.** Only its SHA-256 is stored. A reload of /start
  offers a new command, which replaces the old one. Until the box is ready, the command
  can be run again or on another server.
- **Resizing and deleting are yours.** Resize the server at your provider and the box
  tunes Postgres, Valkey and the apps' memory to the new size within a few hours. To
  stop, cancel the subscription in your account and delete the server at your provider.
- **The box talks to ShipTiffin over IPv4.** Check-ins count only from the address the
  server enrolled with, so a managed box always uses IPv4 for them.
- **Start with a fresh server.** For a server that already runs Tiffin, make the managed
  box on a new server and move the projects to it.
- **Moving a ready box to another server** is not in this version. Make a second box and
  [move the projects](moving.md).

To bring a project over from a box on your computer (`tiffin try`) or another server:

```bash
tiffin projects move <project> --from local --to <name>
```

## Your Hetzner key

- **Used for one job, then forgotten.** The key stays in browser memory between the initial check and
  the start of setup. When setup starts, the website seals it to the setup worker's public key (X25519 with a fresh
  key per value, AES-256-GCM, bound to your box so it opens nowhere else): the website
  itself can't open it. Only the worker can, a separate service whose secrets the website
  never sees. The worker clears it when the job ends, whether setup worked or not;
  anything older than two hours is wiped regardless. What stays is a fingerprint: the
  first 12 hex characters of its SHA-256.
- **Temporary storage.** Only the encrypted value is saved with the job. The worker clears it when the job ends. A resize, or deleting the server,
  asks for a key again, uses it for that job and forgets it the same way.
- **Every call is logged.** Each request ShipTiffin makes with your key (method, path,
  time, Hetzner's answer) is listed in your account, from the first check to the last
  resize. The key itself is never logged.
- **What it can't do.** A token reaches only the Hetzner project it was made in, never your
  Hetzner login, password or billing. Delete it in Hetzner (Security → API tokens) any
  time; the box keeps running.

## What ShipTiffin can and can't do on your server

- **On a server you already have, we never had a login.** The points below about the
  setup key and the firewall describe Hetzner servers we made. The rest (updates, the
  check-in, backups, the sign-in link) is the same on both.
- **No login for us after setup.** Setup logs in as root with an SSH key made for that
  one job, through a firewall rule that lets only the worker's own address reach port 22.
  After the install, in one command on the server, it writes your own SSH keys (if you
  added any) to `/etc/ssh/authorized_keys.d/root`, deletes the setup key's line from
  `/root/.ssh/authorized_keys` and reads both back. Then it deletes the setup key object
  from your project and leaves the firewall with exactly one SSH rule (port 22 from
  anywhere, for your keys) or, without your keys, none. It checks the result, and deletes
  the private key (a worker that stops mid-setup deletes leftover keys when it starts
  again, and the failed setup is cleaned up). A failure making your sign-in link doesn't
  skip this. HTTP, HTTPS and ping stay open. (Hetzner's cloud-init adds keys only on a
  server's first boot, so a reboot or a resize does not bring the setup key back.)
- **Your own SSH key, if you add one.** At setup you can add your computer's public key:
  from your GitHub username (your browser reads `api.github.com/users/<you>/keys`, the
  public halves you gave GitHub; ShipTiffin never contacts GitHub, and you pick which keys
  from the list), pasted, or one already in your Hetzner project. Keys are checked (ed25519,
  security keys, ECDSA, or RSA of at least 3072 bits; no options or certificates) and
  written by the worker itself, so nothing else from the page reaches the file. They're
  copied once: a key you later remove on GitHub stays on the server until you remove it
  in **Settings › Server access**. With a key, SSH stays open for key login only: no
  passwords, root by key only, failed attempts slowed down by OpenSSH and banned by
  CrowdSec and the box's firewall. The keys and the server's host keys recorded during
  setup are listed in your account and the ready email, so an unexpected key is visible.
  Getting back in is then one line: `ssh root@<name>.shiptiffin.app tiffin login` prints a
  one-time sign-in link. Skipped it? **Open SSH** in your account opens port 22 again
  (it asks for a Hetzner token once), then add a key in the dashboard.
- **One-time sign-in links, until you sign in.** ShipTiffin never holds your box's owner
  token: it stays on the box. Your box makes one-time owner sign-in links and we keep only
  the newest. Your box enforces them: a link works once, and the box refuses it 24 hours
  after it made it, even if a copy leaks later. The first is made at setup; if the
  dashboard took more than an hour longer to become ready (a slow certificate), the box
  makes a fresh one once it is, so you get the full 24 hours from readiness. If a link
  expires unused, *Get a new sign-in link* in your account (or *Open your dashboard*) asks
  your box for another: it makes it and sends it with its next check-in (every few minutes
  while it waits for your first sign-in). No SSH is involved. We keep the link until your
  box tells us you signed in (so a first click that didn't get through can be tried
  again), and delete it then, when it expires, or when you click *Forget the sign-in link*
  (which also tells us never to ask for another). You count as signed in once your new
  session makes its first request after the sign-in itself (a sign-in whose answer never
  reached your browser doesn't count, so a new link can still be made). From then on your
  box makes no more links for us, and any it made that are still unused stop working: we
  have no way to sign in to your box.
- **Updates are pulled, never pushed.** The box reads the signed release manifest itself
  about every hour and installs a new release within about an hour of it coming out,
  after a backup, or at a time you set ([Tiffin's own
  updates](quickstart.md#tiffins-own-updates)); ShipTiffin never
  connects to it to install anything. The only inbound requests from ShipTiffin are the monitor's: `GET
  https://dashboard.<name>.shiptiffin.app/v1/health` every five minutes. A signed release runs as root like any software you install, so whoever holds
  Tiffin's release key is trusted: that, not a login, is the one way new code from us
  reaches your server.
- **The check-in.** Every six hours the box posts its Tiffin version, uptime, the
  *names* of any failing status checks and whether its owner has signed in yet to
  shiptiffin.com, with its licence (an ed25519-signed token naming the box and its setup;
  it opens nothing on the box). No project names, data, logs or visitors. The answer says
  whether the subscription is active; until the owner first signs in it may also ask for a
  fresh sign-in link (above) and for the next check-in within minutes. A check-in counts only with the licence of the box's latest setup, sent from the
  box's own address. It also carries the public half of the box's off-site backup key, and
  the answer the credentials sealed to it (below). Recent boxes also report whether
  copying is pending, managed, disabled or using your own bucket, when the last copy
  completed, the corresponding recovery point, whether the copy is stale, and whether
  you marked the recovery passphrase as saved. The passphrase stays on your box.
- **Support access** is yours to grant: support never logs in by default, and there is no
  button for it yet. Write to hello@shiptiffin.com and we arrange it with you by email: you
  add a temporary SSH key and open port 22 for us, and remove both afterwards.
- **Deleting the server** happens only when you ask in your account, type the box's name and
  paste a key right then. The address goes first, then the server and what else carries
  your box's label; the data volume stays unless you tick that too.
- **A resize always ends with the server running.** A resize that stops half way (our
  worker restarting, say) is picked up and starts the server again with that resize's key,
  even if your subscription ended meanwhile. If we hold no key by then (a resize key is
  forgotten after two hours), your account says so and we email you to start the server in
  the Hetzner console.

## Google Search Console

**Settings › Search engines › Connect with Google** needs no setup on a managed box
([what it brings](search.md#google-search-console)). It goes through ShipTiffin's Google
app, because Google only sends people back to addresses registered in advance and only
an app's own secret can renew a token:

- You choose your Google account and allow two things: Search Console, and verifying
  your sites. Google's page shows ShipTiffin's name.
- shiptiffin.com receives Google's answer and passes it straight to your box, as a code
  only your box can collect (with its licence, within two minutes). It stores nothing:
  no token, no address, no record of the connection.
- Your box keeps the lasting access, encrypted, and asks shiptiffin.com for each hour's
  token. Those requests pass through ShipTiffin; your search data never does: the box
  reads it from Google itself.
- End it any time: **Disconnect** on the box deletes the box's access and what it read.
  To take ShipTiffin out of your Google account too, remove it there (myaccount.google.com
  › Security › Third-party apps); that also ends it on any other box you connected.

The requests are taken only from a box with an active subscription, with its current
licence, from the box's own address.

## Off-site backups

Every backup set is also copied off the server, as on any box with
[copies off the box](data.md#copies-off-the-box), to ShipTiffin's backup storage
(Cloudflare R2): one bucket, a folder per box, named by its box id. Nothing to set up:

- **Encrypted with a key only you hold.** The box makes the passphrase itself the first
  time and encrypts everything with it before it leaves (Postgres with aes-256-cbc, the
  rest as encrypted chunks). We never see it. The dashboard shows it under *Backups* until
  you say you saved it: keep it in a password manager, because a new box needs it to
  restore the copies (`tiffin backups offsite passphrase`, then
  `tiffin backups offsite passphrase-saved`, from the CLI).
- **Short-lived keys for one folder.** The box holds no long-lived bucket key. Our worker
  mints Cloudflare R2 temporary credentials limited to the box's folder (read and write
  objects under `<box id>/`, nothing else), lasting 48 hours and renewed when less than 36
  are left. It seals them to a key the box made (X25519; the box sends the public half
  with its check-ins) and the website hands them over in the check-in's answer without
  being able to read them.
- **Every 6 hours, kept 30 days.** A copy follows each backup (every 6 hours by default),
  and Postgres's WAL follows every few minutes. Sets older than 30 days are deleted.
- **Only while the subscription is active.** When it ends, no new credentials come; the
  ones the box holds run out within two days and copies pause, saying why (the
  `offsite-backups` check fails). The copies already made stay 30 days; renew in that
  time and copying resumes at the next check-in. After 30 days the worker deletes them.
- **Your choice wins.** Set a bucket of your own (*Backups › Use my own bucket*, or
  `tiffin backups offsite set`) and the box copies there instead; turn copies off and
  they stay off until `tiffin backups offsite managed` (or the dashboard's button).
- **Deleted 7 days after the box.** Deleting the server marks the box's folder; 7 days
  later the worker empties it, with credentials for that folder alone.

Your account lists the last reported copy separately from the server's running status.
Check **Backups** on the box before relying on a copy. Older boxes may show no report.
For boxes reporting managed or pending copies, we email you if there is no first copy
after eight hours, if the box reports a stale copy or if the recovery point is more
than thirteen hours old. Allow for the time between check-ins.

On the box, `tiffin restore <id> --from offsite` restores a copy like a local backup.
After losing the server, write to hello@shiptiffin.com: the copies are in the lost box's
folder, and a new box gets a folder of its own, so bringing them over is not self-serve
yet. Keep the passphrase either way: nothing restores without it.

## The address

The box's domain is `<name>.shiptiffin.app`: the dashboard is
`dashboard.<name>.shiptiffin.app` and apps are `<project>.<name>.shiptiffin.app`, as on any
box with its own domain ([domains](domains.md)). ShipTiffin keeps two DNS records per box,
`<name>.shiptiffin.app` and `*.<name>.shiptiffin.app`, pointing at the server (A, and AAAA
with IPv6), DNS only. The box gets one wildcard certificate for `*.<name>.shiptiffin.app`,
which covers the dashboard, every app and every preview ([below](#the-certificate)). Your
own domain works as on any box (`tiffin domain set`); the
shiptiffin.app address then just stays as a second name.

Names are 3 to 30 lowercase letters, digits and dashes, start with a letter, have no double
dash, and are unique. Names such as `www`, `admin`, `dashboard` and well-known brands are
reserved.

### The certificate

Let's Encrypt gives a wildcard certificate only to whoever can change the domain's DNS, and
`shiptiffin.app`'s DNS is ours. So the box asks us to publish the proof:

1. The box makes its own private key and asks Let's Encrypt for `*.<name>.shiptiffin.app`.
   Let's Encrypt answers with a value to put in DNS.
2. The box sends that value to `shiptiffin.com/api/box/acme` with its licence, from its own
   address: the same two checks as a check-in.
3. We publish it as one TXT record at `_acme-challenge.<name>.shiptiffin.app`, and remove
   it when the box says the certificate is issued, or after an hour.

What this can and can't do:

- **The box holds no DNS credential.** The token for the zone stays with our provisioner.
- **A box can write one record.** Its name comes from the box's licence, never from the
  request, and the value must look like a certificate answer (43 characters), so a box
  can't touch another box's address or put anything else in DNS.
- **The private key never leaves your server.** We can't read your traffic.
- **It comes with the subscription.** If it ends, we stop publishing answers and the box
  goes back to one certificate per name, each on its first visit. Your apps keep
  running either way.
- **If we are unreachable**, a renewal waits and is tried again. Certificates last 90 days
  and renew about a month early.

One certificate per box matters because Let's Encrypt allows 50 new certificates a week
for all of `shiptiffin.app` ([limits](limits.md#managed-boxes-shiptiffin)).

## If you stop paying

Nothing happens to your server or apps, ever, over billing. When the subscription ends (or
stays unpaid after Stripe's retries): automatic updates pause (the box's Updates page says
why), monitoring emails and support stop, Google Search Console numbers stop updating
(what the box has read stays), and the address keeps working for **30 days**,
with an email when it starts, a week before it goes and when it goes. The address never
goes until the week-before warning was accepted by our mail server at least seven days
earlier: a warning that fails is sent again a day later, and the address stays meanwhile.
Point a domain of your own at the box before then. **Renew** in your account starts a new
subscription for the same box, at $19 a month (the founding price doesn't carry over), whatever stage it reached (set up, waiting for Hetzner, or
a setup that failed); everything turns back on, and the address returns within a few hours
(at the box's next check-in).

**Money back.** Ask within 14 days of your first payment (write to hello@shiptiffin.com)
and we refund it in full and end the subscription; the address then keeps its 30 days.

**If the box goes quiet.** A box that hasn't checked in for 72 hours has its address
parked (you get an email): if its server was deleted, Hetzner may give the IP to someone
else, who must not get your name with it. Start the server and the address comes back at
its next check-in.

**Cancel subscription** (in your account) asks what happens to the server. Both choices
cancel the subscription.

- **Keep the server** (the default): the subscription runs to the end of the month you paid
  for, then ends as described above. The server and apps keep running in your Hetzner
  account; updates, monitoring and off-site backups stop; the address goes 30 days later.
  Until the month ends, **Keep subscription** undoes it.
- **Delete the server** checks your Hetzner token against the recorded resources before
  ending the subscription. The worker verifies the resource IDs and labels before
  removing the address and deleting the server and firewall. The data volume stays by
  default. Tick the additional confirmation to delete it. A retry keeps your original
  choice. Existing managed copies expire seven days after deletion is confirmed.
  A stopped deletion may leave billable resources. Check them at Hetzner before retrying. Your account shows the progress, then a single *Deleted* line,
  and you get an email saying what went. A deleted box stays deleted; a data volume you
  kept stays in your Hetzner project, billed by Hetzner, until you delete it there.

A box whose subscription has ended, or is set to end, has **Delete server** on its card
instead, for the same delete.

**What you pay when you delete.** The subscription ends immediately and you won't be
charged again. The month already paid isn't refunded (it's a monthly service); within 14
days of your first payment, ask for the money-back guarantee at hello@shiptiffin.com.

## Abuse

The servers are in customers' own Hetzner accounts; the `shiptiffin.app` addresses are
ours. Report one at shiptiffin.com/abuse or to abuse@shiptiffin.com. ShipTiffin removes an
address used for phishing or malware (the box's owner is told why); the server is untouched.

## Running the control plane (owner)

Two projects on ShipTiffin's own box, so the worker's secrets never reach the website:

- **`website`** (`site/tiffin.config.ts`): the Next.js app (`web`), previews off. Its
  Postgres holds the `cloud_*` tables (the worker creates them).
- **`provisioner`** (`cmd/tiffin-provisioner/tiffin.config.ts`): the Go worker (`worker`), previews off.
  It reaches the website's database with that project's `DATABASE_URL`, given to it as
  `CONTROL_DATABASE_URL` (projects can't share a role; see limits).

Secrets, by name:

| Project | Secret | |
|---|---|---|
| website | `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET` | test mode until `STRIPE_LIVE=1` |
| website | `STRIPE_PUBLISHABLE_KEY` | the publishable key of the same mode (`pk_test_…` or `pk_live_…`): the payment form on /start runs in the customer's browser |
| website | `STRIPE_COUPON_FOUNDING`, `STRIPE_PRICE_MONTHLY` | optional |
| website | `CLOUD_SEAL_PUBLIC`, `CLOUD_LICENCE_PUBLIC` | public keys only |
| website | `CLOUD_ADMIN_USER_IDS` | account ids allowed into /admin (verified email) |
| website | `CLOUD_ABUSE_NOTIFY`, `EARLY_ACCESS_NOTIFY`, `SITE_URL` | optional |
| website | `GOOGLE_RELAY_CLIENT_ID`, `GOOGLE_RELAY_CLIENT_SECRET` | Connect with Google for managed boxes: off until both are set |
| provisioner | `CONTROL_DATABASE_URL` | the website project's `DATABASE_URL` |
| provisioner | `CLOUD_SEAL_KEY`, `CLOUD_LICENCE_KEY` | private keys |
| provisioner | `CLOUDFLARE_API_TOKEN` | Zone · DNS · Edit on shiptiffin.app only |
| provisioner | `CLOUD_SSH_FROM`, `CLOUD_RELEASE_SOURCE`, `CLOUD_CONTROL_URL`, `CLOUD_ZONE` | optional |
| provisioner | `CLOUD_R2_ACCOUNT_ID`, `CLOUD_R2_API_TOKEN`, `CLOUD_R2_ACCESS_KEY_ID` | off-site backups: off until all three are set |
| provisioner | `CLOUD_R2_BUCKET`, `CLOUD_R2_ENDPOINT` | optional: default `shiptiffin-customer-backups`, `https://<account>.r2.cloudflarestorage.com` |

Setting it up:

1. `go run ./cmd/tiffin-provisioner keygen` prints both key pairs, labelled by project.
2. Apply `cmd/tiffin-provisioner/tiffin.config.ts` (`tiffin apply` from that folder) to create
   the `provisioner` project, and remove the old `cloud` app from the `website` project (the
   website's config no longer lists it). Delete `CLOUD_KEK`, `CLOUD_LICENCE_KEY`,
   `CLOUDFLARE_API_TOKEN` and `CLOUD_ADMIN_EMAILS` from the website's secrets.
3. Set the provisioner project's secrets (above), then the website's.
4. In Stripe, point the webhook at `https://shiptiffin.com/api/stripe/webhook` with
   `checkout.session.completed`, `checkout.session.async_payment_succeeded`,
   `checkout.session.async_payment_failed`, `customer.subscription.created`,
   `customer.subscription.updated`, `customer.subscription.deleted`, `invoice.paid`,
   `invoice.payment_failed` and `charge.refunded`.
5. Sign in at shiptiffin.com, read your account id (the website project's Database
   browser, `tiffin_auth` users), and set `CLOUD_ADMIN_USER_IDS` to it.
6. Off-site backups: in Cloudflare create the R2 bucket `shiptiffin-customer-backups` (no
   public access), then R2 › Manage API tokens › Create Account API token with **Admin
   Read & Write** (Workers R2 Storage · Edit). Set `CLOUD_R2_API_TOKEN` to its token value,
   `CLOUD_R2_ACCESS_KEY_ID` to its Access Key ID (the token's id; its secret access key is
   not needed) and `CLOUD_R2_ACCOUNT_ID` to the account id. The worker logs "off-site
   backups for managed boxes: on" when it starts.
7. Connect with Google for managed boxes: in the Google Cloud project of ShipTiffin's
   OAuth app, turn on the Google Search Console API and the Site Verification API, add
   the redirect URI `https://shiptiffin.com/api/box/google/callback` to the OAuth client,
   keep the consent screen In production, and set `GOOGLE_RELAY_CLIENT_ID` and
   `GOOGLE_RELAY_CLIENT_SECRET` to that client's. Until Google has reviewed the app for
   the two permissions, people see "Google hasn't verified this app" first and at most
   100 Google accounts can connect, so submit it for verification (the Search Console
   and Site Verification scopes, with the privacy policy and a short screen recording).
8. Deploy the updated provisioner first. It migrates the control tables on startup.
   Apply the website configuration with both scheduled jobs, then deploy the website.
   The monitor checks boxes every five minutes. A separate job sends mail and retries
   billing actions every two minutes. New paid checkouts wait for recent successful
   checks of both jobs, the provisioner and backup storage. Check **Admin** for any
   paused service. The provisioner tests its storage credentials every five minutes
   by writing, reading and deleting one small test object in `box_readiness/`.
   Existing customers can still sign in and resume setup during a pause.
