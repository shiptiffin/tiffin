import type { Metadata } from "next";
import { pageMeta } from "@/lib/meta";
import Link from "next/link";
import { EMAIL } from "../chrome";
import { LegalPage, type Section } from "../legal";

export const dynamic = "force-static";

export const metadata: Metadata = pageMeta({
  title: "Privacy policy",
  description:
    "What ShipTiffin collects, why, how it uses Google user data from Sign in with Google and from connecting Google Search Console, the sign-up list, who helps us run it, and how to have it deleted.",
  path: "/privacy",
});

const mail = <a href={`mailto:${EMAIL}`}>{EMAIL}</a>;

const sections: Section[] = [
  {
    id: "who",
    title: "Who we are",
    body: (
      <>
        <p>
          ShipTiffin sets up Tiffin servers (&ldquo;boxes&rdquo;) in customers&rsquo; own hosting accounts and keeps them updated. Each box runs on one server, with a dashboard on the box and apps at
          addresses under shiptiffin.app or the customer&rsquo;s own domains. In this policy &ldquo;ShipTiffin&rdquo;, &ldquo;we&rdquo; and &ldquo;us&rdquo; mean the
          operator of this service, and &ldquo;you&rdquo; means anyone who uses it or visits this website.
        </p>
        <p>Questions about privacy go to {mail}. A person reads that inbox.</p>
      </>
    ),
  },
  {
    id: "collect",
    title: "What we collect",
    body: (
      <>
        <h3>Your account</h3>
        <p>
          Your email address and your name, so you can sign in and we can reach you about your box. If you sign
          in with a passkey, your device keeps the private key; we store only the public key and a counter.
        </p>
        <h3 id="hetzner-key">Your Hetzner API key</h3>
        <p>
          For a new Hetzner server, you give us an API key for a Hetzner Cloud project. We use it to create the server,
          its disk and its firewall, and we forget it once setup is done; resizing later asks you for a key again,
          used for that resize and then forgotten. While a job holds it, it is sealed so that only our setup worker can open it, not
          the website you gave it to. We keep a list of each call we made to Hetzner with your key, which you can
          see in your account. Revoke the key in Hetzner whenever you like.
        </p>
        <h3>Your box&rsquo;s check-ins</h3>
        <p>
          Every six hours a managed box tells us its Tiffin version, how long it has run, the names of any
          failing checks, and (from the request itself) the address it called from, which we compare with the
          server&rsquo;s. It also reports backup status, the latest copy and recovery times, and whether you marked your recovery passphrase saved. The passphrase stays on your box.
        </p>
        <h3>How your box is used</h3>
        <p>
          Measurements of the box and its projects: CPU, memory, disk and network use, how many requests each app
          serves and how fast, whether services are healthy. These measurements help you plan capacity and diagnose issues. The managed fee is per box.
        </p>
        <h3>Logs</h3>
        <p>
          Your box keeps logs: what its own services print, what your apps print, and a line for each request
          that reaches an app (time, method, the path without its query string, status, duration, and the
          visitor&rsquo;s IP address and browser). It also keeps short traces of slow or failing requests, and a
          record of mail your apps send. Sign-in tokens and keys are masked before a line is stored. These logs
          stay on your box. We read them only to keep the service running, to answer a question you ask us, or
          to look into abuse.
        </p>
        <h3>Data in your apps</h3>
        <p>
          Everything your apps store (database rows, files, KV keys, the accounts of people who sign in to your
          apps) lives on your box. Mail your apps send goes out through the mail provider you connect to your box,
          under your agreement with them. You decide what goes there. For that data we act on your
          behalf: we don&rsquo;t look at it, use it or share it, except to keep the service running, when you ask
          us to help, to investigate abuse of the service, or when the law requires it.
        </p>
        <h3>When you write to us</h3>
        <p>What you send us, and our replies.</p>
        <h3>This website</h3>
        <p>
          shiptiffin.com runs on a Tiffin box. It counts visits the way every Tiffin box does. Requests count page loads. First-party browser code counts page changes, demo playback, setup choices, completed estimates, quickstart opens and command copies, and reports performance measurements. After a matched quickstart opens, the tab keeps its source and opening time to count the first new live deployment you check. We exclude calculator inputs, feature selections and deployment details from these counts. The status line stays in your browser. A visitor is a hash of the IP address and browser with a salt that
          changes daily and is deleted after 48 hours; the IP address and browser are not stored with the count.
          Browsers that send Global Privacy Control are not counted.
        </p>
        <p>
          To see which sites and campaigns bring us customers, we also keep the campaign tags in the link you
          followed (utm_source, utm_medium, utm_campaign and ref) and a few sign-up steps as events, without your
          name or email. When you create an account, we save with it where the visit you signed up in came from:
          the site that sent you, those tags and the first page you saw. When you pay, the payment is linked to
          your account. We use this only to understand our own marketing, never for ads or to follow you on other
          sites, and we share it with no one; our legitimate interest in knowing what brings us customers is the
          legal basis (GDPR Article 6(1)(f)). To object, turn on Global Privacy Control in your browser, or ask us
          to delete it. It is deleted with your account.
        </p>
        <p>
          We set one first-party cookie, <code>tiffin_first_visit</code>, for 90 days. It holds a random code and no personal details. It shows us which site or campaign first sent you and when you come back, so we can tell new visitors from returning ones. Only this site can read it. It is never shared or used across sites, and we don&rsquo;t set it for visitors in the EU, EEA or UK. To opt out, turn on Global Privacy Control in your browser or use the <a href="/_tiffin/opt-out">opt-out page</a>.
        </p>
        <p>If you ask a question in the chat, an AI assistant from Anthropic answers it. We keep the conversation so we can answer you and improve the site.</p>
      </>
    ),
  },
  {
    id: "signup-list",
    title: "The sign-up list",
    body: (
      <>
        <p>
          If you leave your email on this website to hear when sign-up opens, we keep what you give us: your email
          address, and your name and note if you add them, whether you have confirmed your address, when you
          signed up and confirmed, whether we have sent you the sign-up link, and our own notes. It is stored in
          the database of the server that runs this website, in the EU, and nowhere else.
        </p>
        <p>
          We use it to send you the sign-up link and to understand who we&rsquo;re building for. Not for a
          newsletter, not for anything else, and we don&rsquo;t share it with anyone. We send you one email to
          confirm your address, then the link; nothing else.
        </p>
        <p>
          To stop people signing up in bulk, your IP address is held in memory for up to 10 minutes; it is not
          stored with your answers. Like every visit, the request appears in the website&rsquo;s request log (kept
          30 days), which does not contain what you typed. Sign-ups are counted as events in our visit
          counts, without your email address. A copy of each email we send you is kept for 7 days and a log entry
          for 30 days, as for all mail sent from a box.
        </p>
        <h3>Leaving the list</h3>
        <p>
          Every email from the list has a link to remove yourself, and your mail app&rsquo;s unsubscribe button
          works too. Either deletes your address, your answers and our notes at once. You can also email {mail}{" "}
          from that address. Addresses that are never confirmed are deleted after 30 days, and the rest 12 months
          after their last change once you have signed up.
        </p>
      </>
    ),
  },
  {
    id: "google",
    title: "Google user data",
    body: (
      <>
        <p>
          This section covers the information ShipTiffin receives from Google when you use Sign in with Google,
          and when you connect Google Search Console to a box with Connect with Google. Those are the only
          reasons ShipTiffin uses Google APIs.
        </p>

        <h3 id="google-access">What we access</h3>
        <p>
          For Sign in with Google, ShipTiffin asks Google for three sign-in scopes:
        </p>
        <ul>
          <li>
            <code>openid</code>: your Google account ID, so we can recognise you when you sign in again.
          </li>
          <li>
            <code>email</code>: your email address, and whether Google has verified it.
          </li>
          <li>
            <code>profile</code>: your name and profile picture.
          </li>
        </ul>
        <p>
          Connect with Google is separate, and only a box&rsquo;s owner or admins can start it, in the box&rsquo;s
          Settings › Search engines. Google then asks that person, on its own page, to allow two more scopes
          (they can say no, and nothing is connected):
        </p>
        <ul>
          <li>
            <code>https://www.googleapis.com/auth/webmasters</code>: their Google Search Console: the sites in
            it, their sitemaps, what people searched for to find those sites (searches, pages, clicks,
            impressions and position), and whether Google has indexed a page.
          </li>
          <li>
            <code>https://www.googleapis.com/auth/siteverification</code>: the list of sites and domains they
            have verified with Google, so the box can verify the domains it serves.
          </li>
        </ul>
        <p>It also reads that account&rsquo;s email address, to show which account is connected.</p>
        <p>
          We do not ask for, and cannot reach, your Gmail, Google Drive, Google Calendar, contacts, YouTube or any
          other Google data.
        </p>
        <p>Sign in with Google is offered in two places:</p>
        <ul>
          <li>
            <strong>Your box&rsquo;s dashboard.</strong> People who already have access to a box can sign in to
            its dashboard with Google.
          </li>
          <li>
            <strong>Apps hosted on ShipTiffin.</strong> An app&rsquo;s owner can turn on ShipTiffin&rsquo;s shared
            Sign in with Google for their app. Google&rsquo;s consent screen then names ShipTiffin, and your
            information goes to that app&rsquo;s user accounts on the box that runs it.
          </li>
        </ul>

        <h3 id="google-use">How we use it</h3>
        <p>We use Google user data only to sign you in and, if you connect it, to bring your own Search Console to your box:</p>
        <ul>
          <li>
            <strong>Dashboard:</strong> we use your verified email address to find the person with that address on
            the box and sign them in. Signing in with Google never creates a dashboard account; if nobody on the
            box has that address, sign-in fails.
          </li>
          <li>
            <strong>Apps:</strong> the app uses your account ID, name, email address and picture to create or find
            your account in that app, and to show your name and picture to you there.
          </li>
          <li>
            <strong>Search Console:</strong> your box verifies the domains of your apps in your Search Console
            (with a DNS record, or a verification file it serves), adds them there, submits their sitemaps, and
            shows you in its dashboard what people searched for and which pages Google has indexed. It does this
            only for domains your box serves.
          </li>
        </ul>
        <p>
          We do not use it for anything else: not for marketing email, profiling, advertising, or to build other
          products.
        </p>

        <h3 id="google-store">How we store and protect it</h3>
        <ul>
          <li>
            <strong>Where it lives:</strong> on the customer&rsquo;s own box, in their hosting account
            that runs for that one customer only. It is not copied to a central ShipTiffin database.
          </li>
          <li>
            <strong>Dashboard sign-in keeps nothing new.</strong> The token Google returns is used once to read
            your email address, then thrown away.
          </li>
          <li>
            <strong>App sign-in</strong> stores your account ID, name, email address and picture in the app&rsquo;s
            user accounts in the box&rsquo;s database, with the tokens Google returns at sign-in. Those tokens are
            stored encrypted on the box, give access only to the same basic profile, and the access token expires
            after an hour.
          </li>
          <li>
            <strong>Search Console connection:</strong> Google&rsquo;s answer comes to shiptiffin.com, which passes
            it straight on to your box and keeps nothing: no token and no search data. Your box stores the
            lasting access (a refresh token), encrypted, and the search data it reads, for up to 16 months, in
            its own files. Once an hour your box asks shiptiffin.com to renew its access, because only
            ShipTiffin&rsquo;s Google app can; the tokens pass through and are not stored. Your search data goes
            from Google to your box and never passes through ShipTiffin.
          </li>
          <li>
            <strong>Encryption:</strong> all traffic to and from a box uses HTTPS (TLS). The sign-in tokens Google
            returns (access, refresh and ID tokens) are encrypted before they are stored on the box, with a key
            kept outside the app&rsquo;s database and out of its code. The secret keys for ShipTiffin&rsquo;s
            Google sign-in are encrypted on the box. Backup copies are encrypted before they leave the box.
          </li>
          <li>
            <strong>Access controls:</strong> databases are not reachable from the internet. On a box, an
            app&rsquo;s data can be reached only by that app&rsquo;s code and by the people the box&rsquo;s owner
            gives access to. The dashboard needs a signed-in session, and API keys are limited in what they can do
            and stored only as hashes. After setup, ShipTiffin keeps no way to sign in to a box, except
            the one-time sign-in link the box makes for its owner&rsquo;s first visit (it works once, and the
            box refuses it after 24 hours): the box fetches its own updates, and we see its data only if its
            owner gives us access to help them.
          </li>
          <li>
            <strong>Separation:</strong> every customer has their own server, so one customer&rsquo;s data never
            shares a machine with another&rsquo;s.
          </li>
        </ul>

        <h3 id="google-share">Who we share it with</h3>
        <p>We do not share Google user data with anyone, except:</p>
        <ul>
          <li>
            The app you chose to sign in to, and its owner. The owner looks after your information under their own
            privacy policy, and our <Link href="/terms#use">terms</Link> require them to follow Google&rsquo;s
            rules for it.
          </li>
          <li>
            For a Search Console connection: the people the box&rsquo;s owner has given access to its dashboard,
            who see the search data there beside the box&rsquo;s other analytics.
          </li>
          <li>
            The companies that process data for us only as needed to run the service: Hetzner (hosting this website;
            customers can also use their own provider), Stripe (billing), Cloudflare (DNS and encrypted backups) and SendGrid (delivering ShipTiffin&rsquo;s own email, such as
            notices to your email address). See <a href="#providers">Who helps us run it</a>.
          </li>
          <li>When the law requires it, or to protect the security of the service and the people who use it.</li>
          <li>With your explicit consent.</li>
        </ul>
        <p>
          We never sell, rent or trade Google user data, and never pass it to advertising platforms, data brokers
          or information resellers.
        </p>

        <h3 id="google-delete">Retention and deletion</h3>
        <ul>
          <li>
            We keep Google user data for as long as your account exists: your dashboard account, or your account
            in the app you signed in to.
          </li>
          <li>
            A Search Console connection lasts until someone chooses Disconnect in the box&rsquo;s Settings ›
            Search engines. That deletes the box&rsquo;s access (its token) and the search data the box read. To
            take ShipTiffin out of your Google Account as well, remove it there (the link is below).
          </li>
          <li>
            When an account is removed, the Google user data stored with it is deleted. A box lives in its
            owner&rsquo;s hosting account. Retained volumes and encrypted copies have separate lifetimes.
          </li>
          <li>
            To have your Google user data deleted, email {mail} from the address you signed in with, and tell us
            which dashboard or app it was. We delete it within 30 days and tell you when it is done.
          </li>
          <li>
            If you signed in to an app hosted on ShipTiffin, you can also ask the app&rsquo;s owner. If you
            can&rsquo;t reach them, write to us and we will make sure it is deleted.
          </li>
          <li>
            You can remove ShipTiffin&rsquo;s access at any time in your Google Account, under{" "}
            <a href="https://myaccount.google.com/connections">Third-party apps and services</a>.
          </li>
        </ul>

        <h3 id="google-limited-use">Limited Use</h3>
        <div className="callout">
          <p>
            ShipTiffin's use and transfer of information received from Google APIs to any other app will adhere to{" "}
            <a href="https://developers.google.com/terms/api-services-user-data-policy">
              Google API Services User Data Policy
            </a>
            , including the{" "}
            <a href="https://developers.google.com/terms/api-services-user-data-policy#additional_requirements_for_specific_api_scopes">
              Limited Use requirements
            </a>
            .
          </p>
        </div>

        <h3 id="google-ai">No AI training, no advertising, no sale</h3>
        <ul>
          <li>
            We do not use Google user data to develop, improve or train artificial intelligence (AI) or machine
            learning (ML) models, ours or anyone else&rsquo;s.
          </li>
          <li>We do not use Google user data for advertising of any kind, including targeted ads.</li>
          <li>We do not sell Google user data.</li>
          <li>We do not use it to assess credit or for lending.</li>
          <li>
            No person at ShipTiffin reads it unless you ask us to, it is needed for security (for example, to
            investigate abuse), or the law requires it.
          </li>
        </ul>
      </>
    ),
  },
  {
    id: "use",
    title: "How we use it",
    body: (
      <ul>
        <li>To run your box and the dashboard, and to sign you in.</li>
        <li>To keep the service secure: spotting abuse, scanners and break-in attempts.</li>
        <li>To tell you about your box: problems, planned maintenance, and changes to these policies.</li>
        <li>To answer you when you write to us.</li>
        <li>To send you the sign-up link, if you joined the sign-up list.</li>
        <li>To bill you, once pricing exists.</li>
      </ul>
    ),
  },
  {
    id: "never",
    title: "What we never do",
    body: (
      <ul>
        <li>Sell your data, or the data of the people who use your apps.</li>
        <li>Show ads, or put advertising or cross-site tracking scripts on our pages or yours.</li>
        <li>Use your data, or your apps&rsquo; data, to train AI models.</li>
        <li>
          Use Google user data for anything but signing you in and, if you connect it, showing you your own
          Search Console on your box. See <a href="#google">Google user data</a>.
        </li>
      </ul>
    ),
  },
  {
    id: "providers",
    title: "Who helps us run it",
    body: (
      <>
        <p>
          A few companies process data for us to provide the service. They get only what their part needs.
        </p>
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Provider</th>
              <th scope="col">What it does for us</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>Hetzner</td>
              <td>
                The server this website runs on. If you choose Hetzner, we create a server in your account with the key you provide. You can also bring an existing Ubuntu server.
              </td>
            </tr>
            <tr>
              <td>SendGrid (Twilio)</td>
              <td>
                Delivers the email ShipTiffin itself sends: account and sign-in emails, notices about your box, and sign-up list emails.
                Mail your apps send goes through the mail provider you connect, not through us.
              </td>
            </tr>
            <tr>
              <td>Stripe</td>
              <td>Processes payments and subscriptions, including billing details and transaction identifiers.</td>
            </tr>
            <tr>
              <td>Cloudflare</td>
              <td>
                DNS for shiptiffin.com and shiptiffin.app, and forwarding of mail sent to our shiptiffin.com
                addresses to our inbox. Cloudflare R2 holds encrypted copies for managed backups. Traffic to your box does not pass through its proxy.
              </td>
            </tr>
            <tr>
              <td>Google</td>
              <td>
                Sign in with Google, and Connect with Google for Search Console, only if you choose them. See{" "}
                <a href="#google">Google user data</a>.
              </td>
            </tr>
          </tbody>
        </table>
        <p style={{ marginTop: 16 }}>
          HTTPS certificates come from Let&rsquo;s Encrypt; like every public certificate, they publish the domain
          names they cover. If you connect GitHub to deploy your code, GitHub shares the repositories you choose
          with your box.
        </p>
      </>
    ),
  },
  {
    id: "cookies",
    title: "Cookies",
    body: (
      <>
        <p>
          The box dashboard uses a session cookie for up to seven days. This website uses cookies to keep you signed in and complete authentication. Stripe may use cookies to process payments and prevent fraud.
        </p>
        <p>
          A first-visit cookie, <code>tiffin_first_visit</code>, lasts 90 days and tells new visitors from returning
          ones. We don&rsquo;t set it in the EU, EEA or UK. We use no advertising cookies or third-party analytics.
        </p>
        <p>
          Apps that customers host on ShipTiffin may set their own cookies. Those are the customer&rsquo;s, under
          the customer&rsquo;s own policy.
        </p>
      </>
    ),
  },
  {
    id: "retention",
    title: "How long we keep it",
    body: (
      <ul>
        <li>Your account: while it is open.</li>
        <li>App and request logs: 30 days. Measurements of the box: 30 days. Request traces: 3 days.</li>
        <li>
          Mail your apps send through your mail provider: the full message for 7 days, a log entry for 30 days.
        </li>
        <li>
          Visit counts: 365 days by default (you can change it per project). They hold no IP addresses. The
          first-visit code is unlinked after 90 days, and the daily salt behind them is deleted after 48 hours.
        </li>
        <li>App data stays on your server and any volumes you keep. Retained volumes may continue to incur provider charges.</li>
        <li>Managed encrypted backups are kept for 30 days. We schedule removal 30 days after service ends, or seven days after confirmed box deletion. Copies in your own bucket follow your settings.</li>
        <li>Deleted databases and buckets: kept for 7 days in case you change your mind, then gone.</li>
        <li>Your Hetzner API key: forgotten once the setup, resize or deletion it was given for is done.</li>
        <li>Email you send us: as long as we need it to help you, and no longer than we have to.</li>
        <li>
          The sign-up list: until you remove yourself; unconfirmed addresses for 30 days; once you have signed up,
          12 months after the last change.
        </li>
      </ul>
    ),
  },
  {
    id: "rights",
    title: "Your choices",
    body: (
      <>
        <p>
          You can see, correct, export or delete your data. Most of it you can handle yourself in the dashboard:
          projects export to a file, and deleting a project deletes its data. For anything else, including deleting
          your account and everything we hold about you, email {mail} from the address on your account. We reply
          within 30 days, usually much sooner.
        </p>
        <p>
          If you are someone who uses an app hosted on ShipTiffin, the app&rsquo;s owner decides what happens to
          your data in it. Ask them first; if you can&rsquo;t reach them, write to us and we will pass your request
          on.
        </p>
        <p>
          Depending on where you live, you may have further rights under data protection law, including to
          complain to your local data protection authority. We will help you use them.
        </p>
      </>
    ),
  },
  {
    id: "security",
    title: "Security",
    body: (
      <>
        <p>
          Every box is its own server, so one customer&rsquo;s apps never share a machine with another&rsquo;s.
          Traffic is HTTPS only. Databases and other services are not reachable from the internet. Secrets and
          the sign-in tokens that Google and other providers return are encrypted on the box, API keys are stored
          only as hashes, and the dashboard signs people in with one-time links or passkeys rather than passwords.
          Rate limits and automatic bans guard against scanners and brute-force attempts.
        </p>
        <p>
          No system is perfectly secure. If we learn of a breach that affects your data, we will tell you promptly.
          If you find a security problem, please write to {mail}.
        </p>
      </>
    ),
  },
  {
    id: "children",
    title: "Children",
    body: (
      <p>
        ShipTiffin is a tool for building and running software, not a service for children. You must be at least
        16 to open an account. If you believe a child has given us personal data, write to us and we will delete it.
      </p>
    ),
  },
  {
    id: "changes",
    title: "Changes to this policy",
    body: (
      <p>
        When we change this policy, we update the date at the top. If a change matters, for example a new provider
        or a new use of your data, we email account holders before it takes effect. We will never start using
        Google user data in a new way without asking you first.
      </p>
    ),
  },
  {
    id: "contact",
    title: "Contact",
    body: (
      <p>
        Email {mail} about anything in this policy. Our <Link href="/terms">terms of service</Link> cover the rest
        of how ShipTiffin works.
      </p>
    ),
  },
];

export default function Privacy() {
  return (
    <LegalPage
      title="Privacy policy"
      updated="23 December 2026"
      updatedIso="2026-12-23"
      intro="What we collect, why, how we handle Google user data, who helps us run the service, and how to have it deleted. In plain words, because you should be able to read it."
      sections={sections}
    />
  );
}
