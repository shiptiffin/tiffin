// Accept only bounded bodies, including streamed requests with no length.
// Count the wire bytes before decoding UTF-8 or parsing multipart fields.
async function bytes(req: Request, max: number): Promise<Uint8Array<ArrayBuffer> | null> {
  if (Number(req.headers.get("content-length")) > max) {
    await req.body?.cancel().catch(() => {});
    return null;
  }
  if (!req.body) return new Uint8Array();
  const reader = req.body.getReader();
  let buf = new Uint8Array(Math.min(max, 4096));
  let n = 0;
  try {
    for (;;) {
      const chunk = await reader.read();
      if (chunk.done) return buf.subarray(0, n);
      const next = n + chunk.value.byteLength;
      if (next > max) {
        await reader.cancel().catch(() => {});
        return null;
      }
      if (next > buf.length) {
        const bigger = new Uint8Array(Math.min(max, Math.max(buf.length * 2, next)));
        bigger.set(buf);
        buf = bigger;
      }
      buf.set(chunk.value, n);
      n = next;
    }
  } finally {
    reader.releaseLock();
  }
}

export async function readText(req: Request, max: number): Promise<string | null> {
  const raw = await bytes(req, max);
  return raw === null ? null : new TextDecoder().decode(raw);
}

export async function readForm(req: Request, max = 16_384): Promise<FormData | null> {
  const raw = await bytes(req, max);
  if (raw === null) return null;
  return new Response(raw, { headers: { "Content-Type": req.headers.get("content-type") ?? "" } }).formData();
}
