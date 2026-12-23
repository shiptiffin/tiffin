// Sign-ins that fail without an error page of ours to see: the provider or a
// check says no, and Better Auth sends the visitor back to the app with
// ?error=<code> on the URL. To every log that is a normal 302, so the engine
// says so itself: one line per failure with the project, the provider, the
// code and the cause, which the box turns into an issue of the project
// (internal/mod/observe/signin.go).
import { symmetricDecrypt } from "better-auth/crypto";
import { isSocial } from "./config";
import { currentFacts } from "./context";
import { PROVIDER_NAMES, purposeKey } from "./social";

/** The visitor's own choice, or a request that never was a sign-in (a scanner on the callback URL). */
const FINE = new Set([
  "access_denied", "user_denied", "user_cancelled_login", "user_cancelled_authorize", "user_cancelled_authorization", "consent_required", "login_required",
  "interaction_required", "banned", "banned_user", "state_not_found", "missing_profile", "invalid_callback_request",
]);

/** Failures one visitor can cause (an old link, a second click): kept as warnings, whose count tells. */
const ONE_VISITOR: Record<string, string> = {
  state_mismatch: "it came back to a browser that hadn't started it, or a second time",
  please_restart_the_process: "it took too long or was started twice",
  payload_expired: "it took too long to come back",
  account_not_linked: "the email already has an account that this provider can't join",
  unable_to_link_account: "the email already has an account that this provider can't join",
  account_already_linked_to_different_user: "the provider's account belongs to another user",
  email_not_verified: "the provider hasn't verified the email address",
  signup_disabled: "the app takes no new accounts",
  invalid_token: "the link was used before or is wrong",
  expired_token: "the link had expired",
  token_expired: "the link had expired",
  attempts_exceeded: "the link was used before",
};

const OURS: Record<string, string> = {
  invalid_code: "the provider refused the keys or the redirect address",
  unable_to_get_user_info: "the provider didn't say who signed in",
  email_not_found: "the provider gave no email address",
  oauth_provider_not_found: "the provider isn't set up",
};

/** Error text without addresses or anything that could be a key, a code or a token. */
export function scrub(s: string): string {
  return s
    .replace(/[^\s<>@"',;:()]+(@[^\s<>"',;:()]+)/g, "…$1")
    .replace(/[A-Za-z0-9_\-+/=%]{32,}/g, "…")
    .slice(0, 500);
}

/** What Better Auth logs next to a message (an Error, an object), as one short text. */
export function describe(arg: unknown, deep = true): string {
  if (arg === undefined || arg === null) return "";
  if (typeof arg !== "object") return String(arg);
  const o = arg as Record<string, unknown>;
  const parts: string[] = [];
  if (arg instanceof Error) parts.push(`${arg.name}: ${arg.message}`);
  for (const k of ["status", "statusText", "code", "error", "error_description", "message", "expected", "received", "providerId"]) {
    const v = o[k];
    if (typeof v === "string" || typeof v === "number") {
      if (v !== "" && !(arg instanceof Error && k === "message")) parts.push(`${k}=${v}`);
    } else if (v && typeof v === "object" && deep) parts.push(describe(v, false));
  }
  if (o.cause && deep) parts.push(`cause: ${describe(o.cause, false)}`);
  return parts.filter(Boolean).join(" ");
}

/** Better Auth's logger: a JSON line with the cause, remembered for the request's failure report. */
export function engineLog(project: string) {
  return (level: string, message: string, ...args: unknown[]) => {
    const detail = scrub(args.map((a) => describe(a)).filter(Boolean).join(" "));
    const said = currentFacts().said;
    if (said && said.length < 5) said.push(detail ? `${message}: ${detail}` : message);
    console.log(JSON.stringify({ level, msg: message, ...(detail ? { detail } : {}), project, source: "better-auth" }));
  };
}

const CALLBACK = /^\/api\/auth\/(?:callback|link-social\/callback|oauth2\/callback)\/([a-z]+)/;
const LINK = /^\/api\/auth\/(magic-link\/verify|verify-email|reset-password\/)/;
/** Refusals of the app's own sign-in form: nothing the visitor typed is wrong. */
const REFUSED = /ORIGIN|CALLBACK_?URL|REDIRECT_?URL|CAPTCHA|ALTCHA|CROSS_SITE/;

function ownPage(req: Request): boolean {
  try {
    return new URL(req.headers.get("origin") ?? "").host === req.headers.get("host");
  } catch {
    return false;
  }
}

export type Failure = { level: "error" | "warn"; msg: string; group: string; code: string; detail: string };

/** The failed sign-in in a response, if it is one worth a look. */
export async function failureOf(req: Request, url: URL, res: Response, said: string[]): Promise<Failure | null> {
  const detail = said.join("\n");
  const id = CALLBACK.exec(url.pathname)?.[1] ?? "";
  const how = isSocial(id) ? `Sign-in with ${PROVIDER_NAMES[id]}` : LINK.test(url.pathname) ? "A link from an email" : "";
  const location = res.status >= 300 && res.status < 400 ? res.headers.get("location") : null;
  if (location && how) {
    let raw: string | null = null;
    try {
      raw = new URL(location, "http://app.invalid").searchParams.get("error");
    } catch {
      return null;
    }
    if (!raw) return null;
    const code = raw.replace(/[^A-Za-z0-9_]/g, "").toLowerCase().slice(0, 60) || "unknown";
    if (FINE.has(code)) return null;
    // A code used twice (a reloaded page) and wrong keys are both
    // "invalid_code"; the provider's answer tells them apart.
    if (code === "invalid_code" && /invalid_grant|bad_verification_code/.test(detail)) {
      return { level: "warn", msg: `${how} failed: the provider's code was used before or had expired`, group: `${id}:code_spent`, code, detail };
    }
    const visitor = ONE_VISITOR[code];
    return { level: visitor ? "warn" : "error", msg: `${how} failed: ${visitor ?? OURS[code] ?? code}`, group: `${id || "link"}:${code}`, code, detail };
  }
  if (res.status >= 500 && detail) {
    return { level: "error", msg: `${req.method} ${url.pathname.split("/").slice(0, 5).join("/")} failed in the sign-in engine`, group: `engine:${said[0]!.split(":")[0]}`, code: String(res.status), detail };
  }
  // Only from a page of the app itself: anyone can post from elsewhere.
  if (req.method === "POST" && ownPage(req) && (res.status === 400 || res.status === 403) && /^\/api\/auth\/sign-(in|up)\//.test(url.pathname)) {
    const code = String(((await res.clone().json().catch(() => null)) as { code?: unknown } | null)?.code ?? "");
    if (REFUSED.test(code)) return { level: "warn", msg: `The sign-in form was refused: ${code}`, group: `form:${code}`, code, detail };
  }
  return null;
}

export function reportFailure(project: string, f: Failure, host?: string): void {
  console.error(JSON.stringify({ level: f.level, msg: f.msg, project, problem: f.group, code: f.code, detail: scrub(f.detail), host }));
}

/** The app host a box-wide sign-in started on, from the state its instance packed. */
export async function startedOn(secret: string, state: string | null): Promise<string | null> {
  if (!state) return null;
  try {
    const pack = JSON.parse(await symmetricDecrypt({ key: purposeKey(secret, "oauth-proxy-package"), data: state })) as { stateCookie?: string };
    const data = JSON.parse(await symmetricDecrypt({ key: purposeKey(secret, "oauth-proxy-state"), data: pack.stateCookie ?? "" })) as { callbackURL?: string };
    return new URL(data.callbackURL ?? "").hostname.toLowerCase();
  } catch {
    return null; // not a sign-in of this box
  }
}
