// The three ways to start, right under the hero, and the "any cloud, one box"
// drawing. Keep each claim true to docs/guide (local.md, managed.md, quickstart.md).
import Link from "next/link";
import { CopyLine } from "./copy-line";

export function Ways() {
  return (
    <section id="ways" className="band ways-band" aria-labelledby="ways-title">
      <div className="wrap">
        <div className="section-head">
          <h2 id="ways-title" className="h2">
            Three ways to start.
          </h2>
          <p className="section-sub">
            Each one runs the same open-source box. Start on your Mac for free, then move the project to a server
            with one command when it&rsquo;s ready for visitors.
          </p>
        </div>
        <ol className="ways">
          <li className="way">
            <p className="way-tag">Free · on your Mac</p>
            <h3>Try it right now</h3>
            <p>
              A full box in a Linux VM, with a starter site deployed and the dashboard open. No account, card or
              server.
            </p>
            <div className="way-cmds">
              <p className="way-verify">First install <code>minisign</code> with Homebrew. <a href="/install.sh">Inspect the installer</a>.</p>
              <CopyLine text="curl -fsSL https://shiptiffin.com/install.sh | sh" label="the install command" />
              <CopyLine text="tiffin try" />
            </div>
            <p className="way-more">
              <Link href="/docs/local">What tiffin try does</Link>
            </p>
          </li>
          <li className="way way-main">
            <p className="way-tag">$19 a month · managed</p>
            <h3>Go live on any server</h3>
            <p>
              Bring an Ubuntu server from any provider and run one command, or have us make one at Hetzner. We handle updates, monitoring and encrypted backup copies. Save your recovery passphrase.
            </p>
            <div className="way-cmds">
              <div className="copy-line copy-line-static">
                <code>
                  <span className="copy-line-prompt" aria-hidden="true">
                    ${" "}
                  </span>
                  tiffin go-live root@your-server --name shop --code …
                </code>
              </div>
            </div>
            <p className="way-more">
              <Link href="/start?provider=own">Use my server</Link>{" · "}
              <Link href="/start?provider=hetzner">Create at Hetzner</Link>
            </p>
          </li>
          <li className="way">
            <p className="way-tag">Free · self-hosted</p>
            <h3>Run it yourself</h3>
            <p>
              The same software on your own server, under AGPL-3.0, with the same signed updates. Monitoring and
              off-server backups are yours to set up.
            </p>
            <div className="way-cmds">
              <a href="/docs/quickstart">Install the verified CLI first</a>
              <CopyLine text="tiffin up --provider ssh --name shop --host root@your-server" />
            </div>
            <p className="way-more">
              <Link href="/open-source">What self-hosting includes</Link>
            </p>
          </li>
        </ol>
        <p className="ways-move">
          Started on your Mac? <code>tiffin projects move hello-tiffin --from local --to shop</code> carries the
          project to the server with its database, files and secrets.
        </p>
      </div>
    </section>
  );
}

/* Where a box can run. Names only: we run our own on the first two. */
const CLOUDS = [
  "Hetzner",
  "OVHcloud",
  "DigitalOcean",
  "Vultr",
  "Akamai Cloud",
  "AWS",
  "Google Cloud",
  "Azure",
  "Scaleway",
  "Your own hardware",
] as const;

const TIERS = [
  ["shop", "teal"],
  ["blog", "gold"],
  ["api", "leaf"],
  ["reports", "plum"],
] as const;

/** One curve from the top edge at x down to the box in the middle. */
const curve = (x: number, w: number) => `M${x} 0C${x} 64 ${w / 2} 40 ${w / 2} 110`;

function Fan({ n, className }: { n: number; className: string }) {
  const w = n * 100;
  return (
    <svg className={`clouds-fan ${className}`} viewBox={`0 0 ${w} 110`} preserveAspectRatio="none" aria-hidden="true">
      {Array.from({ length: n }, (_, i) => (
        <path key={i} d={curve(50 + i * 100, w)} style={{ animationDelay: `${(i % 5) * -0.7}s` }} />
      ))}
    </svg>
  );
}

export function AnyCloud() {
  return (
    <section id="any-cloud" className="band" aria-labelledby="cloud-title">
      <div className="wrap">
        <div className="section-head">
          <h2 id="cloud-title" className="h2">
            Any cloud. One box.
          </h2>
          <p className="section-sub">
            A box is one Ubuntu server with a public address. Rent it wherever you like, keep the account in your own
            name, and take your projects with you if you change provider.
          </p>
        </div>
        <figure className="clouds" aria-labelledby="clouds-caption">
          <ul className="clouds-row">
            {CLOUDS.map((c) => (
              <li key={c}>{c}</li>
            ))}
          </ul>
          <Fan n={CLOUDS.length} className="clouds-fan-wide" />
          <Fan n={5} className="clouds-fan-narrow" />
          <div className="clouds-box">
            <div className="clouds-lid">
              <span className="clouds-lid-name">Your box</span>
              <span className="clouds-lid-note">yourname.shiptiffin.app</span>
            </div>
            <ul className="clouds-tiers">
              {TIERS.map(([name, enamel]) => (
                <li key={name} style={{ ["--enamel" as string]: `var(--enamel-${enamel})` }}>
                  {name}
                </li>
              ))}
              <li className="clouds-room">room for more</li>
            </ul>
          </div>
          <figcaption id="clouds-caption" className="clouds-caption">
            We run our own boxes at Hetzner and OVHcloud. Any other Ubuntu 26.04 or 24.04 server with a public IPv4
            address, and ports 80 and 443 open, is set up the same way over SSH.
          </figcaption>
        </figure>
      </div>
    </section>
  );
}
