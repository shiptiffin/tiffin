// POST /api/box/acme: a managed box asks for a DNS-01 answer to be published
// under its shiptiffin.app name, or removed, so it gets one wildcard
// certificate instead of one per app (internal/mod/managed/challenge.go).
// Authorization: Bearer <licence>, as a check-in. Body: { boxID, op: "set" |
// "remove", value }. The answer: { state: pending | live | failed | removed }.
import { readText } from "@/lib/cloud/body";
import { clientIP } from "@shiptiffin/sdk/analytics";
import { challenge, challengesReady } from "@/lib/cloud/acme";
import { tablesReady } from "@/lib/cloud/db";
import { licencePublicFrom, verifyLicence } from "@/lib/cloud/licence";

export const dynamic = "force-dynamic";

export async function POST(request: Request) {
  const pub = licencePublicFrom(process.env.CLOUD_LICENCE_PUBLIC);
  if (!pub || !(await tablesReady()) || !(await challengesReady())) return new Response("not ready", { status: 503 });
  const token = request.headers.get("authorization")?.replace(/^Bearer\s+/i, "") ?? "";
  const l = verifyLicence(pub, token);
  if (!l) return new Response("bad licence", { status: 401 });
  const text = await readText(request, 1024);
  if (text === null) return new Response("too big", { status: 413 });
  let body: Record<string, unknown> = {};
  try {
    body = JSON.parse(text || "{}");
  } catch {}
  if (typeof body.boxID === "string" && body.boxID !== l.box) return new Response("licence and box differ", { status: 400 });
  // The address the box's edge saw (the last X-Forwarded-For entry is the edge's own).
  const out = await challenge(l, clientIP(request), body.op, body.value);
  if ("status" in out) return new Response(out.why, { status: out.status, headers: { "Cache-Control": "no-store" } });
  return Response.json(out, { headers: { "Cache-Control": "no-store" } });
}
