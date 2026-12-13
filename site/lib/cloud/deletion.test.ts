import { expect, test } from "bun:test";
import postgres from "postgres";
import { lockIdleBox } from "./actions";
import { matchesDeleteIntent, verifyDeleteProject } from "./deletion";

const box = { id: "box_1", name: "demo", hetzner_server_id: "10", hetzner_volume_id: "20", hetzner_firewall_id: "30" };
const mock = (ids: string[], owner = box.id, permission = 422) => async (method: string, path: string) => {
  if (method === "POST") return { status: permission, json: {} };
  const [, kind, id] = path.split("/");
  return ids.includes(id!) ? { status: 200, json: { [kind!.slice(0,-1)]: { id, labels: { "shiptiffin-box": owner, "tiffin-box": "demo", tiffin: "box" } } } } : { status: 404, json: {} };
};

test("Deletion needs the right project, labels and write scope before cancellation", async () => {
  const ids = ["10","20","30"];
  expect(await verifyDeleteProject(box, mock(ids), false)).toBe(true);
  expect(await verifyDeleteProject(box, mock([], "other"), true)).toBe(false);
  expect(await verifyDeleteProject(box, mock(ids, "other"), false)).toBe(false);
  expect(await verifyDeleteProject(box, mock(ids, box.id, 403), false)).toBe(false);
  expect(await verifyDeleteProject(box, mock(["20"]), false)).toBe(false);
  expect(await verifyDeleteProject(box, mock(["20"]), true)).toBe(true);
});

test("Deletion requires a deliberate boolean and retries preserve the original choice", () => {
  expect(matchesDeleteIntent("false")).toBe(false);
  expect(matchesDeleteIntent(undefined)).toBe(false);
  expect(matchesDeleteIntent(false)).toBe(true);
  expect(matchesDeleteIntent(true, false)).toBe(false);
  expect(matchesDeleteIntent(false, true)).toBe(false);
  expect(matchesDeleteIntent(true, true)).toBe(true);
});

test.skipIf(!process.env.TIFFIN_QUOTA_TEST_DB)("account changes recheck the owner, installation, subscription and queue before acting", async () => {
  const db = postgres(process.env.TIFFIN_QUOTA_TEST_DB!, { prepare: false, onnotice() {} });
  const current = { id: "test", name: "demo", status: "active", generation: 3, stripe_subscription_id: "sub_new",
    plan_status: "active", dns_state: "live", provider: "own", server_type: null, ssh_open: false } as const;
  try {
    await db.begin(async (tx) => {
      await tx`create temp table cloud_boxes(id text, user_id text, name text, status text, generation bigint, stripe_subscription_id text,
        plan_status text, dns_state text, provider text, server_type text, ssh_open boolean) on commit drop`;
      await tx`create temp table cloud_jobs(box_id text, status text) on commit drop`;
      await tx`insert into cloud_boxes values ('test','owner','demo','active',3,'sub_new','active','live','own',null,false)`;
      await lockIdleBox(tx, "owner", current);
      await expect(lockIdleBox(tx, "other", current)).rejects.toMatchObject({ status: 409 });
      for (const change of [{ generation: 2 }, { stripe_subscription_id: "sub_old" }, { status: "deleting" } as const]) {
        await expect(lockIdleBox(tx, "owner", { ...current, ...change })).rejects.toMatchObject({ status: 409 });
      }
      await tx`insert into cloud_jobs values ('test','queued')`;
      await expect(lockIdleBox(tx, "owner", current)).rejects.toMatchObject({ status: 409 });
    });
  } finally {
    await db.end();
  }
});
