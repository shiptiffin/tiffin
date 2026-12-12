import { redirect } from "next/navigation";
// /start: sign up, then say where the box runs. A server you already have, at
// any provider: pick a name, pay, run one command (tiffin go-live). A new
// Hetzner server: connect Hetzner (the key is checked, and what it can order
// is shown with prices), pick a name, size and place, pay, watch the box being
// made, open it. Nobody pays before they have seen what their Hetzner account
// can order. Until sign-up opens (secrets set, the provisioner's tables made)
// it shows the sign-up list instead.
import type { Metadata } from "next";
import { pageMeta } from "@/lib/meta";
import { foundingCoupon, signupOpen, stripePublishable } from "@/lib/cloud/config";
import { boxesFor, foundingCount, latestJob, pendingBox, type BoxRow } from "@/lib/cloud/db";
import { FOUNDING_LIMIT } from "@/lib/cloud/stripe";
import { unavailableServices } from "@/lib/cloud/readiness";
import { currentAccount } from "@/lib/cloud/session";
import { MESSAGES, type ErrorCode } from "@/lib/form";
import { SignInForm } from "../sign-in/sign-in-form";
import { Frame, ServerCheck, StartFlow } from "./start-flow";
import { Waitlist } from "./waitlist";
import "../cloud.css";

export const metadata: Metadata = pageMeta({
  title: "Get started",
  description:
    "Set up a Tiffin box on a server you already have, at any provider, or on a new one in your own Hetzner Cloud account: $19 a month per box, $12 for the first 100 customers.",
  path: "/start",
});

export const dynamic = "force-dynamic";

type Search = { provider?: string; error?: string; box?: string; new?: string };

export default async function Start({ searchParams }: { searchParams: Promise<Search> }) {
  const sp = await searchParams;
  if (!(await signupOpen())) {
    const code = sp.error && sp.error in MESSAGES ? (sp.error as ErrorCode) : undefined;
    return <Waitlist code={code} />;
  }
  const paused = (await unavailableServices()).length > 0;
  const provider = sp.provider === "own" || sp.provider === "hetzner" ? sp.provider : null;
  const acct = await currentAccount();
  if (!acct) {
    return (
      <Frame
        step={0}
        steps={["Account", "Server", "Pay", "Set up", "Open"]}
        title="Set up your managed box"
        sub="Choose where to run it. Sign in to continue and review the cost before you pay."
      >
        {paused && <p className="cp-err" role="status">New subscriptions are temporarily paused while we verify setup and backups. You can still sign in.</p>}
        <div className="cp-options" aria-label="Server choice">
          <a className="cp-option cp-where" href="/start?provider=own" aria-current={provider === "own" ? "true" : undefined}>
            <b>Use my own server</b>
            <small>Any provider. Start with a fresh Ubuntu 24.04 or 26.04 server with a public IPv4 address. You run one command over SSH.</small>
          </a>
          <a className="cp-option cp-where" href="/start?provider=hetzner" aria-current={provider === "hetzner" ? "true" : undefined}>
            <b>Create a new Hetzner server</b>
            <small>We set it up in your Hetzner account using a temporary API token. Hetzner bills you separately for the server.</small>
          </a>
        </div>
        {provider && <p className="cp-ok" role="status">Selected {provider === "own" ? "your own server" : "a new Hetzner server"}. You can change this before paying.</p>}
        {provider === "own" && <ServerCheck />}
        <SignInForm next={provider ? `/start?provider=${provider}` : "/start"} />
        <p className="cp-hint"><a href="/docs/local">Try it free on a Mac</a> without signing in or renting a server.</p>
      </Frame>
    );
  }
  const boxes = await boxesFor(acct.id);
  const inSetup = [...boxes].reverse().find((b) => b.status === "paid" || b.status === "provisioning" || b.status === "cert_pending" || b.status === "failed");
  const justDone = sp.box ? boxes.find((b) => b.id === sp.box && b.status === "active") : undefined;
  let current: BoxRow | undefined = sp.new ? undefined : (inSetup ?? justDone);

  if (!current) {
    // Someone who already has a box and clicked Get started wants their account, not
    // a second box; adding one goes through the account's /start?new=1.
    const active = boxes.filter((b) => b.status === "active").length;
    if (active > 0 && !sp.new) redirect("/account");
    // The box-to-be: one unpaid row per account, used again until it is paid. The
    // Hetzner calls made with the customer's key before payment are recorded on it.
    if (paused) return (
      <Frame step={1} steps={["Account", "Server", "Pay", "Set up", "Open"]} title="New subscriptions are temporarily paused">
        <p>We’re checking setup and backup services. You haven’t been charged. Please try again shortly.</p>
        <p><a href="/account">View my account</a> · <a href="/docs/local">Try it on a Mac</a></p>
      </Frame>
    );
    current = await pendingBox(acct.id, acct.email);
  }

  const job = await latestJob(current.id, [current.provider === "own" ? "enroll" : "provision"]);
  const coupon = foundingCoupon();
  const founding = current.status === "awaiting_payment" && coupon != null && (await foundingCount()) < FOUNDING_LIMIT;
  return (
    <StartFlow
      initialProvider={provider}
      box={{ id: current.id, name: current.name, status: current.status, fingerprint: current.token_fingerprint, provider: current.provider }}
      job={job && { status: job.status, steps: job.steps, error: job.error }}
      pay={{ publishableKey: stripePublishable(), founding }}
    />
  );
}
