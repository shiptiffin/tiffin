"use client";

// The two monthly bills for the same setup, side by side: the separate
// services (lean or typical, the reader picks) against one ShipTiffin box.
// The separate vendors' prices were read on 2026-10-08. Regional server
// estimates share their source with the pricing page.

import { useId, useState, type CSSProperties, type ReactNode } from "react";
import { money, monthlyCents } from "@/lib/cloud/money";
import { regionalEstimate, regions, wholeDollars, type Region } from "@/lib/regional-pricing";
import "./regional-pricing.css";
import { LINES, OPEN_ENDED, total, type Mode } from "./compare-data";

const usd = (n: number) => `$${n.toLocaleString("en-US")}`;

const MODES: { id: Mode; label: string; hint: string }[] = [
  { id: "lean", label: "Lean", hint: "free tiers where they fit" },
  { id: "typical", label: "Typical", hint: "paid plans" },
];

export function CompareLedger({ footnotes }: { footnotes?: ReactNode }) {
  const [mode, setMode] = useState<Mode>("typical");
  const [region, setRegion] = useState<Region>("EU");
  const name = useId();
  const regionName = useId();
  const estimate = regionalEstimate(region);
  const theirs = total(mode);
  const differenceCents = theirs * 100 - estimate.totalCents;
  const difference = Math.abs(differenceCents);
  const plus = OPEN_ENDED[mode];

  return (
    <div className="ledger" data-mode={mode}>
      <div className="ledger-controls">
        <fieldset className="ledger-mode">
          <legend className="ledger-mode-legend">Hetzner server region</legend>
          <div className="seg" style={{ "--n": regions.length } as CSSProperties}>
            {regions.map((option) => (
              <label key={option} className="seg-opt">
                <input
                  type="radio"
                  name={regionName}
                  value={option}
                  checked={region === option}
                  onChange={() => setRegion(option)}
                />
                <span>{option}</span>
              </label>
            ))}
          </div>
        </fieldset>
        <fieldset className="ledger-mode">
          <legend className="ledger-mode-legend">Count the separate services at</legend>
          <div className="seg" style={{ "--n": MODES.length } as CSSProperties}>
            {MODES.map((m) => (
              <label key={m.id} className="seg-opt">
                <input
                  type="radio"
                  name={name}
                  value={m.id}
                  checked={mode === m.id}
                  onChange={() => setMode(m.id)}
                />
                <span>
                  <span className="ledger-mode-label">{m.label}</span>
                  <span className="sr-only">, </span>
                  <span className="ledger-mode-hint">{m.hint}</span>
                </span>
              </label>
            ))}
          </div>
        </fieldset>
      </div>

      <table className="ledger-table">
        <caption className="sr-only">
          Monthly costs for separate services ({mode}) and ShipTiffin with a server in the {region}
        </caption>
        <colgroup>
          <col className="ledger-col-need" />
          <col />
          <col className="ledger-col-ours" />
        </colgroup>
        <thead>
          <tr>
            <th scope="col">
              <span className="sr-only">You need</span>
            </th>
            <th scope="col" className="ledger-head">
              Bought separately
            </th>
            <th scope="col" className="ledger-head ledger-ours">
              With ShipTiffin
            </th>
          </tr>
        </thead>
        <tbody>
          {LINES.map((l) => (
            <tr key={l.need}>
              <th scope="row">{l.need}</th>
              <td>
                <span className="ledger-cell">
                  <span className="ledger-what">{l.vendor[mode]}</span>
                  <span className="ledger-usd">{usd(l.usd[mode])}</span>
                </span>
              </td>
              <td className="ledger-ours">
                <span className="ledger-cell">
                  <span className="ledger-what">{l.part}</span>
                  <span className="ledger-usd ledger-incl">Included</span>
                </span>
              </td>
            </tr>
          ))}
          <tr className="ledger-ours-row">
            <th scope="row">The box</th>
            <td>
              <span className="ledger-none" aria-hidden="true">
                &ndash;
              </span>
              <span className="sr-only">Not needed</span>
            </td>
            <td className="ledger-ours">
              <span className="ledger-cell">
                <span className="ledger-what">ShipTiffin</span>
                <span className="ledger-usd">{money(monthlyCents(false))}</span>
              </span>
            </td>
          </tr>
          <tr className="ledger-ours-row">
            <th scope="row">The server</th>
            <td>
              <span className="ledger-none" aria-hidden="true">
                &ndash;
              </span>
              <span className="sr-only">Not needed</span>
            </td>
            <td className="ledger-ours">
              <span className="ledger-cell">
                <span className="ledger-what">Hetzner {estimate.type.toUpperCase()} in the {region}</span>
                <span className="ledger-usd">
                  <span className="ledger-approx">about </span>
                  {money(estimate.serverCents)}
                </span>
              </span>
            </td>
          </tr>
        </tbody>
        <tfoot>
          <tr className="ledger-total">
            <th scope="row">A month</th>
            <td>
              <span className="ledger-big" key={`t-${mode}`}>
                {usd(theirs)}
                {plus ? <span className="ledger-plus">+</span> : null}
              </span>
              {plus ? <span className="ledger-sub">plus usage</span> : <span className="ledger-sub">&nbsp;</span>}
            </td>
            <td className="ledger-ours">
              <span className="ledger-big">
                <span className="ledger-about">about </span>
                {wholeDollars(estimate.totalCents)}
              </span>
              <span className="ledger-sub">
                About {wholeDollars(estimate.foundingCents)} for the first 100 customers
              </span>
            </td>
          </tr>
        </tfoot>
      </table>

      <p className="ledger-diff" aria-live="polite" aria-atomic="true">
        {difference === 0 ? "Both options have the same estimated monthly cost." : (
          <>
            <span className="ledger-diff-amount" key={`d-${mode}-${region}`}>
              <span className="ledger-about">about </span>{wholeDollars(difference)}
            </span>
            <span className="ledger-diff-text">
              {differenceCents > 0 ? "less" : "more"} a month with ShipTiffin in the {region}
              {plus ? ", before usage charges" : ""}. Over a year that&rsquo;s about {wholeDollars(difference * 12)}
              {" "}{differenceCents > 0 ? "saved" : "extra"}.
            </span>
          </>
        )}
      </p>

      <details className="ledger-how">
        <summary>How each line is counted</summary>
        <ul>
          {LINES.map((l) => (
            <li key={l.need}>{l.note}</li>
          ))}
          <li>
            The {region} estimate uses the {estimate.type.toUpperCase()} in {estimate.size.where} ({estimate.size.cpu},{" "}
            {estimate.size.memory}) with IPv4 and a 40 GB data volume. Hetzner&rsquo;s estimated {money(estimate.serverCents)}
            {" "}and ShipTiffin&rsquo;s {money(monthlyCents(false))} total {money(estimate.totalCents)} a month before tax.
            Our first 100 customers pay {money(monthlyCents(true))} for management for 24 months.
          </li>
        </ul>
        {footnotes}
      </details>
    </div>
  );
}
