import type { BoxRow } from "./db";
import type { hetznerClient } from "./hetzner";

type Resources = Pick<BoxRow, "name" | "id" | "hetzner_server_id" | "hetzner_volume_id" | "hetzner_firewall_id">;

/** Check the recorded resources before ending the subscription. The worker
 * repeats its own inventory check immediately before removing the address.
 * A replacement key on a partial retry must still identify this project. */
export async function verifyDeleteProject(box: Resources, call: ReturnType<typeof hetznerClient>, resume: boolean): Promise<boolean> {
  const resources = [["server", box.hetzner_server_id], ["volume", box.hetzner_volume_id], ["firewall", box.hetzner_firewall_id]] as const;
  if (!box.name || resources.some(([, id]) => !/^[1-9]\d*$/.test(String(id)))) return false;
  const checks = await Promise.all(resources.map(async ([kind, id]) => {
    const res = await call("GET", `/${kind}s/${id}`);
    if (res.status === 404 && resume) return "absent";
    const item = res.json?.[kind];
    const labels = item?.labels;
    return res.status === 200 && String(item?.id) === String(id) && labels?.["shiptiffin-box"] === box.id &&
      labels?.["tiffin-box"] === box.name && labels?.tiffin === "box" ? "matched" : "mismatch";
  }));
  if (checks.includes("mismatch") || !checks.includes("matched")) return false;
  // Same harmless permission check as setup. No key can be made from an empty body.
  const probe = await call("POST", "/ssh_keys", {});
  return probe.status === 400 || probe.status === 422;
}

/** A retry can neither add volume deletion nor undo a deletion already in progress. */
export function matchesDeleteIntent(requested: unknown, previous?: boolean): requested is boolean {
  return typeof requested === "boolean" && (previous === undefined || requested === previous);
}
