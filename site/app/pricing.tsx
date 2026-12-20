// Pricing: one plan, per box, plus the server the customer pays their provider
// for directly (the examples are Hetzner's). Founding price for the first 100 customers, locked for 24 months.
// Monthly only at launch. Keep in step with the FAQ, the comparison and the terms.
import Link from "next/link";
import { money, monthlyCents } from "@/lib/cloud/money";
import { HETZNER_READ, regionalEstimate, regions } from "@/lib/regional-pricing";
import "./regional-pricing.css";

/** What our fee pays for. Keep these true to what's built (docs/guide). */
const INCLUDED = [
  "Setup on your server, at any provider, in about 5 minutes",
  "The dashboard, and every part on the box",
  "Automatic updates",
  "Monitoring from outside the box",
  "Backups copied off your server every 6 hours, encrypted with a key only you hold; kept 30 days",
  "A free yourname.shiptiffin.app address",
  "Upgrades to a bigger Hetzner server from your account",
  "Support from the people who build it",
];

const PARTS = [
  "Apps and previews",
  "Database, KV and files",
  "Sign-in for your apps' users",
  "Jobs, analytics and error tracking",
  "Restore to any moment in the last 7 days",
  "Your own domains, with HTTPS",
];

const TERMS = [
  ["Monthly", "Monthly billing only, for now."],
  ["14-day money-back", "Not for you? Full refund of what you paid us."],
  ["Cancel any time", "Your server and apps keep running. Updates and the managed extras stop; the address stays 30 days."],
  ["No usage charges", "No seats, no per-project or per-request fees from us."],
] as const;

/** `compact` is the home page: the same plan and terms, without the lists the page already shows above. */
export function Pricing({ compact = false }: { compact?: boolean }) {
  return (
    <section id="pricing" className="band" aria-labelledby="pricing-title">
      <div className="wrap">
        <div className="section-head">
          <h2 id="pricing-title" className="h2">
            One plan. Your server at your provider&rsquo;s price.
          </h2>
          {compact ? (
            <p className="section-sub">
              You pay us for the box and your provider for the server. Our fee never moves with your traffic.
            </p>
          ) : (
            <p className="section-sub">
              You pay us for the box&rsquo;s software and care, and your provider for the server. Our fee never moves
              with your traffic. The examples here are Hetzner&rsquo;s, whose price includes 20 TB of traffic a month in
              Europe (at least 1 TB in the US).
            </p>
          )}
        </div>

        <div className="price2">
          <div className="plan plan-featured price2-main">
            <h3 className="plan-name">ShipTiffin</h3>
            <p className="plan-price">
              <span className="plan-amount">{money(monthlyCents(false))}</span>
              <span className="plan-per">/month per box</span>
            </p>
            <p className="plan-founding">
              <strong>{money(monthlyCents(true))}/month</strong> for our first 100 customers, locked for 24 months.
            </p>
            <div className={compact ? "price2-lists price2-lists-one" : "price2-lists"}>
              <div>
                <h4 className="price2-cap">What we do</h4>
                <ul className="price-list">
                  {INCLUDED.map((x) => (
                    <li key={x}>{x}</li>
                  ))}
                </ul>
              </div>
              {!compact && (
              <div>
                <h4 className="price2-cap">Every part, on every box</h4>
                <ul className="price-list">
                  {PARTS.map((x) => (
                    <li key={x}>{x}</li>
                  ))}
                </ul>
              </div>
              )}
            </div>
            <Link className="btn btn-primary" href="/start">
              Get started
            </Link>
          </div>

          <div className="plan price2-server">
            <h3 className="plan-name">Your monthly total at Hetzner, by region</h3>
            <table className="regional-prices">
              <caption className="sr-only">Monthly estimates in US dollars before tax, including the standard ShipTiffin fee</caption>
              <thead>
                <tr><th scope="col">Region</th><th scope="col">Hetzner</th><th scope="col">With ShipTiffin</th></tr>
              </thead>
              <tbody>
                {regions.map((region) => {
                  const estimate = regionalEstimate(region);
                  return (
                    <tr key={region}>
                      <th scope="row">{region} <small>{estimate.type.toUpperCase()}</small></th>
                      <td>{money(estimate.serverCents)}</td>
                      <td><strong>{money(estimate.totalCents)}</strong></td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            <p className="price2-text">
              Each example includes 4 GB of memory, an IPv4 address and a 40 GB data volume. The total includes
              our standard {money(monthlyCents(false))} fee. Prices are in US dollars before tax, estimated {HETZNER_READ}.
              On a server you already have, you pay us the fee and nothing changes on your provider&rsquo;s bill.
            </p>
            <p className="price2-text"><Link href="/pricing#servers">See server sizes and price sources</Link></p>
          </div>
        </div>

        <dl className="price2-terms">
          {TERMS.map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd>{v}</dd>
            </div>
          ))}
        </dl>

        {!compact && (
        <p className="price-email">
          <strong>Email goes through your own provider.</strong> Connect SendGrid, Resend, Postmark, Amazon SES or any
          SMTP service in the dashboard by pasting its key; every project on the box can then send.
        </p>
        )}
      </div>
    </section>
  );
}
