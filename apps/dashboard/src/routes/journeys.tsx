// Journeys: how visits move through a site, and single visits step by step.
// The first half adds visits up (where people land, where they leave, what
// they click); the second follows the latest ones from page to page.
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { notOnBox } from "@/api/client";
import { mod2, type JourneyOutcome, type Visit, type VisitStep } from "@/api/modules";
import { countryName, visitLength } from "@/components/analytics-kit";
import { useTitle } from "@/components/favicon";
import { Group, Segmented, StateLine } from "@/components/health-kit";
import { Crumbs, NotOnBox, Page, PageHeader, Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { Select } from "@/components/ui/choice";
import { cn } from "@/lib/cn";
import { countWords, int, pct } from "@/lib/format";
import { full, relative } from "@/lib/time";

type Period = "24h" | "7d" | "30d";

export function JourneysPage({ project }: { project: string }) {
  useTitle(`${project} · Journeys`);
  const [period, setPeriod] = useState<Period>("7d");
  const [outcome, setOutcome] = useState<JourneyOutcome | "all">("all");
  const paths = useQuery({ queryKey: ["analytics", project, "paths", period], queryFn: () => mod2.paths(project, period) });
  const visits = useQuery({ queryKey: ["analytics", project, "journeys", period, outcome], queryFn: () => mod2.journeys(project, period, outcome === "all" ? undefined : outcome) });
  if (paths.isError && notOnBox(paths.error)) return <NotOnBox what="Journeys" />;
  const p = paths.data;
  const list = visits.data?.visits ?? [];

  return (
    <Page wide>
      <PageHeader
        eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params: { project } }, { label: "Analytics", to: "/projects/$project/analytics", params: { project } }, { label: "Journeys" }]} />}
        title="Journeys"
        lede="Where visits begin, what people do on each page and where they leave."
        actions={
          <Segmented
            label="Period"
            value={period}
            onChange={setPeriod}
            options={[
              { v: "24h", label: "24 hours" },
              { v: "7d", label: "7 days" },
              { v: "30d", label: "30 days" },
            ]}
          />
        }
      />
      {p && p.visits > 0 && (
        <StateLine>
          {countWords(p.visits, "visit", "visits", true)}: {pct(p.bounced / p.visits)} left without doing anything, {pct(p.converted / p.visits)} converted.
          {p.silent > 0 && ` ${countWords(p.silent, "more visit", "more visits", true)} said nothing about what they did, mostly scrapers, and ${p.silent === 1 ? "is" : "are"} left out.`}
        </StateLine>
      )}
      {paths.isPending && <Skeleton className="mt-8 h-60" />}
      {paths.isError && <ProblemNote className="mt-8" error={paths.error} />}
      {p && p.visits === 0 && <p className="mt-8 text-[0.875rem] text-ink-3">{p.silent > 0 ? `No visits to follow in this period. ${countWords(p.silent, "visit", "visits", true)} loaded pages and said nothing: mostly scrapers.` : "No visits in this period."}</p>}

      {p && p.visits > 0 && (
        <div className="grid gap-x-12 lg:grid-cols-2">
          <Group label="Landing pages" className="mt-9 lg:col-span-2">
            <Table
              head={["Page", "Visits", "Bounced", "Converted", "Read for", "Seen to", "Then went to"]}
              rows={(p.landings ?? []).map((l) => [
                <Path>{l.page}</Path>,
                int(l.visits),
                pct(l.bounceRate),
                int(l.converted),
                l.seconds ? visitLength(l.seconds) : "–",
                l.scroll ? `${l.scroll}%` : "–",
                <span className="text-ink-3">{(l.next ?? []).slice(0, 3).map((n) => `${n.page} (${int(n.visits)})`).join(", ") || "–"}</span>,
              ])}
            />
          </Group>
          <Group label="Where visits end">
            <Table head={["Page", "Exits", "Of its visits"]} rows={(p.exits ?? []).map((x) => [<Path>{x.page}</Path>, int(x.exits), pct(x.exitRate)])} />
          </Group>
          <Group label="What each source brings">
            <Table head={["Source", "Visits", "Bounced", "Converted"]} rows={(p.sources ?? []).map((s) => [s.source, int(s.visits), pct(s.bounced / s.visits), int(s.converted)])} />
          </Group>
          <Group label="Clicks">
            <Table
              empty="No clicks recorded yet."
              head={["What was clicked", "Visits"]}
              rows={(p.clicks ?? []).map((c) => [
                <span>
                  {c.text || c.to || "(no words)"} <span className="text-ink-3">on {c.page}</span>
                  {!!c.rage && <span className="text-danger"> · again and again in {countWords(c.rage, "visit")}</span>}
                </span>,
                int(c.visits),
              ])}
            />
          </Group>
          <Group label="Forms">
            <Table empty="No forms used yet." head={["Form", "Begun", "Sent"]} rows={(p.forms ?? []).map((f) => [<span>{f.form} <span className="text-ink-3">on {f.page}</span></span>, int(f.started), int(f.sent)])} />
          </Group>
        </div>
      )}

      <Group
        label="Latest visits"
        aside={
          <Select
            size="sm"
            className="w-40"
            aria-label="How visits ended"
            value={outcome}
            onValueChange={(v) => setOutcome(v as typeof outcome)}
            options={[
              { value: "all", label: "Every visit" },
              { value: "bounced", label: "Bounced" },
              { value: "left", label: "Looked around" },
              { value: "converted", label: "Converted" },
            ]}
          />
        }
      >
        {visits.isPending && <Skeleton className="h-40" />}
        {visits.isError && <ProblemNote error={visits.error} />}
        {visits.isSuccess && list.length === 0 && <p className="border-t border-rule py-4 text-[0.875rem] text-ink-3">None in this period.</p>}
        {list.length > 0 && (
          <ul className="divide-y divide-rule border-y border-rule">
            {list.map((v) => (
              <VisitRow key={v.app + v.id} v={v} />
            ))}
          </ul>
        )}
      </Group>
    </Page>
  );
}

const outcomes: Record<string, string> = { bounced: "Bounced", left: "Left", converted: "Converted" };

function VisitRow({ v }: { v: Visit }) {
  return (
    <li>
      <details className="group">
        <summary className="grid cursor-pointer list-none grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-6 py-3 text-[0.875rem] hover:bg-paper-hover [&::-webkit-details-marker]:hidden">
          <span className="min-w-0">
            <span className="block text-ink [overflow-wrap:anywhere]">
              {v.landing}
              {v.pages > 1 && <span className="text-ink-3"> → {v.exit}</span>}
            </span>
            <span className="mt-0.5 block text-[0.8125rem] text-ink-3">
              {[v.source ? `from ${v.source}` : "direct", v.country && countryName(v.country), v.device, countWords(v.pages, "page"), v.seconds > 0 && visitLength(v.seconds)].filter(Boolean).join(" · ")}
            </span>
          </span>
          <span className="text-right">
            <span className={cn("block", v.outcome === "converted" ? "font-[550] text-ok" : "text-ink-2")}>{outcomes[v.outcome]}</span>
            <span className="block text-xs text-ink-3" title={full(v.startedAt)}>{relative(v.startedAt)}</span>
          </span>
        </summary>
        <ol className="mb-4 ml-1 border-l border-rule-2 pl-4 text-[0.8125rem]">
          {(v.steps ?? []).map((s, i) => (
            <li key={i} className={cn("grid grid-cols-[3.5rem_minmax(0,1fr)] gap-x-3 py-1", s.kind === "page" ? "text-ink" : "text-ink-2")}>
              <span className="text-ink-3 tnum">{visitLength(s.at)}</span>
              <span className="[overflow-wrap:anywhere]">{step(s)}</span>
            </li>
          ))}
        </ol>
      </details>
    </li>
  );
}

function step(s: VisitStep): ReactNode {
  switch (s.kind) {
    case "page":
      return (
        <>
          <span className="font-[550]">{s.page}</span>
          {!!s.seconds && <span className="text-ink-3"> · read for {visitLength(s.seconds)}{s.scroll ? `, seen to ${s.scroll}%` : ""}</span>}
        </>
      );
    case "click":
      return (
        <>
          Clicked “{s.text || s.to || "no words"}”{s.rage && <span className="text-danger"> again and again</span>}
        </>
      );
    case "form_start":
      return <>Began the form “{s.text}”</>;
    case "form_submit":
      return <>Sent the form “{s.text}”</>;
    case "form_invalid":
      return <span className="text-danger">The form “{s.text}” was missing something</span>;
    case "error":
      return <span className="text-danger">Error: {s.text}</span>;
    default:
      return <span className="font-[550]">{s.text}</span>;
  }
}

const Path = ({ children }: { children: ReactNode }) => <span className="[overflow-wrap:anywhere]">{children}</span>;

function Table({ head, rows, empty = "Nothing yet." }: { head: string[]; rows: ReactNode[][]; empty?: string }) {
  if (!rows.length) return <p className="border-t border-rule py-4 text-[0.875rem] text-ink-3">{empty}</p>;
  return (
    <div className="overflow-x-auto border-y border-rule">
      <table className="w-full text-[0.84375rem]">
        <thead>
          <tr className="text-left text-xs text-ink-3">
            {head.map((h, i) => (
              <th key={h} scope="col" className={cn("py-2 pr-4 font-normal whitespace-nowrap last:pr-0", i > 0 && h !== "Then went to" && "text-right")}>
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i} className="border-t border-rule align-top">
              {r.map((c, j) => (
                <td key={j} className={cn("py-2 pr-4 last:pr-0", j === 0 ? "min-w-40 text-ink" : head[j] === "Then went to" ? "min-w-48" : "text-right whitespace-nowrap text-ink-2 tnum")}>
                  {c}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
