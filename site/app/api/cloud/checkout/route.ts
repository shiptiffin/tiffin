// POST /api/cloud/checkout {box: id} or {renew: id}: the Stripe Checkout session for
// a new box (clientSecret: the payment form /start shows in the page), or to
// renew one whose subscription ended (url: Stripe's own page). One session
// per box, reused until it expires.
import { track } from "@shiptiffin/sdk/analytics";
import { baseUrl } from "@/lib/early-access-box";
import { ActionError, startCheckout } from "@/lib/cloud/actions";
import { unavailableServices } from "@/lib/cloud/readiness";
import { signupOpen } from "@/lib/cloud/config";
import { actionLimit, json, problem, readJson, sameOrigin } from "@/lib/cloud/http";
import { currentAccount } from "@/lib/cloud/session";

export const dynamic = "force-dynamic";

export async function POST(request: Request) {
  if (!sameOrigin(request)) return problem(403, "Cross-site request refused.");
  if (!(await signupOpen())) return problem(503, "Sign-up opens soon.");
  const acct = await currentAccount({ fresh: true });
  if (!acct) return problem(401, "Sign in first.");
  if (!(await actionLimit(acct.id))) return problem(429, "Too many tries. Wait a few minutes.");
  const body = await readJson<{ renew?: string; box?: string }>(request);
  if (!body) return problem(400, "Bad request.");
  const renew = typeof body.renew === "string";
  const id = renew ? body.renew : body.box;
  if (typeof id !== "string" || !id || (renew && body.box !== undefined)) return problem(400, "Reload the setup page to continue with your box.");
  try {
    if (!renew && (await unavailableServices()).length) return problem(503, "New subscriptions are paused while we check setup and backup services. You haven’t been charged. Try again shortly.");
    const h = await startCheckout(acct, baseUrl(request), id, renew, request.headers.get("sec-gpc") !== "1");
    void track("checkout_started", { renew: Boolean(renew) }, { request });
    return json(renew ? { ok: true, url: h.url } : { ok: true, clientSecret: h.clientSecret, founding: h.founding });
  } catch (e) {
    if (e instanceof ActionError) return problem(e.status, e.message);
    console.error("checkout", e instanceof Error ? e.message : e);
    return problem(502, "Payment isn't available right now. Try again in a minute.");
  }
}
