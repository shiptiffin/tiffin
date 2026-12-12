import { collector } from "@/lib/visit";

// The box supplies the public script address at runtime. Keep marketing
// pages static, and never serialize the server collector or its key.
export function GET() {
  return Response.json({ endpoint: collector(process.env.TIFFIN_ANALYTICS_SCRIPT) }, {
    headers: { "Cache-Control": "private, max-age=300" },
  });
}
