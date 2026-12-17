import { Estimate } from "./estimate";
import Link from "next/link";
import { SIZING_GUIDE } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { FactTable, PageHead } from "../../kit";
import { GuideLd, MoreGuides, Step, Toc } from "../guide-parts";

export const dynamic = "force-static";

const path = `/guides/${SIZING_GUIDE.slug}`;

export const metadata = pageMeta({
  title: SIZING_GUIDE.title,
  description: SIZING_GUIDE.description,
  path,
  absoluteTitle: true,
  type: "article",
});

const sections: [string, string][] = [
  ["estimate", "Estimate memory headroom"],
  ["workload", "What shared the server"],
  ["usage", "What a day looked like"],
  ["cost", "What an 8 GB server costs"],
  ["sizing", "How to size your own server"],
];

export default function SizingGuide() {
  return (
    <>
      <GuideLd guide={SIZING_GUIDE} />
      <PageHead
        kicker="Field guide"
        title={SIZING_GUIDE.title}
        crumbs={[["Guides", "/guides"], ["Sizing an 8 GB VPS", path]]}
        updated={SIZING_GUIDE.updated}
      >
        <p>
          We configured 35 projects on one Hetzner server with 4 vCPUs and 8 GB of RAM. When we checked it on
          November 30, 2026, 23 containers were running. Here&rsquo;s what they did, how busy the server got,
          and what we&rsquo;d measure before putting another app on it. <a href="#estimate">Try your own workload.</a>
        </p>
      </PageHead>

      <div className="band">
        <div className="wrap guide-layout">
          <article className="guide-body guide-sizing">
            <Step id="estimate" title="Estimate memory headroom">
              <p>
                <strong>Try adding a web app and a background worker.</strong> Our 8 GB server used
                65% of its RAM at the 95th percentile. Suppose each new process needs 250 MB and a
                build uses another 500 MB while both run. Can we still keep 20% free?
              </p>
              <p>
                Select <strong>Estimate headroom</strong> to check this workload or edit the numbers first.
                If the reserve holds, you can open the deployment quickstart.
              </p>
              <Estimate />
              <p>
                Only the starting RAM and usage come from <a href="#usage">our measurements</a>. Replace the
                example with your own busy server readings, including databases and the OS. Count only
                additional memory used at the same time. We use 1,000 MB per GB.
              </p>
              <p>
                A static site may add no running process. One app may need several. Memory alone cannot
                predict how many apps fit. Check CPU, disk and response times during a busy deploy too.
              </p>
            </Step>

            <Step id="workload" title="What shared the server">
              <p>
                The 35 projects contained 38 app definitions. Fifteen were configured as static apps, nine as
                Astro, six as Next.js, six as Bun and two as Hono. The projects also declared nine scheduled
                jobs and one worker. A single project can have several apps.
              </p>
              <p>
                Once a static site is built, the server can deliver its files without keeping an app process
                in memory. A Next.js app rendering a dashboard on request needs a running process. A worker
                can be busy even when nobody has the site open. That mix determines how much room the next
                project needs.
              </p>
            </Step>

            <Step id="usage" title="What a day looked like">
              <FactTable
                caption="Measurements from the 4 vCPU, 8 GB production server on November 30, 2026"
                head={["Measurement", "On this server"]}
                rows={[
                  ["Requests attributed to projects, previous 24 hours", "About 36,900, including automated traffic"],
                  ["CPU utilization, 95th percentile over 24 hours", "47%"],
                  ["Memory utilization, 95th percentile over 24 hours", "65%"],
                  ["Data disk used at the time of inspection", "74.7%"],
                ]}
              />
              <p>
                Builds also draw on the server. In the preceding seven days, the median successful static
                build took 2 seconds across 40 builds. For Next.js it was 200 seconds across 25 builds.
                If you deploy several apps after merging changes, include that part of the day when you
                look at capacity.
              </p>
            </Step>

            <Step id="cost" title="What an 8 GB server costs">
              <p>
                On November 30, 2026, a comparable EU x86 server, the Hetzner CX33 with IPv4, was
                listed at $10.59 a month. Adding a 40 GB data volume brought the estimate to $13.66.
                With ShipTiffin&rsquo;s standard $19 management fee, that configuration came to{" "}
                <strong>$32.66 per month before tax</strong>. The same software is free to self-host.
              </p>
              <p>
                This is a worked estimate using published prices. Region, storage and account pricing
                affect the bill. The EU and US starter examples on the pricing page use smaller 4 GB
                servers. <Link href="/pricing#servers">See current regional prices and server sizes.</Link>
              </p>
            </Step>

            <Step id="sizing" title="How to size your own server">
              <ol>
                <li>
                  <strong>Count the processes that stay running.</strong> List the web processes, workers
                  and databases. Mark the sites that only serve files and the scheduled jobs that can
                  run at the same time.
                </li>
                <li>
                  <strong>Measure one representative app through a busy deploy.</strong> Watch memory
                  pressure, response times, disk growth and build duration while requests are arriving.
                  A project&rsquo;s Usage page shows its resource limits and recent pressure events.{" "}
                  <Link href="/docs/concepts#sharing-the-box">How projects share a box.</Link>
                </li>
                <li>
                  <strong>Decide what can go offline together.</strong> A client who needs a separate
                  maintenance window or independent recovery may need their own server while yours still
                  has CPU to spare. Restoring Postgres to an exact moment rewinds the shared cluster.{" "}
                  <Link href="/docs/data#backups">How backups and restores work.</Link>
                </li>
              </ol>
              <p>
                Start with an app that resembles the others you plan to move. Its memory use and response
                times during the first busy deploy give you a baseline for adding the next one.{" "}
                <Link href="/guides/deploy-nextjs-to-hetzner">Deploy your first Next.js app to Hetzner.</Link>
              </p>
            </Step>
          </article>
          <aside className="guide-side">
            <Toc items={sections} />
            <MoreGuides current={SIZING_GUIDE.slug} />
          </aside>
        </div>
      </div>
    </>
  );
}
