// One box on /account, as a card: name, address and status; one main
// button; a few facts; what needs your attention; the everyday changes
// and the way out (Cancel subscription); server access (the SSH keys, the
// way back in, the server's identity); and the Hetzner activity.
// A box being deleted is a live progress card instead (deleting.tsx); a
// deleted one, a quiet row under "Deleted" (DeletedRow). Pure (no
// database): the page passes the rows in.
import { overdueBackup } from "@/lib/cloud/readiness";
import { renewable } from "@/lib/cloud/actions";
import { DNS_GRACE_DAYS, ENDED, extrasOn, UNMANAGED } from "@/lib/cloud/billing";
import type { BoxRow, CallRow, JobRow } from "@/lib/cloud/db";
import { family, RESIZE_TYPES } from "@/lib/cloud/hetzner";
import { boxDomain, dashboardUrl } from "@/lib/cloud/names";
import { BoxActions, CopyText, OpenSSH, PastInvoices, type BoxView } from "./account-actions";
import { hostFingerprints, knownHosts, recoveryCommand } from "@/lib/cloud/hostkeys";
import { keyKind, sourceWords } from "@/lib/cloud/sshkey";
import { Deleting } from "./deleting";
import { goneLines, releasedLine } from "./words";
import { dayWords, endedWords, priceWords } from "@/lib/cloud/money";

const when = (d: Date | null) => (d ? d.toLocaleString("en-GB", { dateStyle: "medium", timeStyle: "short", timeZone: "UTC" }) + " UTC" : "never");
const day = (d: Date | null) => (d ? d.toLocaleDateString("en-GB", { dateStyle: "medium", timeZone: "UTC" }) : "");

/** Hetzner's locations we offer, by city. */
const CITY: Record<string, string> = { fsn1: "Falkenstein", nbg1: "Nuremberg", hel1: "Helsinki", ash: "Ashburn", hil: "Hillsboro" };

type Tone = "good" | "warn" | "bad" | undefined;

function statusPill(b: BoxRow): [string, Tone] {
  if (b.attention && !UNMANAGED.has(b.status)) return ["Needs attention", "bad"];
  switch (b.status) {
    case "active":
      if (b.dns_state === "killed") return ["Address turned off", "bad"];
      if (b.dns_state === "parked") return ["Address parked", "warn"];
      if (b.down_alerted_at) return ["Not answering", "bad"];
      return ["Running", "good"];
    case "cert_pending":
      return ["Waiting for certificate", "warn"];
    case "provisioning":
      return ["Being set up", "warn"];
    case "deleting":
      return ["Being deleted", "warn"];
    case "failed":
      return ["Setup stopped", "bad"];
    case "paid":
      return [b.provider === "own" ? "Waiting for your server" : "Waiting for Hetzner", "warn"];
    case "awaiting_payment":
      return ["Not paid", undefined];
    case "deleted":
      return ["Deleted", undefined];
    case "released":
      return ["Not managed", undefined];
  }
}

/** "$12 a month · renews 8 Nov" */
function planWords(b: BoxRow, now: Date): string {
  if (b.plan_status === "none") return "Not paid yet";
  const price = priceWords(b.founding);
  const on = (d: Date | null) => (d ? ` ${dayWords(d, now)}` : "");
  if (b.refunded_at) return "Refunded; the subscription has ended";
  if (extrasOn(b.plan_status, Boolean(b.first_paid_at))) {
    if (b.cancel_at_period_end) return `${price} · ends${on(b.current_period_end)}`;
    if (b.plan_status === "past_due") return `${price} · payment overdue`;
    return b.current_period_end ? `${price} · renews${on(b.current_period_end)}` : price;
  }
  if (!ENDED.has(b.plan_status)) return `${price} · not active (${b.plan_status.replace("_", " ")})`;
  return `Ended${on(b.plan_ended_at ?? b.current_period_end)}`;
}

function addressWords(b: BoxRow & { name: string }): string {
  if (UNMANAGED.has(b.status) || b.dns_state === "removed") return "address removed";
  if (b.dns_state === "killed") return "address turned off";
  if (b.dns_state === "parked") return "address parked until the box checks in";
  return "address not live yet";
}

type Note = { tone: "bad" | "warn" | "info"; body: React.ReactNode };

function notes(b: BoxRow, job: JobRow | null): Note[] {
  const out: Note[] = [];
  if (UNMANAGED.has(b.status)) return out;
  if (b.attention) {
    out.push({
      tone: "bad",
      body: (
        <>
          {b.attention} We&rsquo;ve been told too; write to <a href="mailto:hello@shiptiffin.com">hello@shiptiffin.com</a> with questions.
        </>
      ),
    });
  }
  if (job && (job.status === "queued" || job.status === "running" || (job.status === "failed" && job.kind !== "provision"))) {
    const what = job.kind.replace("_", " ");
    out.push(
      job.status === "failed"
        ? { tone: "bad", body: `The ${what} stopped: ${job.error ?? "no reason given"}` }
        : { tone: "info", body: `${what[0]!.toUpperCase()}${what.slice(1)}: ${job.steps.at(-1)?.text ?? job.status}` },
    );
  }
  if (b.plan_status === "past_due" && extrasOn(b.plan_status, Boolean(b.first_paid_at))) {
    out.push({ tone: "warn", body: "The last payment didn’t go through. Update your card under Billing and invoices; Stripe tries again by itself." });
  }
  if (b.first_paid_at && !extrasOn(b.plan_status, true) && !b.refunded_at) {
    const until = b.extras_paused_at ? new Date(b.extras_paused_at.getTime() + DNS_GRACE_DAYS * 86_400_000) : null;
    out.push({
      tone: "warn",
      body: `${ENDED.has(b.plan_status) ? "The subscription has ended" : "The subscription isn’t active"}, so updates and the extras are paused. Your server and apps keep running${
        b.dns_state === "live" && until ? `; the address stays until ${day(until)}` : ""
      }. ${ENDED.has(b.plan_status) ? "Renew" : "Update your card under Billing and invoices"} to turn everything back on.`,
    });
  }
  if ((b.status === "active" || b.status === "cert_pending") && b.failing.length) {
    out.push({ tone: "warn", body: `Failing on the box: ${b.failing.join(", ")}.` });
  }
  return out;
}

/** Where a server is: "Hetzner cx23, Falkenstein (fsn1), 203.0.113.5". */
function serverWords(b: BoxRow): string {
  if (b.provider === "own") return `Your own server${b.ipv4 ? `, ${b.ipv4}` : ""}`;
  const city = CITY[b.location ?? ""];
  return `Hetzner ${b.server_type}, ${city ?? b.location}${city ? ` (${b.location})` : ""}${b.ipv4 ? `, ${b.ipv4}` : ""}`;
}

/** A deleted box: its name, a badge and what went. Nothing to open or change. */
function DeletedRow({ b }: { b: BoxRow }) {
  const [first, ...rest] = goneLines({ name: b.name, deletedAt: b.deleted_at, dataDeleted: Boolean(b.data_deleted) });
  const paid = b.first_paid_at ? endedWords(b, b.deleted_at) : null;
  return (
    <li className="cp-gone-row" id={b.id}>
      <div className="cp-box-title">
        <h3>{b.name ?? "Unnamed box"}</h3>
        <span className="cp-pill">Deleted</span>
      </div>
      <p>{first}</p>
      {paid && <p className="cp-muted">{paid}</p>}
      {rest.map((l) => (
        <p key={l} className="cp-muted">
          {l}
        </p>
      ))}
    </li>
  );
}

/** "Open to your key", "Open to your 2 keys", "Closed": port 22 at the box's firewall. */
function sshWords(b: BoxRow): string {
  const n = (b.ssh_keys ?? []).length;
  if (!b.ssh_open) return "Closed";
  return n === 0 ? "Open to keys only" : n === 1 ? "Open to your key" : `Open to your ${n} keys`;
}

/**
 * Server access: the keys put on the server at setup, how to get back into
 * the dashboard with one, the server's identity as setup saw it, and (when
 * SSH was skipped) a way to open it. Keys added later live in the dashboard.
 */
function ServerAccessFold({ b, name, open }: { b: BoxRow; name: string; open: boolean }) {
  const keys = b.ssh_keys ?? [];
  const lines = knownHosts(b.host_keys);
  const prints = hostFingerprints(lines);
  return (
    <details className="cp-fold" id={`${b.id}-ssh`} open={open || undefined}>
      <summary>
        Server access <span className="cp-count">SSH {sshWords(b).toLowerCase()}</span>
      </summary>
      {keys.length > 0 ? (
        <>
          <p className="cp-hint">Keys put on the server at setup. Add or remove keys in your dashboard, under Settings › Server access.</p>
          <ul className="cp-keys">
            {keys.map((k) => (
              <li key={k.fingerprint}>
                <b>{keyKind(k.type, k.bits)}</b> <span className="cp-mono">{k.fingerprint}</span>
                <span className="cp-muted">
                  {sourceWords(k.source)}
                  {k.added ? `, ${day(new Date(k.added))}` : ""}
                </span>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p className="cp-hint">No SSH key was added at setup. Add one in your dashboard, under Settings › Server access.</p>
      )}
      {b.ssh_open ? (
        <div className="cp-recover">
          <p>Signed out of your dashboard? On a computer with your key, run this and open the link it prints:</p>
          <CopyText text={recoveryCommand(name)} />
        </div>
      ) : (
        <div className="cp-recover">
          <p>SSH is closed at your server&rsquo;s firewall. Open it to let in the keys on your server, and no one else.</p>
          <OpenSSH id={b.id} name={name} />
        </div>
      )}
      {lines.length > 0 && (
        <details className="cp-fold cp-identity">
          <summary>Server identity</summary>
          <p className="cp-hint">
            Recorded during setup. The first time you connect, ssh shows the server&rsquo;s fingerprint: it should be one of these. If ssh ever warns that the
            key changed, stop and write to us.
          </p>
          <ul className="cp-keys">
            {prints.map((p) => (
              <li key={p.fingerprint}>
                <b>{p.kind}</b> <span className="cp-mono">{p.fingerprint}</span>
              </li>
            ))}
          </ul>
          <p className="cp-hint">
            Or add these lines to <code>~/.ssh/known_hosts</code> on your computer, and ssh checks for you:
          </p>
          <CopyText text={lines.join("\n")} label="Copy lines" block />
        </details>
      )}
    </details>
  );
}

export function BoxCard({ b, calls, job, now = new Date(), openAccess = false }: { b: BoxRow; calls: CallRow[]; job: JobRow | null; now?: Date; openAccess?: boolean }) {
  if (b.status === "deleting" || b.status === "deleted") {
    // While it's deleted (and right after, until the page is next loaded): the live card.
    const j = job?.kind === "delete_server" ? job : null;
    return (
      <Deleting
        box={{ id: b.id, name: b.name }}
        status={b.status}
        job={j && { deleteData: j.delete_data, status: j.status, steps: j.steps, error: j.error }}
        deletedAt={b.deleted_at?.toISOString() ?? null}
        dataDeleted={b.data_deleted}
      />
    );
  }
  const [label, tone] = statusPill(b);
  const active = extrasOn(b.plan_status, Boolean(b.first_paid_at));
  const held = Boolean(b.signin_code && b.signin_expires_at && b.signin_expires_at > now);
  const view: BoxView = {
    id: b.id,
    name: b.name,
    status: b.status,
    domain: b.name ? boxDomain(b.name) : null,
    active,
    renewable: renewable(b),
    cancelAtPeriodEnd: b.cancel_at_period_end,
    periodEnd: day(b.current_period_end),
    hasSubscription: Boolean(b.stripe_subscription_id),
    hasCustomer: Boolean(b.stripe_customer_id),
    signin: b.status === "active" && !b.handoff_closed_at ? (held ? "held" : b.signin_requested_at ? "asked" : "expired") : null,
    signinUntil: held ? when(b.signin_expires_at) : "",
    serverType: b.server_type,
    own: b.provider === "own",
    price: b.stripe_subscription_id && !ENDED.has(b.plan_status) && !b.refunded_at ? priceWords(b.founding) : null,
    sizes: RESIZE_TYPES.filter((t) => b.server_type && t !== b.server_type && family(t) === family(b.server_type)),
  };
  const released = b.status === "released";
  const facts: [string, React.ReactNode][] = released ? [] : [["Subscription", planWords(b, now)]];
  if (b.server_type || (b.provider === "own" && b.ipv4)) facts.push(["Server", serverWords(b)]);
  if (b.status === "active" || b.status === "cert_pending") {
    facts.push(["Last check-in", `${when(b.last_heartbeat_at)}${b.last_version ? `, Tiffin ${b.last_version}` : ""}`]);
  }
  const list = notes(b, job);
  if (b.status === "active") {
    const r = b.backup_report;
    const copy = r?.lastCopyAt && when(new Date(r.lastCopyAt));
    const point = r?.recoveryPointAt && when(new Date(r.recoveryPointAt));
    facts.push(["Off-site backups", !r ? "No report yet" : r.state === "disabled" ? "Turned off on the box" : r.state === "custom" ? "Your own bucket" : copy ? `Last copy ${copy}` : "Waiting for the first confirmed copy"]);
    if (point) facts.push(["Recovery point", point]);
    if (active && overdueBackup(r, b.ready_at, now)) list.push({ tone: "bad", body: "Off-site copy overdue. Open Backups on your box to check the latest attempt." });
    if (r?.state === "managed" && !r.passphraseSaved) list.push({ tone: "warn", body: "Save the recovery passphrase in Backups. You’ll need it if you lose this server." });
  }
  return (
    <article className="cp-card cp-box" id={b.id} aria-labelledby={`${b.id}-name`}>
      <header className="cp-box-head">
        <div className="cp-box-title">
          <h2 id={`${b.id}-name`}>{b.name ?? "New box"}</h2>
          <span className="cp-pill" data-tone={tone}>
            {label}
          </span>
        </div>
        {b.name && (
          <p className="cp-box-addr">
            {b.dns_state === "live" && !released ? (
              <a href={dashboardUrl(b.name)}>{boxDomain(b.name)}</a>
            ) : (
              <>
                {boxDomain(b.name)} <span className="cp-muted">{addressWords(b as BoxRow & { name: string })}</span>
              </>
            )}
          </p>
        )}
      </header>

      {released && <p className="cp-box-line">{releasedLine(b.released_at)}</p>}

      <dl className="cp-box-facts">
        {facts.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>

      {list.length > 0 && (
        <ul className="cp-notes" role="status">
          {list.map((n, i) => (
            <li key={i} className="cp-note" data-tone={n.tone}>
              {n.body}
            </li>
          ))}
        </ul>
      )}

      <BoxActions box={view} />

      {b.provider !== "own" && b.name && (b.status === "active" || b.status === "cert_pending") && <ServerAccessFold b={b} name={b.name} open={openAccess} />}

      <details className="cp-fold" hidden={b.provider === "own" || undefined}>
        <summary>
          Hetzner activity <span className="cp-count">{calls.length === 200 ? "200+" : calls.length} calls</span>
        </summary>
        <p className="cp-hint">Every call we made with your Hetzner key, newest first.</p>
        <p className="cp-hint">
          We keep no key: each change asks for one, then forgets it.
          {b.token_fingerprint ? (
            <>
              {" "}
              Setup used the key with fingerprint <span className="cp-mono">{b.token_fingerprint}</span>.
            </>
          ) : null}
        </p>
        {calls.length > 0 && (
          <div className="cp-scroll cp-table-wrap">
            <table className="cp-log">
              <thead>
                <tr>
                  <th>When (UTC)</th>
                  <th>Why</th>
                  <th>Request</th>
                  <th>Answer</th>
                </tr>
              </thead>
              <tbody>
                {calls.map((c, i) => (
                  <tr key={i}>
                    <td>{c.at.toISOString().replace("T", " ").slice(0, 19)}</td>
                    <td>{c.purpose}</td>
                    <td>
                      {c.method} {c.path}
                    </td>
                    <td>{c.status ?? c.error ?? "no answer"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </details>
    </article>
  );
}

/** Deleted boxes, at the bottom: a small heading and one row each; folded away when there are several. */
export function DeletedList({ rows, invoices }: { rows: BoxRow[]; invoices: boolean }) {
  const list = (
    <ul className="cp-gone-list">
      {rows.map((b) => (
        <DeletedRow key={b.id} b={b} />
      ))}
    </ul>
  );
  const head = (
    <>
      Deleted <span className="cp-count">{rows.length}</span>
    </>
  );
  return (
    <section className="cp-gone" aria-label="Deleted boxes">
      {rows.length > 3 ? (
        <details>
          <summary className="cp-gone-head">{head}</summary>
          {list}
        </details>
      ) : (
        <>
          <h2 className="cp-gone-head">{head}</h2>
          {list}
        </>
      )}
      {invoices && (
        <p className="cp-gone-foot">
          <PastInvoices />
        </p>
      )}
    </section>
  );
}
