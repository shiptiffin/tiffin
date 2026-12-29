// An email as people get it, in a frame that can do nothing: no scripts, no
// forms, no links to press by mistake (one of them unsubscribes somebody).
import { useEffect, useMemo, useRef, useState } from "react";
import { cn } from "@/lib/cn";

/** The email's own dark look follows our switch, not this computer's. */
function doc(html: string, dark: boolean): string {
  return html
    .replace(/@media\s*\(\s*prefers-color-scheme\s*:\s*dark\s*\)/gi, dark ? "@media all" : "@media not all")
    .replace(/<meta name="(supported-)?color-schemes?"[^>]*>/gi, "")
    .replace(/:root\s*\{\s*color-scheme:[^}]*\}/i, `:root{color-scheme:${dark ? "dark" : "light"}}`)
    // The box serves project icons itself; everything else outside is not loaded here.
    .replace(/(src=["'])https?:\/\/[^"'/]+(\/v1\/icons\/)/gi, "$1$2");
}

/** Pictures the frame can't load: the dashboard fetches nothing from outside. */
export const farPictures = (html: string) => /<img[^>]+src=["']https?:\/\/(?![^"'/]+\/v1\/icons\/)/i.test(html);

export function Letter({ html, dark = false, title, className }: { html: string; dark?: boolean; title: string; className?: string }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(420);
  const src = useMemo(() => doc(html, dark), [html, dark]);
  const settle = () => {
    const d = frame.current?.contentDocument;
    if (!d?.body) return;
    for (const a of d.querySelectorAll<HTMLElement>("a, button, input, select, textarea")) {
      a.tabIndex = -1;
      a.style.pointerEvents = "none";
    }
    setHeight(Math.max(160, Math.ceil(d.body.getBoundingClientRect().height)));
  };
  // A narrower frame is a taller email.
  useEffect(() => {
    const el = frame.current;
    if (!el) return;
    let width = 0;
    const ro = new ResizeObserver(() => {
      if (el.clientWidth === width) return;
      width = el.clientWidth;
      settle();
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return (
    // allow-same-origin only lets this page measure it; without allow-scripts nothing in it runs.
    <iframe ref={frame} title={title} sandbox="allow-same-origin" srcDoc={src} onLoad={settle} style={{ height }} className={cn("block w-full", dark ? "bg-[#1b1b19]" : "bg-white", className)} />
  );
}

/** The top of an email, small: a picture to know it by. */
export function LetterThumb({ html, className }: { html?: string; className?: string }) {
  const src = useMemo(() => (html ? doc(html, false) : undefined), [html]);
  return (
    <span aria-hidden className={cn("relative block overflow-hidden rounded-[8px] border border-rule-2 bg-white shadow-[0_1px_2px_oklch(0.235_0.014_60/0.06)]", className)}>
      {src && <iframe title="" tabIndex={-1} loading="lazy" sandbox="" srcDoc={src} className="pointer-events-none absolute top-0 left-0 h-[250%] w-[250%] origin-top-left scale-40 bg-white" />}
      <span className="absolute inset-x-0 bottom-0 h-10 bg-linear-to-t from-white to-transparent" />
    </span>
  );
}
