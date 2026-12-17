"use client";

import { useState } from "react";
import { liveCheck } from "@/lib/live-check";
import { recordLiveCheck } from "../visits";

const command = `tiffin apps status hello web --json | jq -r '.production.live | [.status, .createdAt, .liveAt] | join(" ")'`;

export function LiveCheck() {
  const [message, setMessage] = useState("");
  const [copied, setCopied] = useState(false);
  return (
    <section className="doc-body live-check" aria-label="Deployment check">
      <h3>Check your first deployment</h3>
      <p>
        After deploying, check the live production status and how long the deployment took. Run this read-only command
        with <code>jq</code> installed. Replace <code>hello</code> and <code>web</code> with your project and app names.
      </p>
      <p><code>{command}</code></p>
      <button type="button" className="btn btn-quiet" onClick={async () => {
        try {
          await navigator.clipboard.writeText(command);
          setCopied(true);
        } catch { setMessage("Select and copy the command above."); }
      }}>{copied ? "Copied" : "Copy command"}</button>
      <p>
        Paste only the filtered line with the status and two timestamps. Keep keys and full JSON out
        of this field. The line stays in this browser.
      </p>
      <form onSubmit={event => {
        event.preventDefault();
        const field = event.currentTarget.querySelector("input")!;
        const result = liveCheck(field.value);
        field.value = "";
        if (!result) {
          setMessage("No valid live status found. Check the production deploy in your dashboard, then rerun the command.");
          return;
        }
        setMessage(`Production is live according to this status. From creation to live in ${result.seconds} s. Open your app and test a request.`);
        recordLiveCheck(result.created);
      }}>
        <label>
          Production status line
          <input required maxLength={100} autoComplete="off" spellCheck={false} onChange={() => setMessage("")} />
        </label>
        <button type="submit" className="btn btn-primary">Check status</button>
      </form>
      <p role="status">{message}</p>
    </section>
  );
}
