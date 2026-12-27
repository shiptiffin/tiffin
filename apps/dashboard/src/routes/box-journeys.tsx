// Journeys (the box): what became of every project's visits, a row each.
// The place to see which site turns visitors into customers and which loses
// them; a row opens that project's own Journeys.
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { notOnBox } from "@/api/client";
import { mod2, type BoxJourneys } from "@/api/modules";
import { useTitle } from "@/components/favicon";
import { StateLine } from "@/components/health-kit";
import { OUTCOME, OutcomeBar, outcomeCount, OutcomeKey } from "@/components/journey-kit";
import { NotOnBox, Page, PageHeader, Skeleton, Tabs } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { ProjectIcon } from "@/components/project-icon";
import { ProjectName, useProjectTitles } from "@/components/project-name";
import { Segmented } from "@/components/segmented";
import { cn } from "@/lib/cn";
import { count, countWords, int, pct } from "@/lib/format";
import { inPeriod, PERIOD_OPTIONS, wins } from "@/routes/journeys";
import type { JourneyOutcome, JourneyPeriod } from "@/routes/journeys-search";

export function BoxJourneysPage({ period = "7d" }: { period?: JourneyPeriod }) {
  useTitle("Journeys");
  const navigate = useNavigate();
  const titles = useProjectTitles();
  const [picked, setPicked] = useState<JourneyOutcome>();
  const q = useQuery({ queryKey: ["analytics-box-journeys", period], queryFn: () => mod2.boxJourneys(period), placeholderData: keepPreviousData, staleTime: 60_000 });
  if (q.isError && notOnBox(q.error)) return <NotOnBox what="Journeys" />;
  const d = q.data;
  const all = d?.projects ?? [];
  const rows = picked ? all.filter((r) => outcomeCount(r, picked) > 0).sort((a, b) => outcomeCount(b, picked) - outcomeCount(a, picked)) : all;
  const most = Math.max(1, ...rows.map((r) => r.visits));

  return (
    <Page wide>
      <PageHeader title="Analytics">
        <Tabs
          items={[
            { to: "/analytics", label: "Traffic", exact: true },
            { to: "/analytics/journeys", label: "Journeys" },
          ]}
        />
      </PageHeader>
      <Segmented className="mt-5" label="Period" value={period} options={PERIOD_OPTIONS} onChange={(v) => void navigate({ to: "/analytics/journeys", search: { period: v === "7d" ? undefined : v }, replace: true, resetScroll: false })} />
      {q.isPending && <Skeleton className="mt-6 h-72" />}
      {q.isError && <ProblemNote className="mt-6" error={q.error} />}
      {d && d.visits === 0 && <p className="mt-6 text-[0.875rem] text-ink-3">No visits {inPeriod[period]}.</p>}
      {d && d.visits > 0 && (
        <div className={cn("transition-opacity", q.isPlaceholderData && "opacity-60")}>
          <StateLine className="mt-5">{summary(d, period)}</StateLine>
          <OutcomeBar o={d} visits={d.visits} className="mt-5 h-3.5" />
          <OutcomeKey o={d} visits={d.visits} goal="the goal" picked={picked} onPick={setPicked} />
          <p className="mt-3 text-[0.8125rem] text-ink-3">
            {d.returning > 0 && `${count(d.returning, "visit")} by someone who had been there before. `}
            {d.silent > 0 && `${count(d.silent, "more visit")} did nothing a person does and ${d.silent === 1 ? "is" : "are"} left out.`}
          </p>
          <h2 className="label mt-9">{picked ? `${count(rows.length, "site")} · ${OUTCOME[picked].word.toLowerCase()}, most first` : `${count(rows.length, "site")}, most visits first`}</h2>
          <ul className="mt-2.5 divide-y divide-rule border-y border-rule">
            {rows.map((r) => (
              <li key={r.project}>
                <Link
                  to="/projects/$project/analytics/journeys"
                  params={{ project: r.project }}
                  search={{ period: period === "7d" ? undefined : period, outcome: picked }}
                  className="grid grid-cols-[minmax(0,1fr)_3.5rem] items-center gap-x-5 px-2 py-3 text-[0.875rem] transition-colors hover:bg-paper-hover sm:grid-cols-[minmax(0,1fr)_minmax(8rem,15rem)_3.5rem] lg:grid-cols-[minmax(0,1fr)_minmax(0,14rem)_15rem_3.5rem]"
                >
                  <span className="flex min-w-0 items-center gap-3">
                    <ProjectIcon project={r.project} size={22} />
                    <span className="min-w-0">
                      <span className="block truncate text-ink"><ProjectName name={r.project} title={titles(r.project)} /></span>
                      <span className="block truncate text-xs text-ink-3">{wins(r) || "Looked around and left"}</span>
                    </span>
                  </span>
                  <span className="min-w-0 text-xs text-ink-3 max-lg:hidden">
                    <span className="block truncate">{r.topSource === "direct" ? "Mostly direct" : `Mostly from ${r.topSource}`}</span>
                    {r.lost > 1 && <span className="block truncate">Most lost on {r.lostAt}</span>}
                  </span>
                  <span className="max-sm:hidden"><OutcomeBar o={r} visits={r.visits} of={most} /></span>
                  <span className="text-right text-ink tnum">{int(picked ? outcomeCount(r, picked) : r.visits)}</span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      )}
    </Page>
  );
}

function summary(d: BoxJourneys, period: JourneyPeriod) {
  const won = [d.bought && `${int(d.bought)} bought`, d.signedUp && `${int(d.signedUp)} signed up`].filter(Boolean);
  return `${countWords(d.visits, "visit", "visits", true)} to ${count((d.projects ?? []).length, "site")} ${inPeriod[period]}: ${won.length ? won.join(", ") : "nobody bought or signed up"}. ${pct(d.bounced / d.visits)} left at once.`;
}
