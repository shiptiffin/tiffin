"use client";
// The steps of /start that happen in the browser: connect Hetzner (the key is
// checked, and stays in this page's memory until setup starts), choose (name,
// size, place and a way into the server), pay (Stripe's form inside this
// page, so the page and the key are never left), watch, open. Nobody pays
// before they have seen what their Hetzner account can order and what it costs.
// First comes one question: a server you already have, at any provider (OwnFlow:
// a name, payment, then one command you run yourself), or a new Hetzner server.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { nameProblem, ZONE } from "@/lib/cloud/names";
import type { CheckResult, HetznerKey, Option } from "@/lib/cloud/hetzner";
import { CopyText } from "../account/account-actions";
import { EMAIL } from "../chrome";
import { Progress, Stopped, type Job } from "./progress";
import { ServerAccess, type Access } from "./server-access";

const SERVER_CHECK = `(
  . /etc/os-release
  echo "$PRETTY_NAME · $(uname -m)"
  awk '/^MemTotal:/ {print int($2/1024), "MiB RAM"}' /proc/meminfo
  case "$ID:$VERSION_ID" in
    ubuntu:24.04|ubuntu:26.04) ;;
    *) echo "Use Ubuntu 24.04 or 26.04 LTS"; exit 1 ;;
  esac
  case "$(uname -m)" in
    aarch64|x86_64) ;;
    *) echo "Use arm64 or amd64"; exit 1 ;;
  esac
  [ -d /run/systemd/system ] || { echo "Requires systemd"; exit 1; }
  sudo -n true 2>/dev/null || { echo "Requires passwordless sudo"; exit 1; }
  echo "Local checks passed. Confirm firewall access at your provider."
)`;

export function ServerCheck() {
  return (
    <details className="cp-server-check">
      <summary>Check your server before paying</summary>
      <p>Sign in to your server over SSH and paste this check. It installs nothing and sends us no data.</p>
      <CopyText text={SERVER_CHECK} block label="Copy check" />
      <p>We recommend at least 4 GB of memory. Confirm a public IPv4 address and inbound TCP ports 80 and 443 at your provider.</p>
      <p>After payment, the setup command installs system services, configures a firewall and key-based SSH, and connects your box address. Use a fresh server or an existing Tiffin box.</p>
    </details>
  );
}

const STEPS = ["Account", "Connect Hetzner", "Pay", "Create", "Open"];
/** The steps for a server the customer already has. */
const OWN_STEPS = ["Account", "Name", "Pay", "Run one command", "Open"];

export function Steps({ now, steps = STEPS }: { now: number; steps?: string[] }) {
  return (
    <ol className="cp-steps" aria-label="Steps">
      {steps.map((s, i) => (
        <li key={s} data-state={i < now ? "done" : i === now ? "now" : "next"} aria-current={i === now ? "step" : undefined}>
          {i === now && <span className="cp-step-index">Step {i + 1} of {steps.length}</span>}
          {s}
        </li>
      ))}
    </ol>
  );
}

/** The page's frame: the steps, the title and what belongs to the step. */
export function Frame({ step, title, sub, steps, children }: { step: number; title: string; sub?: string; steps?: string[]; children: React.ReactNode }) {
  return (
    <section className="cp wrap">
      <div className="cp-col">
        <Steps now={step} steps={steps} />
        <h1>{title}</h1>
        {sub && <p className="cp-sub">{sub}</p>}
        {children}
      </div>
    </section>
  );
}

const OFFLINE = "We couldn't reach the server. Check your connection and try again.";

type Answer<T> = T & { ok: boolean; message?: string; status: number };

/** POSTs JSON. Never throws: a failed request, even one that never got an answer (status 0), comes back as ok: false with a message. */
async function post<T>(url: string, body?: unknown): Promise<Answer<T>> {
  let res: Response;
  try {
    res = await fetch(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch {
    return { ok: false, message: OFFLINE, status: 0 } as Answer<T>;
  }
  const json = (await res.json().catch(() => ({ ok: false, message: "That didn't work. Try again in a minute." }))) as T & { ok: boolean; message?: string };
  if (!res.ok && json.ok !== false) return { ...json, ok: false, status: res.status };
  return { ...json, status: res.status };
}

/** Whether setup is running after all: an answer may have been lost on the way back (the server starts it once). */
async function setupStarted(boxId: string): Promise<boolean> {
  try {
    const res = await fetch(`/api/cloud/boxes/${boxId}`, { cache: "no-store" });
    const j = (await res.json()) as { box?: { status: string } };
    return j.box?.status === "provisioning" || j.box?.status === "cert_pending" || j.box?.status === "active";
  } catch {
    return false;
  }
}

// ---- Stripe's payment form, inside the page ----

/** Stripe.js on the release train of the server's API version (lib/cloud/stripe.ts). Always loaded from js.stripe.com, never bundled. */
const STRIPE_JS = "https://js.stripe.com/endive/stripe.js";

type EmbeddedCheckout = { mount(el: HTMLElement): void; destroy(): void };
// createEmbeddedCheckoutPage is this release's name for it (initEmbeddedCheckout was removed in it).
type StripeJs = (key: string) => { createEmbeddedCheckoutPage(o: { fetchClientSecret: () => Promise<string>; onComplete?: () => void }): Promise<EmbeddedCheckout> };

let stripeJs: Promise<StripeJs> | null = null;
function loadStripeJs(): Promise<StripeJs> {
  stripeJs ??= new Promise<StripeJs>((resolve, reject) => {
    const have = () => (window as unknown as { Stripe?: StripeJs }).Stripe;
    if (have()) return resolve(have()!);
    const el = document.createElement("script");
    el.src = STRIPE_JS;
    el.async = true;
    el.onload = () => (have() ? resolve(have()!) : reject(new Error("Stripe didn't load.")));
    el.onerror = () => reject(new Error("We couldn't load the payment form. Check your connection, or an ad blocker, and try again."));
    document.head.appendChild(el);
  });
  // A failed load can be tried again.
  stripeJs.catch(() => (stripeJs = null));
  return stripeJs;
}

// Stripe allows one payment form on a page at a time: each mount waits for the one before it to be taken down.
let lastForm: Promise<unknown> = Promise.resolve();

/**
 * The payment form. The session never redirects (redirect_on_completion:
 * never), so this page, and the Hetzner key in its memory, are still here
 * when onComplete runs.
 */
function PayForm({ pay, boxId, onComplete }: { pay: Pay; boxId: string; onComplete: () => void }) {
  const { publishableKey } = pay;
  const [confirmed, setConfirmed] = useState(false);
  const [founding, setFounding] = useState<boolean | null>(null);
  const slot = useRef<HTMLDivElement>(null);
  const done = useRef(onComplete);
  done.current = onComplete;
  const [error, setError] = useState("");
  const [tries, setTries] = useState(0);
  useEffect(() => {
    let gone = false;
    setError("");
    const mine = lastForm.then(async (): Promise<EmbeddedCheckout | null> => {
      if (gone) return null;
      try {
        // The session first, by ourselves: a failure here is ours to explain (Stripe's form would only say "Something went wrong").
        const [load, r] = await Promise.all([loadStripeJs(), post<{ clientSecret?: string; founding?: boolean }>("/api/cloud/checkout", { box: boxId })]);
        if (!r.ok || !r.clientSecret) throw new Error(r.message ?? "Payment isn't available right now.");
        if (gone) return null;
        if (typeof r.founding !== "boolean") throw new Error("Please reload this page to confirm the price.");
        setFounding(r.founding);
        if (pay.founding && !r.founding && !confirmed) return null;
        const secret = r.clientSecret;
        const form = await load(publishableKey).createEmbeddedCheckoutPage({ fetchClientSecret: async () => secret, onComplete: () => done.current() });
        if (gone || !slot.current) {
          form.destroy();
          return null;
        }
        form.mount(slot.current);
        return form;
      } catch (e) {
        if (!gone) setError(e instanceof Error && e.message ? e.message : "Payment isn't available right now.");
        return null;
      }
    });
    lastForm = mine;
    return () => {
      gone = true;
      lastForm = mine.then((form) => form?.destroy()).catch(() => {});
    };
  }, [publishableKey, tries, boxId, pay.founding, confirmed]);
  return (
    <>
      {founding === null && !error && <p role="status">Checking your monthly price…</p>}
      {founding !== null && <p className="cp-price-note" role="status">
        <strong>{founding ? "$12 a month for 24 months, then $19 a month" : "$19 a month per box"}</strong> before tax.
      </p>}
      {founding === false && pay.founding && !confirmed && (
        <div className="cp-row">
          <p className="cp-err" role="alert">The founding price is unavailable for this checkout. You haven’t been charged.</p>
          <button className="btn btn-quiet" type="button" onClick={() => setConfirmed(true)}>Continue at $19 a month</button>
        </div>
      )}
      <div ref={slot} className="cp-pay" />
      {error && (
        <div className="cp-row">
          <p className="cp-err" role="alert">
            {error}
          </p>
          <button type="button" className="cp-link" onClick={() => setTries((n) => n + 1)}>
            Try again
          </button>
        </div>
      )}
    </>
  );
}

/** How to make a key that sees only one project, with direct links. */
export function HetznerGuide() {
  return (
    <ol className="cp-guide">
      <li>
        Open the{" "}
        <a href="https://console.hetzner.cloud/projects" target="_blank" rel="noreferrer">
          Hetzner Cloud Console
        </a>{" "}
        (no account yet?{" "}
        <a href="https://accounts.hetzner.com/signUp" target="_blank" rel="noreferrer">
          sign up
        </a>
        ).
      </li>
      <li>
        Click <strong>+ New project</strong> and call it <strong>shiptiffin</strong>. A project of its own means the key sees only
        this box, nothing else you run at Hetzner.
      </li>
      <li>
        In that project: <strong>Security</strong> → <strong>API tokens</strong> → <strong>Generate API token</strong>. Name it
        ShipTiffin and choose <strong>Read &amp; Write</strong>.
      </li>
      <li>Copy the token (Hetzner shows it once) and paste it below.</li>
    </ol>
  );
}

/** Dollars always: exact for a USD account, approximate (≈) when converted. */
function dollars(n: number, currency: string, usdRate: number | null) {
  if (usdRate == null) return money(n, currency);
  const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", maximumFractionDigits: 2 }).format(n * usdRate);
  return currency.toUpperCase() === "USD" ? usd : `≈ ${usd}`;
}

function money(n: number, currency: string) {
  try {
    return new Intl.NumberFormat("en", { style: "currency", currency, maximumFractionDigits: 2 }).format(n);
  } catch {
    return `${n.toFixed(2)} ${currency}`;
  }
}

/** Paste and check a key. Calls onChecked with the key and what it can order. */
export function KeyField({ boxId, onChecked, label = "Hetzner API token" }: { boxId: string; onChecked: (token: string, r: Extract<CheckResult, { ok: true }>) => void; label?: string }) {
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function check(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const r = await post<CheckResult>(`/api/cloud/boxes/${boxId}/check`, { token: token.trim() });
    setBusy(false);
    if (r.ok) onChecked(token.trim(), r as Extract<CheckResult, { ok: true }>);
    else setError(r.message ?? "That key didn't work.");
  }
  return (
    <form className="cp-field" onSubmit={check}>
      <label htmlFor="hz-token">{label}</label>
      <input id="hz-token" type="password" className="cp-mono" autoComplete="off" spellCheck={false} value={token} onChange={(e) => setToken(e.target.value)} placeholder="Paste the token" />
      <div className="cp-row">
        <button className="btn btn-primary" disabled={busy || token.trim().length < 20}>
          {busy ? "Checking with Hetzner…" : "Check the key"}
        </button>
      </div>
      {error && (
        <p className="cp-err" role="alert">
          {error}
        </p>
      )}
    </form>
  );
}

/** provider: "own" once the customer chose a server they already have (a name is reserved and a command was made). */
type Box = { id: string; name: string | null; status: string; fingerprint: string | null; provider: "hetzner" | "own" };

/** What paying needs: Stripe's publishable key (public by design) and whether the founding price applies. */
export type Pay = { publishableKey: string; founding: boolean };

/** What the customer chose before paying. It stays, with the key, in this page's memory until setup starts. */
type Choice = { name: string; serverType: string; location: string; sshKeys: { key: string; source: string }[]; option: Option | null };

/** How long the page waits for Stripe to confirm a payment its form just completed (it asks every 2 seconds). */
const CONFIRM_TRIES = 45;

export function StartFlow({ box: initialBox, job: initialJob, pay, initialProvider = null }: { box: Box; job: Job; pay: Pay; initialProvider?: Box["provider"] | null }) {
  const [name, setName] = useState(initialBox.name);
  const box = { ...initialBox, name };
  const [status, setStatus] = useState(box.status);
  const [job, setJob] = useState<Job>(initialJob);
  const [checked, setChecked] = useState<{ token: string; r: Extract<CheckResult, { ok: true }> } | null>(null);
  // Not paid yet: what was chosen (the payment form shows while it is set).
  const [choice, setChoice] = useState<Choice | null>(null);
  // The payment form completed: setup is being started with the key still in memory.
  const [starting, setStarting] = useState(false);
  const [notice, setNotice] = useState("");
  const unpaid = status === "awaiting_payment";
  // Where the box runs: asked first, unless an earlier visit already settled it.
  const [where, setWhere] = useState<"own" | "hetzner" | null>(box.provider === "own" ? "own" : box.name || box.fingerprint || !["awaiting_payment", "paid", "failed"].includes(box.status) ? "hetzner" : initialProvider);

  // Live progress while the worker runs, and while the certificate is pending
  // (often, while the worker itself waits for it; slowly once it has handed
  // over to the minutely check).
  const handedOver = Boolean(job?.steps.some((s) => s.text.startsWith("Installed. The certificate is still pending")));
  useEffect(() => {
    if (status !== "provisioning" && status !== "cert_pending") return;
    let stop = false;
    let t: ReturnType<typeof setTimeout>;
    const tick = async () => {
      try {
        // watch=1: this is the setup screen watching (the route counts how setup ended).
        const res = await fetch(`/api/cloud/boxes/${box.id}?watch=1`, { cache: "no-store" });
        const j = (await res.json()) as { box?: { status: string; name: string | null }; job?: Job };
        if (!stop && j.box) {
          setStatus(j.box.status);
          if (j.box.name) setName(j.box.name);
          setJob(j.job ?? null);
        }
      } catch {}
      if (!stop) t = setTimeout(tick, status === "cert_pending" && handedOver ? 15_000 : 2000);
    };
    t = setTimeout(tick, 1500);
    return () => {
      stop = true;
      clearTimeout(t);
    };
  }, [status, box.id, handedOver]);

  // Leaving now would lose the key (and, while paying, the place in the form): the browser asks first.
  const holding = Boolean(checked) && (unpaid || starting);
  useEffect(() => {
    if (!holding) return;
    const ask = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [holding]);

  /**
   * The payment form completed. Start setup with what was chosen and the key
   * this page still holds. The server confirms the payment with Stripe
   * itself; 402 means Stripe hasn't confirmed it yet, so ask again shortly.
   */
  const startAfterPayment = useCallback(async () => {
    if (!checked || !choice) return;
    setStarting(true);
    setNotice("");
    const body = { token: checked.token, name: choice.name, serverType: choice.serverType, location: choice.location, sshKeys: choice.sshKeys };
    let why = "Stripe hasn't confirmed the payment yet. Give it a minute, then create the box below.";
    for (let i = 0; i < CONFIRM_TRIES; i++) {
      const res = await post(`/api/cloud/boxes/${box.id}/create`, body);
      if (res.ok || (await setupStarted(box.id))) {
        setName(choice.name);
        setStatus("provisioning");
        setStarting(false);
        return;
      }
      if (res.status !== 402 && res.status !== 0) {
        why = res.message ?? "Setup couldn't start.";
        break;
      }
      await new Promise((r) => setTimeout(r, 2000));
    }
    // Paid, but setup didn't start (the name was taken meanwhile, say): the box waits as paid, and is created from the form below.
    setNotice(`Checkout closed. Setup is still pending. ${why}`);
    setChoice(null);
    setStatus("paid");
    setStarting(false);
  }, [checked, choice, box.id]);

  if (where === "own") return <OwnFlow box={initialBox} job={initialJob} pay={pay} onBack={() => setWhere(null)} />;
  if (where === null) {
    return (
      <Frame step={1} steps={["Account", "Server", "Pay", "Set up", "Open"]} title="Where should your box run?" sub="Either way it is your server, in your account, and the price is the same.">
        <div className="cp-options">
          <button type="button" className="cp-option cp-where" onClick={() => setWhere("own")}>
            <b>On a server you already have</b>
            <small>
              Any provider. Ubuntu 26.04 or 24.04, a public IPv4 address, ports 80 and 443 open. You run one command from your computer;
              we never get a login to the server.
            </small>
          </button>
          <button type="button" className="cp-option cp-where" onClick={() => setWhere("hetzner")}>
            <b>On a new Hetzner server</b>
            <small>We create it in your Hetzner account with an API token you paste, then forget the token. Ready in about five minutes.</small>
          </button>
        </div>
        <p className="cp-hint">
          Not ready for a server? <a href="/docs/local">Try a box on your Mac for free</a> with tiffin try, then come back and move the project here.
        </p>
      </Frame>
    );
  }
  if (status === "provisioning" || status === "cert_pending" || status === "active") {
    return (
      <Frame step={status === "active" ? 4 : 3} title={status === "active" ? "Your box is ready" : "Creating your box"}>
        <Progress box={box} status={status} job={job} />
      </Frame>
    );
  }
  if (starting) {
    return (
      <Frame step={3} title="Creating your box">
        <div className="cp-card" role="status">
          <p className="cp-sub">Payment received. Starting setup…</p>
        </div>
      </Frame>
    );
  }
  const paying = unpaid && checked && choice;
  const step = paying ? 2 : unpaid ? 1 : 3;
  const title = paying ? "Start your subscription" : checked ? "Choose your box" : "Connect Hetzner";
  const sub = paying
    ? "One subscription per box. Setup starts the moment the payment goes through."
    : checked
      ? undefined
      : unpaid
        ? "First we check what your Hetzner account can order, and what it costs. You pay after that; nothing is charged before."
        : status === "paid"
          ? "Your payment went through. Paste your Hetzner token to set up the box: we never stored it."
          : undefined;
  return (
    <Frame step={step} title={title} sub={sub}>
      {status === "failed" && <Stopped box={box} job={job} />}
      {notice && (
        <p className="cp-err" role="alert">
          {notice}
        </p>
      )}
      {!checked ? (
        <div className="cp-card">
          <div className="cp-row spread">
            <h2>Your Hetzner API token</h2>
            {(unpaid || status === "paid" || status === "failed") && (
              <button type="button" className="cp-link" onClick={() => setWhere(null)}>
                Use a server I already have
              </button>
            )}
          </div>
          <HetznerGuide />
          <KeyField boxId={box.id} onChecked={(token, r) => setChecked({ token, r })} />
          <p className="cp-hint">
            We use the key to set up your server, then forget it; a resize later asks for a key again. Every call we make with it
            is listed in your account. Delete the token in Hetzner whenever you like; your box keeps running.
          </p>
        </div>
      ) : (
        <>
          {/* Kept mounted (hidden) while paying, so going back finds the name, size and SSH keys as they were. */}
          <div hidden={Boolean(paying)}>
            <Choose
              box={box}
              token={checked.token}
              r={checked.r}
              unpaid={unpaid}
              onContinue={setChoice}
              onStarted={(n) => {
                setName(n);
                setStatus("provisioning");
              }}
              onBack={() => {
                setChoice(null);
                setChecked(null);
              }}
            />
          </div>
          {paying && (
            <div className="cp-card">
              <div className="cp-row spread">
                <h2>Managed service</h2>
                <button type="button" className="cp-link" onClick={() => setChoice(null)}>
                  Change name or size
                </button>
              </div>
              <ul className="cp-perks">
                <li>Tiffin installed on your own server, then kept up to date</li>
                <li>Monitoring from outside, with an email if your box stops answering</li>
                <li>Backups copied off your server every 6 hours, encrypted with a key only you hold; kept 30 days</li>
                <li>
                  Your address, <strong>{choice.name}.{ZONE}</strong>, with HTTPS
                </li>
                <li>Resizing from your account, and support by email</li>
              </ul>
              <ul className="cp-facts">
                {choice.option && (
                  <li>
                    Hetzner bills the server itself, directly: {dollars(choice.option.monthlyNet, checked.r.currency, checked.r.usdRate)} a month before VAT for{" "}
                    {choice.option.serverType} in {choice.option.city}, with its address and a 40 GB data volume.
                  </li>
                )}
                <li>Cancel any time. Your server and apps keep running.</li>
                <li>14-day money-back guarantee.</li>
              </ul>
              <PayForm pay={pay} boxId={box.id} onComplete={startAfterPayment} />
              <p className="cp-hint">Payment by Stripe, inside this page. Keep the page open: your box is created as soon as the payment goes through.</p>
            </div>
          )}
        </>
      )}
    </Frame>
  );
}

const NO_KEYS: HetznerKey[] = [];

type NameAnswer = { name: string; available: boolean; message: string };

/** Whether the typed name is free, asked of the server a moment after typing stops (never for a name the box already has). */
function useNameFree(name: string, why: string | null, locked: boolean): NameAnswer | null {
  const [free, setFree] = useState<NameAnswer | null>(null);
  // Answers already given, so going back to a name doesn't ask again.
  const asked = useRef(new Map<string, NameAnswer>());
  useEffect(() => {
    if (locked || !name || why) return;
    const known = asked.current.get(name);
    if (known) {
      setFree(known);
      return;
    }
    let stop = false;
    const t = setTimeout(async () => {
      try {
        const res = await fetch(`/api/cloud/names?name=${encodeURIComponent(name)}`, { cache: "no-store" });
        const j = (await res.json()) as { available?: boolean; message?: string };
        if (typeof j.available !== "boolean") return;
        const answer = { name, available: j.available, message: j.message ?? "" };
        asked.current.set(name, answer);
        if (!stop) setFree(answer);
      } catch {}
    }, 500);
    return () => {
      stop = true;
      clearTimeout(t);
    };
  }, [name, why, locked]);
  return free;
}

function Choose({
  box,
  token,
  r,
  unpaid,
  onContinue,
  onStarted,
  onBack,
}: {
  box: Box;
  token: string;
  r: Extract<CheckResult, { ok: true }>;
  /** Not paid yet: the form leads to the payment form (onContinue) instead of starting setup. */
  unpaid: boolean;
  onContinue: (c: Choice) => void;
  onStarted: (name: string) => void;
  onBack: () => void;
}) {
  const [name, setName] = useState(box.name ?? "");
  const [pick, setPick] = useState(r.suggested ? `${r.suggested.serverType}@${r.suggested.location}` : "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [access, setAccess] = useState<Access>({ keys: [], skipped: false, blocked: null });
  const onAccess = useCallback((a: Access) => setAccess(a), []);
  const why = name ? nameProblem(name) : null;
  const free = useNameFree(name, why, Boolean(box.name));
  const taken = free?.name === name && !free.available;
  const eu = useMemo(() => r.options.filter((o) => o.region === "eu"), [r.options]);
  const us = useMemo(() => r.options.filter((o) => o.region === "us"), [r.options]);

  async function create(e: React.FormEvent) {
    e.preventDefault();
    const [serverType, location] = pick.split("@") as [string, string];
    // Exactly the keys the owner reviewed above, as they were shown.
    const sshKeys = access.keys.map(({ key, source }) => ({ key, source }));
    if (unpaid) {
      onContinue({ name, serverType, location, sshKeys, option: r.options.find((o) => o.serverType === serverType && o.location === location) ?? null });
      return;
    }
    setBusy(true);
    setError("");
    const res = await post(`/api/cloud/boxes/${box.id}/create`, { token, name, serverType, location, sshKeys });
    if (res.ok || (await setupStarted(box.id))) onStarted(name);
    else {
      setError(res.message ?? "Setup couldn't start.");
      setBusy(false);
    }
  }

  const group = (title: string, opts: Option[]) =>
    opts.length > 0 && (
      <fieldset className="cp-field" style={{ border: 0, padding: 0, margin: 0 }}>
        <legend className="cp-label">{title}</legend>
        <div className="cp-options">
          {opts.map((o) => {
            const id = `${o.serverType}@${o.location}`;
            return (
              <label key={id} className="cp-option">
                <input type="radio" name="size" value={id} checked={pick === id} disabled={!o.available} onChange={() => setPick(id)} />
                <b>
                  {o.serverType} · {o.city}
                </b>
                <span className="cp-price">{dollars(o.monthlyNet, r.currency, r.usdRate)}/mo</span>
                <small>
                  {o.cores} vCPU{o.arch === "arm64" ? " (ARM)" : ""}, {o.memoryGB} GB RAM, {o.diskGB} GB disk + 40 GB data volume
                  {o.available ? "" : " · sold out here right now"}
                </small>
              </label>
            );
          })}
        </div>
      </fieldset>
    );

  const accessReady = !access.blocked && (access.skipped || access.keys.length > 0);
  return (
    <form onSubmit={create}>
      <div className="cp-card">
        <div className="cp-row spread">
          <h2>Name, size and place</h2>
          <button type="button" className="cp-link" onClick={onBack}>
            Use another key
          </button>
        </div>
        <p className="cp-ok">Key checked: read &amp; write, prices from your account.</p>
        {r.servers > 0 && (
          <p className="cp-hint">
            This project already has {r.servers} server{r.servers > 1 ? "s" : ""}. We only ever touch what we create for this box (labelled
            shiptiffin-box with its id), but a new, empty project keeps the key away from everything else.
          </p>
        )}
        <div className="cp-field">
          <label htmlFor="box-name">Name</label>
          <div className="cp-name">
            <input
              id="box-name"
              type="text"
              value={name}
              readOnly={Boolean(box.name)}
              onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ""))}
              placeholder="your-name"
              autoComplete="off"
              spellCheck={false}
              maxLength={30}
            />
            <span>.{ZONE}</span>
          </div>
          {why ? (
            <p className="cp-err">{why}</p>
          ) : taken ? (
            <p className="cp-err">{free.message}</p>
          ) : (
            <p className="cp-hint">
              {free?.name === name && free.available ? `${free.message} ` : ""}Your dashboard will be dashboard.{name || "your-name"}.{ZONE}; apps go under it.
              Add your own domain any time.
            </p>
          )}
        </div>
        {group("Europe", eu)}
        {group("United States", us)}
        {r.options.length === 0 ? (
          <p className="cp-err">Hetzner offers none of our sizes to this account right now. Try again later{unpaid ? "; nothing has been charged" : ""}.</p>
        ) : (
          !r.options.some((o) => o.available) && (
            <p className="cp-err">Every size we offer is sold out at Hetzner right now. Try again later{unpaid ? "; nothing has been charged" : ""}.</p>
          )
        )}
        <p className="cp-hint">
          Prices are Hetzner&rsquo;s, from your account, before VAT: the server, its IPv4 address and a 40 GB data volume. Hetzner bills
          you directly
          {r.currency.toUpperCase() !== "USD" && r.usdRate != null
            ? `, in ${r.currency.toUpperCase()}; the dollar amounts are approximate, at today's exchange rate`
            : ""}
          .
        </p>
      </div>
      <ServerAccess hetzner={r.sshKeys ?? NO_KEYS} onChange={onAccess} />
      <div className="cp-create">
        <div className="cp-row">
          <button className="btn btn-primary" disabled={busy || !name || Boolean(why) || taken || !pick || !accessReady}>
            {busy ? "Starting…" : unpaid ? "Continue to payment" : "Create my box"}
          </button>
          <span className="cp-hint">
            {access.blocked ??
              (access.keys.length
                ? `With ${access.keys.length === 1 ? "your SSH key" : `${access.keys.length} SSH keys`}.`
                : access.skipped
                  ? "Without SSH."
                  : "Add a key above, or continue without SSH.")}
          </span>
        </div>
        {error && (
          <p className="cp-err" role="alert">
            {error}
          </p>
        )}
      </div>
    </form>
  );
}

// ---- a server the customer already has ----

type EnrollCommand = { code: string; name: string; expires: string };

const INSTALL_CLI = "curl -fsSL https://shiptiffin.com/install.sh | sh";

/**
 * A server you already have, at any provider: pick a name, pay, then run one
 * command on your own computer (tiffin go-live). The server asks us with the
 * command's one-time code, we point the name at it and sign its licence, and
 * Tiffin is installed from your computer over SSH. We never connect to the
 * server. The code is shown once and kept only as a hash, so a reload asks
 * for a new command.
 */
function OwnFlow({ box: initialBox, job: initialJob, pay, onBack }: { box: Box; job: Job; pay: Pay; onBack: () => void }) {
  const [name, setName] = useState(initialBox.name ?? "");
  const [status, setStatus] = useState(initialBox.status);
  const [job, setJob] = useState<Job>(initialJob);
  const [paying, setPaying] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [cmd, setCmd] = useState<EnrollCommand | null>(null);
  const locked = Boolean(initialBox.name);
  const why = name ? nameProblem(name) : null;
  const free = useNameFree(name, why, locked);
  const taken = free?.name === name && !free.available;
  const unpaid = status === "awaiting_payment";
  const running = status === "provisioning" || status === "cert_pending";

  // While a command is out, or the server is being enrolled: watch for it.
  const watching = status !== "active" && (Boolean(cmd) || running);
  useEffect(() => {
    if (!watching) return;
    let stop = false;
    let t: ReturnType<typeof setTimeout>;
    const tick = async () => {
      try {
        const res = await fetch(`/api/cloud/boxes/${initialBox.id}?job=enroll${running ? "&watch=1" : ""}`, { cache: "no-store" });
        const j = (await res.json()) as { box?: { status: string }; job?: Job };
        if (!stop && j.box) {
          setStatus(j.box.status);
          setJob(j.job ?? null);
        }
      } catch {}
      if (!stop) t = setTimeout(tick, 3000);
    };
    t = setTimeout(tick, 2000);
    return () => {
      stop = true;
      clearTimeout(t);
    };
  }, [watching, running, initialBox.id]);

  /** Asks for the command. After the payment form: Stripe may need a moment to confirm (402), so it asks again. */
  const getCommand = useCallback(
    async (afterPayment: boolean) => {
      setBusy(true);
      setError("");
      let why = "That didn't work. Try again in a minute.";
      for (let i = 0; i < (afterPayment ? CONFIRM_TRIES : 1); i++) {
        const res = await post<EnrollCommand>(`/api/cloud/boxes/${initialBox.id}/enroll`, { name });
        if (res.ok) {
          setCmd({ code: res.code, name: res.name, expires: res.expires });
          setPaying(false);
          setStatus((s) => (s === "awaiting_payment" ? "paid" : s));
          setBusy(false);
          return;
        }
        why = res.status === 402 ? "Stripe hasn't confirmed the payment yet. Give it a minute, then get the command below." : (res.message ?? why);
        if (res.status !== 402 && res.status !== 0) break;
        if (afterPayment) await new Promise((r) => setTimeout(r, 2000));
      }
      if (afterPayment) {
        setPaying(false);
        setStatus("paid");
        why = `Setup is still pending. ${why}`;
      }
      setError(why);
      setBusy(false);
    },
    [initialBox.id, name],
  );

  const domain = `${name || "your-name"}.${ZONE}`;

  if (status === "active") {
    return (
      <Frame step={4} steps={OWN_STEPS} title="Your box is ready">
        <div className="cp-card">
          <h2>{domain} is up and running</h2>
          <p className="cp-sub">
            It runs on your own server. We keep Tiffin updated and watch it from outside. Check Backups in your dashboard for your first off-site copy and save the recovery passphrase.
          </p>
          <div className="cp-row">
            <a className="btn btn-primary" href={`/api/cloud/boxes/${initialBox.id}/open`}>
              Open your dashboard
            </a>
            <a className="btn btn-quiet" href="/account">
              Your account
            </a>
          </div>
          <p className="cp-hint">
            The command also printed a one-time sign-in link. To bring a project over from another box, run tiffin projects move &lt;project&gt;
            --from &lt;box&gt; --to {name}.
          </p>
        </div>
      </Frame>
    );
  }

  if (paying) {
    return (
      <Frame step={2} steps={OWN_STEPS} title="Start your subscription" sub="One subscription per box. You get the command for your server the moment the payment goes through.">
        <div className="cp-card">
          <div className="cp-row spread">
            <h2>Managed service</h2>
            <button type="button" className="cp-link" onClick={() => setPaying(false)} disabled={busy}>
              Change the name
            </button>
          </div>
          <ul className="cp-perks">
            <li>Tiffin on your own server, kept up to date</li>
            <li>Monitoring from outside, with an email if your box stops answering</li>
            <li>Backups copied off your server every 6 hours, encrypted with a key only you hold; kept 30 days</li>
            <li>
              Your address, <strong>{domain}</strong>, with HTTPS
            </li>
            <li>Support by email</li>
          </ul>
          <ul className="cp-facts">
            <li>Your provider bills the server itself, as it does now.</li>
            <li>Cancel any time. Your server and apps keep running.</li>
            <li>14-day money-back guarantee.</li>
          </ul>
          {busy ? (
            <p className="cp-sub" role="status">
              Payment received. Getting your command…
            </p>
          ) : (
            <PayForm pay={pay} boxId={initialBox.id} onComplete={() => void getCommand(true)} />
          )}
          <p className="cp-hint">Payment by Stripe, inside this page. Keep the page open: the command appears here.</p>
        </div>
      </Frame>
    );
  }

  const failed = status === "failed";
  const stopped = failed && job?.status === "failed";
  const title = cmd || running ? "Run one command" : unpaid ? "Name your box" : "Get your command";
  return (
    <Frame
      step={cmd || running ? 3 : unpaid ? 1 : 3}
      steps={OWN_STEPS}
      title={title}
      sub={
        cmd || running
          ? undefined
          : unpaid
            ? "Your box gets an address under shiptiffin.app. You pay next, then run one command that turns your server into the box."
            : "Your payment went through. The command turns your server into the box."
      }
    >
      {stopped && !cmd && (
        <div className="cp-card" role="alert">
          <h2>The last try stopped</h2>
          {(job?.error || job?.steps.at(-1)?.text) && <p className="cp-err">{job?.error ?? job?.steps.at(-1)?.text}</p>}
          <p className="cp-hint">
            Nothing on your server was changed by us. Get a new command and run it again. If it stops again, write to <a href={`mailto:${EMAIL}`}>{EMAIL}</a>.
          </p>
        </div>
      )}
      {error && (
        <p className="cp-err" role="alert">
          {error}
        </p>
      )}
      {cmd ? (
        <div className="cp-card">
          <h2>On your computer, run</h2>
          <CopyText text={`tiffin go-live root@YOUR_SERVER_IP --name ${cmd.name} --code ${cmd.code}`} block />
          <p className="cp-hint">
            Put your server&rsquo;s address in place of YOUR_SERVER_IP (and its user in place of root, if it has another with sudo). The code works
            once, for an hour. To install the CLI, get <code>minisign</code> from your package manager first. <a href="/install.sh">Review the installer</a>.
          </p>
          <CopyText text={INSTALL_CLI} />
          <ul className="cp-facts">
            <li>The server needs Ubuntu 26.04 or 24.04, a public IPv4 address, and ports 80 and 443 open to the internet.</li>
            <li>
              The command checks the server, has it ask us for <strong>{cmd.name}.{ZONE}</strong>, and installs Tiffin over your own SSH connection.
              It takes about five minutes.
            </li>
            <li>We never get a login to your server, and no key for your provider.</li>
            <li>Use a fresh server. To bring projects from another box, move them once this one is ready.</li>
          </ul>
          <p className="cp-sub" role="status">
            {status === "cert_pending"
              ? `${cmd.name}.${ZONE} points at your server. Waiting for its dashboard to answer…`
              : status === "provisioning"
                ? (job?.steps.at(-1)?.text ?? "Your server asked. Giving it its name and licence…")
                : stopped
                  ? `The last try stopped: ${job?.error ?? job?.steps.at(-1)?.text ?? "run the command again"}`
                  : "Waiting for your server to ask. This page follows along."}
          </p>
        </div>
      ) : running ? (
        <div className="cp-card">
          <h2>
            {name}.{ZONE}
          </h2>
          <p className="cp-sub" role="status">
            {status === "cert_pending"
              ? "The name points at your server and its licence is ready. Waiting for the dashboard to answer: the command is still installing Tiffin, or ports 80 and 443 are not open yet."
              : (job?.steps.at(-1)?.text ?? "Your server asked. Giving it its name and licence…")}
          </p>
          <p className="cp-hint">This page follows along. The command can be run again; if its code ran out, get a new one.</p>
          <div className="cp-row">
            <button type="button" className="btn btn-quiet" disabled={busy} onClick={() => void getCommand(false)}>
              {busy ? "Getting it…" : "Get a new command"}
            </button>
          </div>
        </div>
      ) : (
        <form
          className="cp-card"
          onSubmit={(e) => {
            e.preventDefault();
            if (unpaid) setPaying(true);
            else void getCommand(false);
          }}
        >
          <div className="cp-row spread">
            <h2>A server you already have</h2>
            {!locked && (
              <button type="button" className="cp-link" onClick={onBack}>
                Use a new Hetzner server
              </button>
            )}
          </div>
          <div className="cp-field">
            <label htmlFor="own-name">Name</label>
            <div className="cp-name">
              <input
                id="own-name"
                type="text"
                value={name}
                readOnly={locked}
                onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ""))}
                placeholder="your-name"
                autoComplete="off"
                spellCheck={false}
                maxLength={30}
              />
              <span>.{ZONE}</span>
            </div>
            {why ? (
              <p className="cp-err">{why}</p>
            ) : taken ? (
              <p className="cp-err">{free.message}</p>
            ) : (
              <p className="cp-hint">
                {free?.name === name && free.available ? `${free.message} ` : ""}Your dashboard will be dashboard.{domain}; apps go under it. Add your
                own domain any time.
              </p>
            )}
          </div>
          <ul className="cp-facts">
            <li>Any provider: the server needs Ubuntu 26.04 or 24.04, a public IPv4 address, and ports 80 and 443 open.</li>
            <li>You run one command from your computer. We never get a login to the server.</li>
            {unpaid && <li>Nothing is charged before the next step.</li>}
          </ul>
          {unpaid && <ServerCheck />}
          <div className="cp-row">
            <button className="btn btn-primary" disabled={busy || !name || Boolean(why) || taken}>
              {busy ? "Getting it…" : unpaid ? "Continue to payment" : "Get the command"}
            </button>
          </div>
        </form>
      )}
    </Frame>
  );
}
