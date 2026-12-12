"use client";

// One command, shown in full with a copy button. The text is in the page, so it can
// be selected by hand without JavaScript.
import { record } from "./visits";
import { useEffect, useRef, useState } from "react";

export function CopyLine({ text, label }: { text: string; label?: string }) {
  const [state, setState] = useState<"" | "ok" | "failed">("");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setState("ok");
      if (text.includes("shiptiffin.com/install.sh")) record("install_copied");
      else if (text === "tiffin try") record("try_copied");
      else if (text.startsWith("tiffin up ")) record("self_host_copied");
    } catch {
      setState("failed");
    }
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setState(""), 2000);
  }

  return (
    <div className="copy-line">
      <code>
        <span className="copy-line-prompt" aria-hidden="true">
          ${" "}
        </span>
        {text}
      </code>
      <button type="button" onClick={copy} aria-label={`Copy: ${label ?? text}`}>
        <span aria-live="polite">{state === "ok" ? "Copied" : state === "failed" ? "Select it" : "Copy"}</span>
      </button>
    </div>
  );
}
