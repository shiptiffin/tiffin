"use client";

import Link from "next/link";
import { useState } from "react";
import { checkFit, limits, supported } from "@/lib/supabase-fit";
import { startCompatibleQuickstart } from "../../visits";
import styles from "./feature-check.module.css";

export function FeatureCheck() {
  const [selected, setSelected] = useState<string[]>([]);
  const { guides, blockers, compatible } = checkFit(selected);

  function option({ label }: { label: string }) {
    return (
      <label key={label}>
        <input type="checkbox" checked={selected.includes(label)}
          onChange={event => setSelected(event.target.checked
            ? [...selected, label] : selected.filter(item => item !== label))} />
        {label}
      </label>
    );
  }

  return (
    <div className={styles.check}>
      <div>
        <fieldset>
          <legend>Included on one box</legend>
          {supported.map(option)}
        </fieldset>
        <fieldset>
          <legend>Needs a change or another service</legend>
          {limits.map(option)}
        </fieldset>
      </div>
      <div className={styles.result}>
        <div role="status" aria-atomic="true">
          {compatible ? (
            <>
              <h3>These features fit one box</h3>
              <p>Start with a test project. Each project gets its own database, but all share resources and point-in-time restores.</p>
              <Link href="/docs/quickstart" className="btn btn-primary" onNavigate={startCompatibleQuickstart}>
                Open the quickstart
              </Link>
              <p>Already have a box? <Link href="/docs/quickstart#3-ship-your-first-project" onNavigate={startCompatibleQuickstart}>Ship your first project</Link>.</p>
              <ul>
                {guides.map(item => <li key={item.href}><Link href={item.href}>{item.guide}</Link></li>)}
              </ul>
            </>
          ) : blockers.length ? (
            <>
              <h3>Keep Supabase or plan a migration</h3>
              <ul>{blockers.map(item => <li key={item.label}>{item.reason}</li>)}</ul>
              <a href="#move">Review the migration steps</a>
            </>
          ) : (
            <>
              <h3>Check your project</h3>
              <p>Choose every feature you need to see which parts you can run on ShipTiffin and what would have to change.</p>
            </>
          )}
        </div>
        <div className={styles.notes}>
          <p>Existing Supabase apps need code changes. There is no Supabase Auth user importer.</p>
          <a href="#missing">Compare missing features</a> · <Link href="/docs/limits">All limits</Link>
        </div>
      </div>
    </div>
  );
}
