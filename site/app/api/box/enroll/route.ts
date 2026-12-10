// POST /api/box/enroll {code, op: "start" | "poll"}: a customer's own server
// asks to become their managed box, with the one-time code from /start
// (lib/cloud/enroll.ts). It asks from its own public IPv4 address: that is
// the address its shiptiffin.app name is pointed at. The answer is JSON
// whatever the status: {state: pending | ready | failed | refused, ...}.
import { clientIP } from "@shiptiffin/sdk/analytics";
import { tablesReady } from "@/lib/cloud/db";
import { enrollAsk } from "@/lib/cloud/enroll";
import { rateLimiter } from "@/lib/early-access-box";

export const dynamic = "force-dynamic";

// Per address: a run asks to start once, then every two seconds for a few minutes.
const limit = rateLimiter(400, 10 * 60_000);

const answer = (body: unknown, status = 200) => Response.json(body, { status, headers: { "Cache-Control": "no-store" } });

export async function POST(request: Request) {
  if (!(await tablesReady())) return answer({ state: "refused", error: "Not ready. Try again in a minute." }, 503);
  // The address the server's request came from (the last X-Forwarded-For entry is our edge's own).
  const ip = clientIP(request);
  if (!limit(ip ?? "unknown")) return answer({ state: "refused", error: "Too many requests. Wait a few minutes." }, 429);
  const text = await request.text();
  let body: Record<string, unknown> = {};
  try {
    if (text.length <= 1024) body = JSON.parse(text || "{}");
  } catch {}
  try {
    const out = await enrollAsk(body.code, body.op, ip);
    if ("status" in out) return answer({ state: "refused", error: out.why }, out.status);
    return answer(out);
  } catch (e) {
    console.error("enroll", e instanceof Error ? e.message : e);
    return answer({ state: "refused", error: "That didn't work. Try again in a minute." }, 500);
  }
}
