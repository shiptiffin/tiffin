// Steps shared by the guides that run on any Ubuntu server: what the server needs, the
// three ways to get a box, shipping an app and giving it a domain. Every command is copied
// from docs/guide (local.md, managed.md "A server you already have", quickstart.md,
// apps.md, domains.md): change one only after checking it there.
import Link from "next/link";
import type { ReactNode } from "react";
import { Terminal } from "../kit";

/** The day the provider docs and price pages quoted in these guides were read. */
export const PROVIDERS_READ = "December 10, 2026";

/** What any server needs before Tiffin goes on it (managed.md, quickstart.md). */
export function ServerNeeds() {
  return (
    <ul>
      <li>
        <strong>Ubuntu 26.04.</strong> Ubuntu 24.04 also works.
      </li>
      <li>
        <strong>A public IPv4 address</strong>, with ports 80 and 443 open to the internet.
      </li>
      <li>
        <strong>SSH access for you</strong>, as <code>root</code> or as a user with sudo. The free CLI needs sudo
        without a password.
      </li>
      <li>
        <strong>4 GB of memory or more.</strong> That is what we test on.
      </li>
      <li>
        <strong>A fresh server.</strong> Tiffin sets up the firewall, SSH and updates itself, so start with one that
        runs nothing else.
      </li>
    </ul>
  );
}

/** Where ShipTiffin has run boxes itself, and where the provider steps come from. */
export function TestedNote({ provider, sources }: { provider: string; sources: ReactNode }) {
  return (
    <p>
      ShipTiffin&rsquo;s own boxes run at Hetzner and OVHcloud. We have not run a box at {provider} ourselves. The{" "}
      {provider} steps and prices on this page come from {sources}, read on {PROVIDERS_READ}. Check them against{" "}
      {provider}&rsquo;s console before you pay.
    </p>
  );
}

/**
 * The three ways to get a box. `host` is the SSH login of the server (root@YOUR_SERVER_IP
 * unless the provider logs you in as another user).
 */
export function ThreeWays({ host = "root@YOUR_SERVER_IP" }: { host?: string }) {
  return (
    <div className="guide-paths">
      <div>
        <h3>Free on your Mac, to try it first</h3>
        <Terminal
          title="A box on your Mac"
          lines={[
            "$ curl -fsSL https://shiptiffin.com/install.sh | sh",
            "$ tiffin try",
            "# about four minutes the first time; opens the dashboard, signed in",
          ]}
        />
        <p>
          <code>tiffin try</code> starts a full box in a Lima VM on your Mac, with Ubuntu 26.04, 2 vCPUs and 4 GB of
          memory. It needs no account, card or server. It deploys a starter site to{" "}
          <code>https://hello-tiffin.tiffin.localhost:8443</code>, and every step below works on it. Only your computer
          can reach it, and custom domains need a real server. More in{" "}
          <Link href="/docs/local">try it on your Mac</Link>.
        </p>
      </div>
      <div>
        <h3>Managed, on your server ($19 a month)</h3>
        <ol>
          <li>
            Sign in at <Link href="/start">shiptiffin.com/start</Link>, choose{" "}
            <strong>On a server you already have</strong>, pick a name and pay.
          </li>
          <li>The page shows one command with a one-time code. Run it on your computer.</li>
        </ol>
        <Terminal
          title="Make the server a managed box"
          lines={[
            "$ curl -fsSL https://shiptiffin.com/install.sh | sh",
            `$ tiffin go-live ${host} --name <name> --code <code>`,
            "# installs Tiffin over your own SSH, then prints a one-time sign-in link",
          ]}
        />
        <p>
          The command connects over your own SSH. The server asks ShipTiffin for the name with the code, and ShipTiffin
          points <code>&lt;name&gt;.shiptiffin.app</code> at it. ShipTiffin never logs in to your server and holds no
          provider token. The code works once, for an hour. A reload of the page gives you a new one.
        </p>
        <p>
          The $19 covers Tiffin updates, monitoring from outside with an email when the box stops answering, encrypted
          backups copied off your server every 6 hours and kept 30 days, and support by email. Your provider bills the
          server. See <Link href="/docs/managed">managed boxes</Link>.
        </p>
      </div>
      <div>
        <h3>Self-hosted, with the free CLI</h3>
        <Terminal
          title="Make the server a box yourself"
          lines={[
            "$ curl -fsSL https://shiptiffin.com/install.sh | sh",
            `$ tiffin up --provider ssh --name shop --host ${host}`,
            "# prints the dashboard address and a one-time sign-in link",
          ]}
        />
        <p>
          Connect once with <code>ssh</code> first and check the fingerprint, because Tiffin trusts the host key you
          accepted. Until you give the box a domain it answers at{" "}
          <code>https://dashboard.&lt;server IPv4, dots as dashes&gt;.sslip.io</code>, with a real certificate. The
          software is the same and it costs nothing. The managed extras do not run on it. See the{" "}
          <Link href="/docs/quickstart#any-ubuntu-server">quickstart</Link>.
        </p>
      </div>
    </div>
  );
}

/** What Tiffin does to the server once it is on it (quickstart.md). */
export function ServerSetup() {
  return (
    <p>
      Either command turns on daily security updates, allows SSH with keys only, lets in only SSH, HTTP and HTTPS, bans
      brute-force addresses with CrowdSec, adds a swap file and caps log size. Open the sign-in link it prints and add a
      passkey in the dashboard&rsquo;s Settings.
    </p>
  );
}

/** Plan, apply and deploy: the same three commands for every app (quickstart.md). */
export function PlanApplyDeploy({ project }: { project: string }) {
  return (
    <>
      <Terminal
        title="Ship it"
        lines={[
          "$ tiffin plan",
          "# lists every step, its risk and why, and a plan hash; nothing changes yet",
          `$ tiffin apply --confirm <hash> -m "Set up ${project}"`,
          "$ tiffin deploy",
          "# builds on the box, waits for the health check, then switches traffic",
        ]}
      />
      <p>
        Nothing changes until you confirm with that plan&rsquo;s hash. <code>tiffin deploy</code> builds on the box,
        starts the new version, waits for its health check and switches traffic with no dropped requests. If the build
        or the health check fails, the old version keeps serving. The app is then live at{" "}
        <code>https://{project}.&lt;box domain&gt;</code>.
      </p>
    </>
  );
}

/** Logs and rollbacks (apps.md). */
export function LogsAndRollbacks({ app }: { app: string }) {
  return (
    <Terminal
      title="Watch and undo"
      lines={[
        `$ tiffin logs ${app} -f`,
        "# follow the app's logs",
        `$ tiffin rollback ${app}`,
        "# back to an earlier production deploy (the last 5 are kept)",
      ]}
    />
  );
}

/** A domain of your own for one app (domains.md). */
export function OwnDomain({ project, app }: { project: string; app: string }) {
  return (
    <>
      <Terminal
        title="A domain for the app"
        lines={[
          `$ tiffin domains add ${project} --domain example.com --app ${app} --www`,
          "# lists the DNS records to add: A (and AAAA) to the server, or one CNAME for a subdomain",
          `$ tiffin domains list ${project}`,
          "# waiting_for_dns, issuing, then live",
        ]}
      />
      <p>
        Add the records at your DNS provider. Once they point at the server, the box gets a Let&rsquo;s Encrypt
        certificate in a few seconds and renews it on its own. Plain HTTP redirects to HTTPS. More in{" "}
        <Link href="/docs/domains">domains</Link>.
      </p>
    </>
  );
}

/** Moving a project from the Mac box to a server (local.md). */
export function MoveFromMac({ project }: { project: string }) {
  return (
    <>
      <Terminal
        title="From your Mac to the server"
        lines={[`$ tiffin projects move ${project} --from local --to shop`]}
      />
      <p>
        The project&rsquo;s code, database, files, secrets and History go with it. <code>--from local</code> matters,
        because making the new box makes it the current one. More in{" "}
        <Link href="/docs/moving">copying and moving</Link>.
      </p>
    </>
  );
}
