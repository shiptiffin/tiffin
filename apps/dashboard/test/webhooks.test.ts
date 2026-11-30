import { describe, expect, test } from "bun:test";
import type { HookEvent, HookSource } from "@/api/modules";
import {
  belongsTo,
  bodyText,
  countsLine,
  HOOK_STATUS,
  HOOK_STATUSES,
  keyLine,
  newestFirst,
  projectHooks,
  reconTrouble,
  SECRET_HINT,
  takerLine,
  unroutedTotal,
} from "@/lib/hooks";

const own: HookSource = {
  name: "shop.stripe",
  kind: "project",
  verify: "stripe",
  url: "https://box.example/_tiffin/hooks/shop.stripe",
  project: "shop",
  hook: "stripe",
  app: "web",
  path: "/api/stripe",
  secretSet: false,
  counts: { delivered: 3, unrouted: 0 },
} as HookSource;

const shared: HookSource = {
  name: "payments",
  kind: "shared",
  verify: "stripe",
  url: "https://box.example/_tiffin/hooks/payments",
  secretSet: true,
  key: "rk_live_…4321",
  keyMode: "live",
  takers: [
    { project: "shop", hook: "stripe", match: "shop", path: "/api/stripe" },
    { project: "notes", hook: "stripe", match: "notes" },
  ],
  counts: { unrouted: 2, delivered: 9 },
  reconciler: { state: "error", message: "Stripe refused the key", inserted: 0 },
} as HookSource;

const ev = (id: string, receivedAt: string, project?: string): HookEvent =>
  ({ id, receivedAt, project, source: "payments", status: "delivered", eventId: "evt_" + id, origin: "push", attempts: 1, updatedAt: receivedAt, provider: "stripe" }) as HookEvent;

describe("projectHooks", () => {
  test("a project sees its own sources and the shared ones that take its events, nothing else", () => {
    const got = projectHooks([own, shared], "shop");
    expect(got.map((h) => h.source.name)).toEqual(["shop.stripe", "payments"]);
    expect(got[0].own).toBe(true);
    expect(got[1].own).toBe(false);
    expect(got[1].taker?.match).toBe("shop");
    expect(projectHooks([own, shared], "notes").map((h) => h.source.name)).toEqual(["payments"]);
    expect(projectHooks([own, shared], "elsewhere")).toEqual([]);
  });

  test("another project's own source stays off this page", () => {
    expect(projectHooks([own], "notes")).toEqual([]);
  });
});

describe("belongsTo", () => {
  test("a project's own source shows all its events; a shared one only those routed here", () => {
    const [mine, theirs] = projectHooks([own, shared], "shop");
    expect(belongsTo(mine, ev("hook_1", "2026-11-29T10:00:00Z"), "shop")).toBe(true);
    expect(belongsTo(theirs, ev("hook_2", "2026-11-29T10:00:00Z", "notes"), "shop")).toBe(false);
    expect(belongsTo(theirs, ev("hook_3", "2026-11-29T10:00:00Z", "shop"), "shop")).toBe(true);
  });
});

describe("newestFirst", () => {
  test("orders events newest first without mutating the input", () => {
    const input = [ev("hook_1", "2026-11-27T00:00:00Z"), ev("hook_3", "2026-11-29T00:00:00Z"), ev("hook_2", "2026-11-28T00:00:00Z")];
    expect(newestFirst(input).map((e) => e.id)).toEqual(["hook_3", "hook_2", "hook_1"]);
    expect(input[0].id).toBe("hook_1");
  });
});

describe("statuses", () => {
  test("every status an event can have has a word, a tone and a sentence for its mark", () => {
    expect([...HOOK_STATUSES].sort()).toEqual(["delivered", "failed", "pending", "queued", "routed", "unrouted"]);
    for (const st of HOOK_STATUSES) {
      expect(HOOK_STATUS[st].word.length).toBeGreaterThan(0);
      expect(HOOK_STATUS[st].about.length).toBeGreaterThan(0);
    }
    expect(HOOK_STATUS.unrouted.tone).toBe("warn");
    expect(HOOK_STATUS.failed.tone).toBe("bad");
  });
});

describe("the box page's counts and troubles", () => {
  test("unrouted events add up across every source", () => {
    expect(unroutedTotal([own, shared])).toBe(2);
    expect(unroutedTotal([])).toBe(0);
  });

  test("a reconciler that errored is a danger, one that can't list events is a warning, and a healthy one is quiet", () => {
    expect(reconTrouble(shared)).toEqual({ tone: "danger", message: "Stripe refused the key" });
    expect(reconTrouble({ ...shared, reconciler: { state: "unavailable", inserted: 0 } } as HookSource)?.tone).toBe("warn");
    expect(reconTrouble({ ...shared, reconciler: { state: "ok", inserted: 0 } } as HookSource)).toBeNull();
    expect(reconTrouble(own)).toBeNull();
  });

  test("counts read in the page's status order and say so when there are none", () => {
    expect(countsLine({ delivered: 9, unrouted: 2, failed: 0 })).toBe("9 delivered · 2 unrouted");
    expect(countsLine({})).toBe("No events in the last 30 days");
    expect(countsLine(undefined)).toBe("No events in the last 30 days");
  });

  test("a taker reads as its project, its routing key and where its app gets the events", () => {
    expect(takerLine({ project: "shop", hook: "stripe", match: "shop", path: "/api/stripe" })).toBe("shop · takes its own events · /api/stripe");
    expect(takerLine({ project: "notes", hook: "stripe", match: "notes-app" })).toBe("notes · takes “notes-app” · no app path");
  });

  test("a Stripe key shows its last characters and mode, or that there is none yet", () => {
    expect(keyLine(shared)).toBe("Key rk_live_…4321 · live");
    expect(keyLine({ ...shared, key: undefined } as HookSource)).toBe("No key yet");
  });
});

describe("what the pages show from the sender", () => {
  test("an event body is shown as JSON text, never interpreted as markup", () => {
    const body = { note: "<img src=x onerror=alert(1)>" };
    const text = bodyText(body);
    expect(text).toContain("<img src=x onerror=alert(1)>");
    expect(text.startsWith("{")).toBe(true);
    expect(bodyText("<script>x</script>")).toBe("<script>x</script>");
    expect(bodyText(undefined)).toBe("");
  });

  test("each verifier names where its secret comes from", () => {
    for (const v of ["stripe", "standard", "github", "hmac"]) expect(SECRET_HINT[v]).toBeTruthy();
  });
});
