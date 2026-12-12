// Small helpers for the control plane's route handlers.
import { quota } from "./quota";
import { readText } from "./body";

export const json = (body: unknown, status = 200) =>
  Response.json(body, { status, headers: { "Cache-Control": "no-store" } });

export const problem = (status: number, message: string, extra?: Record<string, unknown>) => json({ ok: false, message, ...extra }, status);

/** Same-origin check for browser POSTs (cookies ride along on cross-site forms). */
export function sameOrigin(req: Request): boolean {
  const origin = req.headers.get("origin");
  if (!origin) return req.headers.get("sec-fetch-site") !== "cross-site";
  try {
    return new URL(origin).host === (req.headers.get("x-forwarded-host") ?? req.headers.get("host") ?? new URL(req.url).host);
  } catch {
    return false;
  }
}

export const checkLimit = quota("check", 20, 10 * 60_000); // Hetzner key checks per account
export const actionLimit = quota("action", 60, 10 * 60_000);
export const abuseLimit = quota("abuse", 5, 60 * 60_000);

export async function readJson<T>(req: Request, max = 16_384): Promise<T | null> {
  const text = await readText(req, max);
  if (text === null) return null;
  try {
    return JSON.parse(text) as T;
  } catch {
    return null;
  }
}
