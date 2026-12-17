"use client";

import { WebVitals } from "@shiptiffin/sdk/next/vitals";
import { usePathname } from "next/navigation";
import { useEffect, useRef } from "react";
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
  | "capacity_estimated" | "compatible_quickstart_opened";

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

export function Visits() {
  const path = usePathname();
  const previous = useRef<string | null>(null);
  useEffect(() => {
    const next = navigation(previous.current, path);
    if (matchedQuickstart && previous.current === "/compare/supabase" && next === "/docs/quickstart") {
      record("compatible_quickstart_opened", next);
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
