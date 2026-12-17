"use client";

import { WebVitals } from "@shiptiffin/sdk/next/vitals";
import { usePathname } from "next/navigation";
import { useEffect, useRef } from "react";
import { SIZING_GUIDE } from "@/lib/guides";
import { navigation, visitPath } from "@/lib/visit";

let ready: Promise<string | null> | undefined;
function endpoint() {
  return ready ??= fetch("/api/analytics", { credentials: "omit", referrerPolicy: "no-referrer" })
    .then((r) => r.json()).then((c: { endpoint: string | null }) => c.endpoint).catch(() => null);
}
function optedOut() {
  return navigator.webdriver || (navigator as Navigator & { globalPrivacyControl?: boolean }).globalPrivacyControl;
}
type VisitEvent =
  | "pageview" | "install_copied" | "try_copied" | "self_host_copied"
  | "demo_played" | "demo_finished" | "managed_clicked" | "own_chosen" | "hetzner_chosen"
  | "capacity_estimated" | "compatible_quickstart_opened" | "vps_quickstart_opened"
  | "vps_first_live_checked" | "supabase_first_live_checked";

export function record(name: VisitEvent, path = visitPath(location.pathname)) {
  if (!path || optedOut()) return;
  const body = JSON.stringify({ n: name, u: location.origin + path });
  void endpoint().then((url) => {
    if (!url || optedOut()) return;
    return fetch(url, { method: "POST", body, credentials: "omit", keepalive: true, referrerPolicy: "no-referrer" });
  }).catch(() => {});
}

// Count a matched link only after the destination mounts. No selections,
// URL parameters or persistent visitor identifiers are needed.
let matchedQuickstart = false;
export function startCompatibleQuickstart() {
  matchedQuickstart = true;
}

// First matched quickstart per tab. Never store CLI output or send times.
const journey = "tiffin:quickstart";
function openQuickstart(source: "vps" | "supabase") {
  if (optedOut()) return;
  record(source === "vps" ? "vps_quickstart_opened" : "compatible_quickstart_opened", "/docs/quickstart");
  try {
    if (!sessionStorage.getItem(journey)) sessionStorage.setItem(journey, source + ":" + Date.now());
  } catch { /* Storage is optional. */ }
}

export function recordLiveCheck(created: number) {
  if (optedOut()) return;
  try {
    const [source, opened] = (sessionStorage.getItem(journey) ?? "").split(":");
    if ((source !== "vps" && source !== "supabase") || !(created >= Number(opened))) return;
    sessionStorage.setItem(journey, "done");
    record(source === "vps" ? "vps_first_live_checked" : "supabase_first_live_checked", "/docs/quickstart");
  } catch { /* No attribution without session storage. */ }
}

export function Visits() {
  const path = usePathname();
  const previous = useRef<string | null>(null);
  useEffect(() => {
    const next = navigation(previous.current, path);
    if (matchedQuickstart && next === "/docs/quickstart") {
      if (previous.current === "/compare/supabase") openQuickstart("supabase");
      if (previous.current === `/guides/${SIZING_GUIDE.slug}`) openQuickstart("vps");
    }
    matchedQuickstart = false;
    previous.current = path;
    if (next) record("pageview", next);
  }, [path]);
  useEffect(() => {
    if (optedOut()) return;
    void endpoint();
    const click = (e: MouseEvent) => {
      const a = e.target instanceof Element ? e.target.closest("a") : null;
      if (!a || a.origin !== location.origin || a.pathname !== "/start") return;
      const provider = new URL(a.href).searchParams.get("provider");
      record(provider === "own" ? "own_chosen" : provider === "hetzner" ? "hetzner_chosen" : "managed_clicked");
    };
    const played = new WeakSet<HTMLVideoElement>();
    const video = (e: Event) => {
      const v = e.target;
      if (!(v instanceof HTMLVideoElement) || !v.closest("#deploy-demo")) return;
      if (e.type === "ended") record("demo_finished");
      else if (!played.has(v)) { played.add(v); record("demo_played"); }
    };
    document.addEventListener("click", click, true);
    document.addEventListener("playing", video, true);
    document.addEventListener("ended", video, true);
    return () => {
      document.removeEventListener("click", click, true);
      document.removeEventListener("playing", video, true);
      document.removeEventListener("ended", video, true);
    };
  }, []);
  return <WebVitals />;
}
