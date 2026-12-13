// Backstop the operations worker with the same task lease.
import { verifyRequest } from "@shiptiffin/sdk/verify";
import { runTask } from "@/lib/cloud/schedule";

export const dynamic = "force-dynamic";

export async function POST(request: Request) {
  const secret = process.env.TIFFIN_QUEUE_SIGNING_SECRET;
  if (!secret || !(await verifyRequest(request, secret))) return new Response("unsigned", { status: 401 });
  const result = await runTask("monitor");
  return Response.json(result, { status: result.failed ? 500 : 200 });
}
