import { expect, test } from "bun:test";
import type { Deploy } from "@/api/modules";
import { appPulse } from "@/lib/pulse";

test("the failed production deploy links to the right build and distinguishes impact", () => {
  const failed = { id: "b3", status: "failed", createdAt: "2026-12-10T01:00:00Z", finishedAt: "2026-12-10T01:02:00Z" } as Deploy;
  const live = { id: "b2", status: "live" } as Deploy;
  const preview = { ...live, id: "pr", preview: "pr-2" };
  expect(appPulse([preview, failed])).toMatchObject({ tone: "bad", failedDeploy: "b3", since: failed.finishedAt, servingOld: false });
  expect(appPulse([preview, failed, live])).toMatchObject({ tone: "bad", failedDeploy: "b3", servingOld: true });
  expect(appPulse([preview])).toMatchObject({ tone: "quiet" });
});
