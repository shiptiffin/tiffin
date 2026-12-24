// Journeys: what became of a project's visits. One sentence and one bar say
// how it went; the breakdown says where it happened; the table and the panel
// beside it follow single visits. Everything clickable narrows the table.
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { X } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { notOnBox } from "@/api/client";
import { mod2, type AnalyticsPaths, type Visit } from "@/api/modules";
import { countryName, visitLength } from "@/components/analytics-kit";
import { useTitle } from "@/components/favicon";
import { Group, StateLine } from "@/components/health-kit";
import { goalWords, OUTCOME, OutcomeBar, OutcomeKey, type Outcomes } from "@/components/journey-kit";
import { cameFrom, VisitPanel, whoWords } from "@/components/journey-visit";
import { ShowMore } from "@/components/more";
import { NotOnBox, Page, Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { SectionHeader } from "@/components/section-header";
import { Segmented } from "@/components/segmented";
import { Select } from "@/components/ui/choice";
import { cn } from "@/lib/cn";
import { count, countWords, int, pct } from "@/lib/format";
import { money } from "@/lib/money";
import { pagedQuery, pagedRows } from "@/lib/paged";
import { full, relative } from "@/lib/time";
import type { JourneyPeriod, JourneySearch, JourneyView, JourneyWho } from "@/routes/journeys-search";

export const PERIOD_OPTIONS: Array<{ value: JourneyPeriod; label: string; short: string }> = [
  { value: "24h", label: "24 hours", short: "24h" },
  { value: "7d", label: "7 days", short: "7d" },
  { value: "30d", label: "30 days", short: "30d" },
];
export const inPeriod: Record<JourneyPeriod, string> = { "24h": "in the last 24 hours", "7d": "in the last 7 days", "30d": "in the last 30 days" };

export function JourneysPage({ project, search }: { project: string; search: JourneySearch }) {
  useTitle(`${project} · Journeys`);
  const navigate = useNavigate();
  const period = search.period ?? "7d";
  const go = (patch: JourneySearch, replace = true) =>
    void navigate({ to: "/projects/$project/analytics/journeys", params: { project }, search: { ...search, ...patch }, replace, resetScroll: false });
  const paths = useQuery({ queryKey: ["analytics", project, "paths", period], queryFn: () => mod2.paths(project, period), placeholderData: keepPreviousData });
  const table = useRef<HTMLDivElement>(null);
  /** Narrow the visits, and bring them into view when they are far below. */
  const narrow = (patch: JourneySearch) => {
    go({ ...patch, visit: undefined });
    const top = table.current?.getBoundingClientRect().top ?? 0;
    if (top > window.innerHeight * 0.8) void table.current?.scrollIntoView({ block: "start", behavior: "smooth" });
  };
  if (paths.isError && notOnBox(paths.error)) return <NotOnBox what="Journeys" />;
  const p = paths.data;

  return (
    <div className={cn(search.visit && "xl:pr-[29rem]")}>
      <Page wide>
        <SectionHeader
          project={project}
          section="analytics"
          actions={<Segmented label="Period" value={period} options={PERIOD_OPTIONS} onChange={(v) => go({ period: v === "7d" ? undefined : v, visit: undefined })} />}
        />
        {paths.isPending && <Skeleton className="mt-6 h-40" />}
        {paths.isError && <ProblemNote className="mt-6" error={paths.error} />}
        {p && p.visits === 0 && (
          <p className="mt-6 text-[0.875rem] text-ink-3">
            No visits {inPeriod[period]}.{p.silent > 0 && ` ${count(p.silent, "visit")} loaded pages and did nothing a person does, so ${p.silent === 1 ? "it is" : "they are"} left out.`}
          </p>
        )}
        {p && p.visits > 0 && (
          <div className={cn("transition-opacity", paths.isPlaceholderData && "opacity-60")}>
            <StateLine className="mt-5">{summary(p, period)}</StateLine>
            <OutcomeBar o={p} visits={p.visits} className="mt-5 h-3.5" />
            <OutcomeKey o={p} visits={p.visits} goal={p.goalName} picked={search.outcome} onPick={(outcome) => narrow({ outcome })} />
            <p className="mt-3 text-[0.8125rem] text-ink-3">{asides(p)}</p>
            <Breakdown p={p} search={search} by={search.by ?? "sources"} onBy={(by) => go({ by: by === "sources" ? undefined : by })} narrow={narrow} />
          </div>
        )}
        <div ref={table} className="scroll-mt-6">
          <Visits project={project} period={period} search={search} go={go} />
        </div>
      </Page>
    </div>
  );
}

/** The period in one sentence: what came of it, and where most of the rest was lost. */
function summary(p: AnalyticsPaths, period: JourneyPeriod) {
  const won = [p.bought && `${int(p.bought)} bought`, p.signedUp && `${int(p.signedUp)} signed up`, p.goal && `${int(p.goal)} reached ${goalWords(p.goalName ?? "the goal")}`].filter(Boolean);
  const lost = [...(p.landings ?? [])].sort((a, b) => b.bounced - a.bounced)[0];
  return (
    <>
      {countWords(p.visits, "visit", "visits", true)} {inPeriod[period]}: {won.length ? won.join(", ") : "nobody bought or signed up"}. {pct(p.bounced / p.visits)} left at once
      {lost?.bounced > 1 && p.landings!.length > 1 ? <>, most of them from <span className="[overflow-wrap:anywhere]">{lost.page}</span></> : ""}.
    </>
  );
}

function asides(p: AnalyticsPaths) {
  const known = p.people.new + p.people.returning;
  return [
    known > 0 && `${count(p.people.returning, "visit")} by someone who had been here before${p.people.customers ? `, ${int(p.people.customers)} by customers` : ""}${p.people.unknown ? `; for ${int(p.people.unknown)} we can’t tell` : ""}.`,
    p.seconds > 0 && `Half stay longer than ${visitLength(p.seconds)}.`,
    p.asked > 0 && `${count(p.asked, "visit")} asked the front desk something.`,
    p.silent > 0 && `${count(p.silent, "more visit")} did nothing a person does and ${p.silent === 1 ? "is" : "are"} left out.`,
  ]
    .filter(Boolean)
    .join(" ");
}

type Line = { key: string; label: ReactNode; visits: number; o?: Outcomes; note?: ReactNode; pick?: JourneySearch; on?: boolean };
const views: Array<{ value: JourneyView; label: string; none: string }> = [
  { value: "sources", label: "Sources", none: "No visits yet." },
  { value: "ads", label: "Ads and links", none: "No visits from a tagged link. Add utm_campaign to the links in ads and posts to see them here." },
  { value: "landings", label: "Came in on", none: "No visits yet." },
  { value: "exits", label: "Left from", none: "No visits yet." },
  { value: "clicks", label: "Clicks", none: "Nothing clicked yet." },
  { value: "forms", label: "Forms", none: "No forms used yet." },
];
const FEW = 7;

/** The same visits added up one way at a time. A row narrows the visits below to its own. */
function Breakdown({ p, search, by, onBy, narrow }: { p: AnalyticsPaths; search: JourneySearch; by: JourneyView; onBy: (v: JourneyView) => void; narrow: (s: JourneySearch) => void }) {
  const [all, setAll] = useState(false);
  const lines: Record<JourneyView, () => Line[]> = {
    sources: () => (p.sources ?? []).map((s) => ({ key: s.source, label: s.source === "direct" ? "Direct" : s.source, visits: s.visits, o: s, pick: { source: s.source }, on: search.source === s.source })),
    ads: () =>
      (p.campaigns ?? []).map((s) => ({ key: s.source + s.campaign, label: <>{s.campaign} <span className="text-ink-3">from {s.source}</span></>, visits: s.visits, o: s, pick: { ad: s.campaign }, on: search.ad === s.campaign })),
    landings: () =>
      (p.landings ?? []).map((l) => ({
        key: l.page,
        label: l.page,
        visits: l.visits,
        o: l,
        note: [l.seconds && `read ${visitLength(l.seconds)}`, l.next?.[0] && `then ${l.next[0].page}`].filter(Boolean).join(", "),
        pick: { entry: l.page },
        on: search.entry === l.page,
      })),
    exits: () => (p.exits ?? []).map((x) => ({ key: x.page, label: x.page, visits: x.exits, note: `${pct(x.exitRate)} of those who saw it`, pick: { exit: x.page }, on: search.exit === x.page })),
    clicks: () =>
      (p.clicks ?? []).map((c) => ({
        key: c.page + c.text + c.to,
        label: <>{c.text || c.to || "(no words)"} <span className="text-ink-3">on {c.page}</span></>,
        visits: c.visits,
        note: c.rage ? <span className="text-danger">again and again in {count(c.rage, "visit")}</span> : undefined,
        pick: { page: c.page },
        on: search.page === c.page,
      })),
    forms: () => (p.forms ?? []).map((f) => ({ key: f.page + f.form, label: <>{f.form} <span className="text-ink-3">on {f.page}</span></>, visits: f.started, note: `${int(f.sent)} sent it`, pick: { page: f.page }, on: search.page === f.page })),
  };
  const rows = lines[by]();
  const most = Math.max(1, ...rows.map((r) => r.visits));
  const field = Object.keys(rows[0]?.pick ?? {})[0] as keyof JourneySearch | undefined;
  return (
    <section className="mt-9" aria-label="Where it happened">
      <Segmented label="Add up by" value={by} options={views} onChange={(v) => { setAll(false); onBy(v); }} className="max-w-full overflow-x-auto" />
      {rows.length === 0 && <p className="mt-3 border-t border-rule py-4 text-[0.875rem] text-ink-3">{views.find((v) => v.value === by)!.none}</p>}
      {rows.length > 0 && (
        <ul className="mt-3 divide-y divide-rule border-y border-rule">
          {(all ? rows : rows.slice(0, FEW)).map((r) => (
            <li key={r.key}>
              <button
                type="button"
                aria-pressed={!!r.on}
                title={r.on ? "Show every visit again" : "Show these visits"}
                onClick={() => narrow(r.on && field ? { [field]: undefined } : r.pick!)}
                className={cn("grid w-full grid-cols-[minmax(0,1fr)_3.5rem] items-center gap-x-5 px-2 py-2.5 text-left text-[0.875rem] transition-colors sm:grid-cols-[minmax(0,1fr)_minmax(8rem,15rem)_3.5rem]", r.on ? "bg-paper-select" : "hover:bg-paper-hover")}
              >
                <span className="min-w-0">
                  <span className="block truncate text-ink">{r.label}</span>
                  <span className="block truncate text-xs text-ink-3">
                    {r.o ? wins(r.o) : ""}
                    {r.o && r.note && wins(r.o) ? " · " : ""}
                    {r.note}
                  </span>
                </span>
                <span className="max-sm:hidden">
                  {r.o ? <OutcomeBar o={r.o} visits={r.visits} of={most} /> : <span aria-hidden className="block h-2 rounded-full bg-data/35" style={{ width: `${(100 * r.visits) / most}%` }} />}
                </span>
                <span className="text-right text-ink tnum">{int(r.visits)}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {rows.length > FEW && (
        <button type="button" onClick={() => setAll(!all)} className="mt-2 px-2 py-1 text-[0.8125rem] text-ink-3 hover:text-ink">
          {all ? "Show fewer" : `Show all ${int(rows.length)}`}
        </button>
      )}
    </section>
  );
}

/** What a row's visits came to, best first: "2 bought, 1 signed up, 40% left at once". */
export function wins(o: Outcomes): string {
  const n = o.bounced + o.left + o.goal + o.signedUp + o.bought;
  return [o.bought && `${int(o.bought)} bought`, o.signedUp && `${int(o.signedUp)} signed up`, o.goal && `${int(o.goal)} reached the goal`, o.bounced && `${pct(o.bounced / n)} left at once`].filter(Boolean).join(", ");
}

function Visits({ project, period, search, go }: { project: string; period: JourneyPeriod; search: JourneySearch; go: (s: JourneySearch, replace?: boolean) => void }) {
  const { outcome, who, source, ad, entry, exit, page, version, visit } = search;
  const list = useInfiniteQuery({
    ...pagedQuery(["analytics", project, "journeys", period, outcome ?? "", who ?? "", source ?? "", ad ?? "", entry ?? "", exit ?? "", page ?? "", version ?? ""], (cursor, signal) =>
      mod2.journeys(project, { period, outcome, who, source, utmCampaign: ad, entry, exit, page, version }, cursor, signal),
    ),
    placeholderData: keepPreviousData,
  });
  const rows = pagedRows(list.data, (v) => v.app + v.id);
  const total = (list.data?.pages[0] as { total?: number } | undefined)?.total;
  const at = rows.findIndex((v) => v.id === visit);
  const open = (id?: string) => go({ visit: id }, !!visit);
  const step = (n: number) => (at >= 0 && rows[at + n] ? () => open(rows[at + n].id) : undefined);
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = list;
  const near = at >= 0 && at >= rows.length - 3;
  useEffect(() => {
    if (near && hasNextPage && !isFetchingNextPage) void fetchNextPage();
  }, [near, hasNextPage, isFetchingNextPage, fetchNextPage]);
  const close = () => {
    open(undefined);
    requestAnimationFrame(() => document.getElementById(`visit-${visit}`)?.focus());
  };
  const chips: Array<[string, JourneySearch]> = [];
  if (outcome) chips.push([OUTCOME[outcome].word, { outcome: undefined }]);
  if (source) chips.push([source === "direct" ? "Came directly" : `From ${source}`, { source: undefined }]);
  if (ad) chips.push([`Ad or link “${ad}”`, { ad: undefined }]);
  if (entry) chips.push([`Came in on ${entry}`, { entry: undefined }]);
  if (exit) chips.push([`Left from ${exit}`, { exit: undefined }]);
  if (page) chips.push([`Saw ${page}`, { page: undefined }]);
  if (version) chips.push([`Version ${version.split(":")[1]} of ${version.split(":")[0]}`, { version: undefined }]);

  return (
    <Group
      label={total === undefined ? "Visits" : count(total, "visit")}
      aside={
        <Select
          size="sm"
          className="w-44"
          aria-label="Who the visits were by"
          value={who ?? "all"}
          onValueChange={(v) => go({ who: v === "all" ? undefined : (v as JourneyWho), visit: undefined })}
          options={[
            { value: "all", label: "Everyone" },
            { value: "new", label: "First visits" },
            { value: "returning", label: "Been here before" },
            { value: "customers", label: "Customers" },
          ]}
        />
      }
    >
      {chips.length > 0 && (
        <div className="mb-3 flex flex-wrap gap-1.5">
          {chips.map(([words, clear]) => (
            <button
              key={words}
              type="button"
              onClick={() => go({ ...clear, visit: undefined })}
              aria-label={`${words}: show every visit again`}
              className="flex h-7 max-w-full items-center gap-1.5 rounded-full border border-rule-2 bg-paper-raised pr-2 pl-3 text-[0.8125rem] text-ink-2 transition-colors hover:border-ink-3 hover:text-ink"
            >
              <span className="truncate">{words}</span>
              <X className="size-3.5 shrink-0" aria-hidden />
            </button>
          ))}
        </div>
      )}
      {list.isError && <ProblemNote className="mb-3" error={list.error} />}
      <div className="@container">
        <table className={cn("w-full table-fixed border-b border-rule text-[0.875rem] transition-opacity", list.isPlaceholderData && "opacity-60")}>
          <caption className="sr-only">Visits, the latest first</caption>
          <thead>
            <tr className="border-b border-rule-2 text-left text-xs text-ink-3">
              <th scope="col" className="py-2 pr-4 pl-2 font-normal">Visit</th>
              <th scope="col" className="hidden w-36 py-2 pr-4 font-normal @2xl:table-cell">Visitor</th>
              <th scope="col" className="w-34 py-2 pr-2 font-normal @md:w-44 @md:pr-4">What came of it</th>
              <th scope="col" className="hidden w-30 py-2 pr-2 text-right font-normal @md:table-cell">When</th>
            </tr>
          </thead>
          <tbody>
            {list.isPending &&
              [0, 1, 2, 3].map((i) => (
                <tr key={i} className="border-b border-rule">
                  <td className="py-3">
                    <Skeleton className="h-4 w-2/3" />
                    <Skeleton className="mt-2 h-3 w-1/3" />
                  </td>
                </tr>
              ))}
            {rows.map((v) => (
              <VisitRow key={v.app + v.id} v={v} on={v.id === visit} onOpen={() => open(v.id)} />
            ))}
          </tbody>
        </table>
        {list.isSuccess && rows.length === 0 && <p className="border-b border-rule py-8 text-center text-[0.875rem] text-ink-3">{chips.length || who ? "No visits like that in this period." : "No visits in this period."}</p>}
      </div>
      <ShowMore query={list} label="Show more visits" />
      {visit && <VisitPanel project={project} id={visit} first={rows[at]} onClose={close} onStep={{ prev: step(-1), next: step(1) }} onOpen={open} />}
    </Group>
  );
}

function VisitRow({ v, on, onOpen }: { v: Visit; on: boolean; onOpen: () => void }) {
  const o = OUTCOME[v.outcome];
  const who = whoWords(v);
  return (
    <tr onClick={(e) => !(e.target instanceof Element && e.target.closest("button")) && onOpen()} className={cn("cursor-pointer border-b border-rule align-top transition-colors duration-[var(--dur-state)] last:border-b-0", on ? "bg-paper-select" : "hover:bg-paper-hover")}>
      <td className="py-2.5 pr-4 pl-2">
        <button type="button" id={`visit-${v.id}`} onClick={onOpen} aria-current={on || undefined} className="block w-full truncate text-left text-ink">
          {v.landing}
          {v.exit !== v.landing && <span className="text-ink-3"> → {v.exit}</span>}
        </button>
        <span className="mt-0.5 block truncate text-[0.8125rem] text-ink-3">
          {[cameFrom(v), v.country && countryName(v.country), v.device, countWords(v.pages, "page"), v.seconds > 0 && visitLength(v.seconds), v.asked && "asked a question"].filter(Boolean).join(" · ")}
        </span>
      </td>
      <td className="hidden py-2.5 pr-4 text-[0.8125rem] @2xl:table-cell">
        <span className={cn("block truncate", v.before?.bought ? "font-[550] text-ink" : v.before ? "text-ink-2" : "text-ink-3")}>{who}</span>
      </td>
      <td className="py-2.5 pr-2 text-[0.8125rem] @md:pr-4">
        <span className={cn("flex items-center gap-2", o.text)}>
          <span aria-hidden className={cn("size-2.5 shrink-0 rounded-[3px]", o.fill)} />
          <span className="truncate">
            {o.word}
            {!!v.paid && ` ${money(v.paid, v.currency ?? "usd")}`}
          </span>
        </span>
        <span className="mt-0.5 block text-xs text-ink-3 @md:hidden">{relative(v.startedAt)}</span>
      </td>
      <td className="hidden py-2.5 pr-2 text-right text-[0.8125rem] whitespace-nowrap text-ink-3 tnum @md:table-cell" title={full(v.startedAt)}>
        {relative(v.startedAt)}
      </td>
    </tr>
  );
}
