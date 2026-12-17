"use client";

import Link from "next/link";
import { useState } from "react";
import { estimate, fields, keys, type Workload } from "@/lib/capacity";
import { record, startCompatibleQuickstart } from "../../visits";
import styles from "./estimate.module.css";

const sample = Object.fromEntries(keys.map(key => [key, fields[key].initial])) as Workload;
const format = new Intl.NumberFormat("en-US", { maximumFractionDigits: 3 });
const gb = (mb: number) => format.format(mb / 1000) + " GB";

export function Estimate() {
  const [workload, setWorkload] = useState<Workload | null>(sample);
  const result = workload && estimate(workload);
  return (
    <form
      className={styles.panel}
      aria-label="Memory estimate"
      onChange={() => setWorkload(null)}
      onReset={() => setWorkload(sample)}
      onSubmit={event => {
        event.preventDefault();
        const form = event.currentTarget;
        const input = Object.fromEntries(keys.map(key => [
          key, (form.elements.namedItem(key) as HTMLInputElement).valueAsNumber,
        ])) as Workload;
        const next = estimate(input);
        setWorkload(next ? input : null);
        if (next) record("capacity_estimated");
      }}
    >
      <div className={styles.fields}>
        {keys.map(key => {
          const { label, min, max, initial } = fields[key];
          return (
            <label key={key}>
              {label}
              <input type="number" id={key} inputMode="numeric" min={min} max={max} required defaultValue={initial} />
            </label>
          );
        })}
      </div>
      <div className={styles.actions}>
        <button type="submit" className="btn btn-primary">Estimate headroom</button>
        <button type="reset" className="btn btn-quiet" aria-label="Reset example">Reset</button>
      </div>
      <div role="status" aria-atomic="true" className={styles.result}>
        {result && workload ? (
          <>
            <Breakdown result={result} workload={workload} />
            {workload !== sample && result.headroom >= 0 && (
              <p>
                This fits your RAM budget. Check CPU and disk under load too.{" "}
                <Link href="/docs/quickstart" onNavigate={startCompatibleQuickstart}>
                  Open the deployment quickstart
                </Link>
              </p>
            )}
          </>
        ) : "Estimate again to see how much RAM is left."}
      </div>
    </form>
  );
}

function Breakdown({ result, workload }: {
  result: NonNullable<ReturnType<typeof estimate>>;
  workload: Workload;
}) {
  const { total, current, processes, build, used, reserved, free, headroom } = result;
  const parts = [
    ["Current", current, "var(--ink-2)"],
    ["Processes", processes, "var(--enamel-teal)"],
    ["Build", build, "var(--enamel-plum)"],
    ["Reserve", reserved, "var(--brass)"],
  ] as const;
  return (
    <>
      <div className={styles.amount} data-short={headroom < 0}>
        {headroom < 0 ? `${gb(-headroom)} short of your target`
          : headroom === 0 ? "Exactly at your reserve"
          : `${gb(headroom)} of headroom after reserve`}
      </div>
      <div className={styles.bar} aria-hidden="true">
        {parts.map(([label, mb, color]) => (
          <span key={label} style={{ width: mb / total * 100 + "%", background: color }} />
        ))}
      </div>
      <div className={styles.legend}>
        {parts.map(([label, mb, color]) => (
          <span key={label}><i style={{ background: color }} />{label} {gb(mb)}</span>
        ))}
      </div>
      <p>
        {workload.count === 0 ? "No extra processes" :
          `${format.format(workload.count)} × ${format.format(workload.size)} MB`} plus the build
        adds {gb(processes + build)} to {gb(current)} already in use. That brings the peak to{" "}
        <strong>{gb(used)} of {gb(total)}</strong>.{" "}
        {free < 0 ? `That exceeds physical RAM by ${gb(-free)} before the reserve.` :
          `${gb(free)} stays free, with ${gb(reserved)} needed for your reserve.`}
        {headroom < 0 && " Try fewer processes, stagger builds or test a larger server."}
      </p>
    </>
  );
}
