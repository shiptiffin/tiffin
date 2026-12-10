import { describe, expect, test } from "bun:test";
import { ENROLL_CODE, enrollDecision, enrollHash, enrollState, newEnrollCode, publicIPv4 } from "./enroll";

const IP = "5.161.20.7";
const now = new Date("2026-12-10T12:00:00Z");
const box = (over: Record<string, unknown> = {}) =>
  ({
    name: "shop",
    status: "paid",
    provider: "own",
    plan_status: "active",
    first_paid_at: now,
    killed_at: null,
    ready_at: null,
    enroll_expires_at: new Date(now.getTime() + 60_000),
    enroll_ip: null,
    enroll_config: null,
    ...over,
  }) as Parameters<typeof enrollDecision>[0];
const status = (d: ReturnType<typeof enrollDecision>) => (typeof d === "object" ? d.status : d);

describe("a server enrolling with its code", () => {
  test("starts a paid box, or one whose last try failed", () => {
    expect(enrollDecision(box(), "start", IP, false, now)).toBe("start");
    expect(enrollDecision(box({ status: "failed", enroll_ip: IP }), "start", IP, false, now)).toBe("start");
    // Stripe is still retrying a payment of a box that paid before.
    expect(enrollDecision(box({ plan_status: "past_due" }), "start", IP, false, now)).toBe("start");
  });

  test("asking again from the same server only reads; from another it starts over", () => {
    for (const s of ["provisioning", "cert_pending"]) {
      expect(enrollDecision(box({ status: s, enroll_ip: IP }), "start", IP, true, now)).toBe("read");
      expect(enrollDecision(box({ status: s, enroll_ip: IP }), "start", "5.161.20.8", false, now)).toBe("start");
      expect(status(enrollDecision(box({ status: s, enroll_ip: IP }), "start", "5.161.20.8", true, now))).toBe(409);
    }
    expect(status(enrollDecision(box(), "start", IP, true, now))).toBe(409); // a clean-up of an earlier try is still running
  });

  test("polls only from the server that started", () => {
    for (const s of ["provisioning", "cert_pending", "failed"]) {
      expect(enrollDecision(box({ status: s, enroll_ip: IP }), "poll", IP, false, now)).toBe("read");
      expect(status(enrollDecision(box({ status: s, enroll_ip: IP }), "poll", "5.161.20.8", false, now))).toBe(403);
    }
    expect(status(enrollDecision(box(), "poll", IP, false, now))).toBe(409);
    expect(status(enrollDecision(box({ status: "failed" }), "poll", IP, false, now))).toBe(409);
  });

  test("is refused without a live code for a box of this kind", () => {
    const no = (b: ReturnType<typeof box>, ip: string | null = IP, op: unknown = "start") => status(enrollDecision(b, op, ip, false, now));
    expect(no(null)).toBe(403);
    expect(no(box({ provider: "hetzner" }))).toBe(403);
    expect(no(box({ enroll_expires_at: null }))).toBe(403);
    expect(no(box({ enroll_expires_at: now }))).toBe(403);
    expect(no(box({ name: null }))).toBe(403);
    for (const s of ["released", "deleting", "deleted"]) expect(no(box({ status: s }))).toBe(403);
    expect(no(box({ killed_at: now }))).toBe(403);
    expect(no(box({ status: "active", ready_at: now }))).toBe(409);
    expect(no(box({ status: "cert_pending", ready_at: now, enroll_ip: IP }))).toBe(409);
    expect(no(box({ plan_status: "canceled" }))).toBe(402);
    expect(no(box({ first_paid_at: null }))).toBe(402);
    expect(no(box(), IP, "finish")).toBe(400);
  });

  test("must ask from a public IPv4 address", () => {
    for (const ip of [null, "", "2a01:4f8::1", "10.0.0.5", "192.168.1.20", "172.16.3.1", "172.31.255.255", "127.0.0.1", "100.64.0.1", "169.254.169.254", "203.0.113.5", "224.0.0.1", "255.255.255.255", "0.0.0.0", "1.2.3"]) {
      expect(status(enrollDecision(box(), "start", ip, false, now))).toBe(400);
      expect(publicIPv4(ip)).toBe(false);
    }
    for (const ip of [IP, "8.8.8.8", "172.32.0.1", "100.63.255.255", "203.0.114.1", "223.255.255.254"]) expect(publicIPv4(ip)).toBe(true);
  });
});

describe("what the server is told", () => {
  const managed = { controlPlane: "https://shiptiffin.com", boxID: "box_1", licence: "tl1.x.y", publicKey: "k" };
  test("pending with the latest step, then the settings, or why it stopped", () => {
    expect(enrollState({ name: "shop", status: "provisioning", enroll_config: null }, null)).toEqual({ state: "pending", step: undefined });
    expect(enrollState({ name: "shop", status: "provisioning", enroll_config: null }, { status: "running", steps: [{ at: "", text: "Pointing shop.shiptiffin.app at 5.161.20.7" }], error: null })).toEqual({
      state: "pending",
      step: "Pointing shop.shiptiffin.app at 5.161.20.7",
    });
    expect(enrollState({ name: "shop", status: "cert_pending", enroll_config: JSON.stringify(managed) }, null)).toEqual({ state: "ready", name: "shop", domain: "shop.shiptiffin.app", managed });
    // The settings are not there yet, or unreadable: keep waiting rather than install without them.
    expect(enrollState({ name: "shop", status: "cert_pending", enroll_config: null }, null).state).toBe("pending");
    expect(enrollState({ name: "shop", status: "cert_pending", enroll_config: "{" }, null).state).toBe("pending");
    expect(enrollState({ name: "shop", status: "failed", enroll_config: null }, { status: "failed", steps: [{ at: "", text: "Stopped: set the DNS records: timeout" }], error: null })).toEqual({
      state: "failed",
      error: "set the DNS records: timeout",
    });
  });
});

test("a code is random, well formed, and stored only as its hash", () => {
  const a = newEnrollCode();
  expect(ENROLL_CODE.test(a)).toBe(true);
  expect(newEnrollCode()).not.toBe(a);
  expect(enrollHash(a)).toMatch(/^[a-f0-9]{64}$/);
  expect(enrollHash(a)).not.toContain(a.slice(4));
  for (const bad of ["", "tfe_", "tfe_" + "g".repeat(40), a + "0", a.toUpperCase(), "tfl_" + a.slice(4)]) expect(ENROLL_CODE.test(bad)).toBe(false);
});
