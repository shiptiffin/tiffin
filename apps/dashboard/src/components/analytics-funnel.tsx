import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowUp, ChevronRight, Plus, X } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { mod2, type AnalyticsCount, type AnalyticsFunnel, type AnalyticsQuery } from "@/api/modules";
import { CodeBox, Panel } from "@/components/analytics-kit";
import { Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/choice";
import { Input } from "@/components/ui/input";
import { int, pct } from "@/lib/format";
import { MAX_FUNNEL_STEPS, validFunnelStep, type AnalyticsSearch } from "@/routes/analytics-search";

type Props = {
  project: string;
  query: AnalyticsQuery;
  pages: AnalyticsCount[];
  primary?: AnalyticsFunnel;
  funnel?: string;
  onFunnel: (steps?: string) => void;
};

const labelOf = (value: string) => value.startsWith("page:/") ? value.slice(5) : value;

const stepsOf = (report?: AnalyticsFunnel) => report?.steps?.map((step) => step.name).join(",");

export function PrimaryFunnel({ project, search, report }: { project: string; search: AnalyticsSearch; report: AnalyticsFunnel }) {
  const funnel = stepsOf(report);
  if (!funnel) return null;
  const { summary, previous } = report;
  const drop = summary.largestDrop;
  const missing = report.steps?.find((step) => step.observedSessions === 0);
  return (
    <section aria-labelledby="primary-funnel" className="mt-4 grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-2 rounded-[12px] border border-rule-2 bg-paper-raised px-4 py-3 text-[0.8125rem] text-ink-3 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)_minmax(0,1.35fr)_auto]">
      <div className="min-w-0">
        <p className="text-[0.75rem]">Primary funnel</p>
        <h2 id="primary-funnel" className="truncate text-[0.9375rem] font-[550] text-ink">{report.name || "Visit completion"}</h2>
      </div>
      <Link to="/projects/$project/analytics" params={{ project }} search={{ ...search, funnel }} hash="events"
        className="inline-flex min-h-8 items-center gap-1 font-[550] text-ink-2 hover:text-ink lg:order-last">
        View steps <ChevronRight aria-hidden className="size-3.5" />
      </Link>
      <div className="col-span-full tnum lg:col-span-1">
        <p className="font-[550] text-ink">{summary.started ? pct(summary.conversionRate, 1) + " completed" : "No starts recorded"}</p>
        <p>{int(summary.completed)} of {int(summary.started)} visits{search.compare !== "off" && summary.started > 0 && previous.started > 0 && <> · Previously {pct(previous.conversionRate, 1)}</>}</p>
      </div>
      <div className="col-span-full min-w-0 lg:col-span-1">
        {missing ? (
          <p className="wrap-anywhere">No activity recorded for <span className="text-ink">{labelOf(missing.name)}</span> in this view.</p>
        ) : drop && drop.dropped > 0 ? (
          <>
            <p className="text-ink tnum">Largest drop · {int(drop.dropped)} visits</p>
            <p className="truncate">{labelOf(drop.from)} → {labelOf(drop.to)}</p>
          </>
        ) : <p>Every recorded start reached the last step.</p>}
      </div>
    </section>
  );
}

function Config({ name, steps }: { name?: string; steps: string[] }) {
  const snippet = `funnel: {\n  name: ${JSON.stringify(name || "Primary funnel")},\n  steps: [\n${steps.map((s) => "    " + JSON.stringify(s) + ",").join("\n")}\n  ],\n},`;
  return (
    <details className="mt-4 border-t border-rule pt-3 text-[0.8125rem]">
      <summary className="cursor-pointer font-[550] text-ink-2 hover:text-ink">Use this funnel on Overview</summary>
      <p className="mt-2 text-ink-3">In <code>tiffin.config.ts</code>, add or replace only the <code>funnel</code> key under <code>services.analytics</code>. Keep attribution and other settings in place. Apply the project to display it here.</p>
      <CodeBox className="mt-3" name="funnel" code={snippet} />
    </details>
  );
}

export function EventsPanel({ children, ...props }: Props & { children: ReactNode }) {
  const { funnel, onFunnel } = props;
  const [last, setLast] = useState<string>();
  useEffect(() => {
    // A cold Overview load can finish after the router has tried the anchor.
    if (window.location.hash !== "#events") return;
    const panel = document.getElementById("events")?.closest("section");
    panel?.scrollIntoView({ block: "center" });
    panel?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')?.focus({ preventScroll: true });
  }, [funnel]);
  return (
    <Panel id="events" title="Events" tabs={["Events", "Funnel"]} tab={funnel ? 1 : 0}
      onTab={(tab) => {
        if (funnel) setLast(funnel);
        onFunnel(tab ? last || stepsOf(props.primary) || "build" : undefined);
      }}>
      {funnel ? <Funnel key={funnel} {...props} steps={funnel === "build" ? "" : funnel} /> : children}
    </Panel>
  );
}

type ReportProps = Props & { steps: string };

function Funnel(props: ReportProps) {
  const { project, query, steps } = props;
  const [editing, setEditing] = useState(!steps);
  const primary = stepsOf(props.primary) === steps ? props.primary : undefined;
  const report = useQuery({
    queryKey: ["analytics-funnel", project, query, steps],
    queryFn: () => mod2.funnel(project, query, steps),
    enabled: !editing && !primary,
    retry: false,
    refetchInterval: 60_000,
  });
  if (editing) return <Editor {...props} done={() => setEditing(false)} />;
  const data = primary ?? report.data;
  const rows = data?.steps ?? [];
  const loading = !primary && report.isPending;
  const failed = !primary && report.isError;
  const starts = rows[0]?.sessions ?? 0;
  const end = rows.at(-1);
  return (
    <div className="p-4">
      <div className="flex items-start justify-between gap-3">
        <div role="status" className="min-w-0 text-[0.8125rem] text-ink-3">
          {loading ? "Counting visits…" : failed ? "Funnel unavailable" : starts && end ? (
            <>
              <strong className="block text-[1.125rem] font-[550] text-ink tnum">{pct(end.conversionRate, 1)} completed</strong>
              {int(end.sessions)} of {int(starts)} visits reached every step in order.
            </>
          ) : "No visits started this funnel. Check the first step, filters and dates."}
        </div>
        <Button type="button" onClick={() => setEditing(true)}>Edit steps</Button>
      </div>
      {loading ? <Skeleton className="mt-4 h-28" /> : failed ? (
        <div className="mt-3 space-y-3">
          <ProblemNote error={report.error} title="Couldn’t load this funnel" />
          <Button type="button" onClick={() => void report.refetch()}>Try again</Button>
        </div>
      ) : (
        <div className="mt-4">
          <div aria-hidden className="mb-1.5 flex gap-2 text-right text-[0.71875rem] text-ink-3">
            <span className="flex-1 text-left">Step</span>
            <span>Reached</span>
            <span className="w-14">Of start</span>
          </div>
          <ol aria-label="Funnel steps" className="space-y-3.5">
            {rows.map((step, i) => (
              <li key={i}>
                <div className="flex items-baseline gap-2 text-[0.84375rem]">
                  <span aria-hidden className="text-ink-3 tnum">{i + 1}</span>
                  <span className="min-w-0 flex-1 wrap-anywhere text-ink">{step.name.startsWith("page:/") && <span className="mr-1 text-ink-3">Page</span>}{labelOf(step.name)}</span>
                  <span className="font-[550] text-ink tnum">{int(step.sessions)}<span className="sr-only"> visits reached</span></span>
                  <span className="w-14 text-right text-[0.78125rem] text-ink-3 tnum">{starts ? pct(step.conversionRate, 1) : "–"}<span className="sr-only"> of starts</span></span>
                </div>
                <div aria-hidden className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-data-wash">
                  <div className="h-full rounded-full bg-data" style={{ width: `${step.conversionRate * 100}%` }} />
                </div>
                {step.observedSessions === 0 ? (
                  <p className="mt-1 text-[0.75rem] text-ink-2">No activity recorded for this step. Check the {step.name.startsWith("page:/") ? "path" : "event name and tracking"}, period and filters.</p>
                ) : !step.sessions ? (
                  <p className="mt-1 text-[0.75rem] text-ink-3 tnum">Recorded in {int(step.observedSessions)} visits outside this sequence.</p>
                ) : i > 0 && rows[i - 1].sessions > 0 && (
                  <p className="mt-1 text-[0.75rem] text-ink-3 tnum">{pct(step.stepRate, 1)} continued from step {i} · {int(step.dropped)} dropped off</p>
                )}
              </li>
            ))}
          </ol>
          <Config name={data?.name} steps={rows.map((step) => step.name)} />
        </div>
      )}
    </div>
  );
}

function Editor({ project, query, steps, pages, onFunnel, done }: ReportProps & { done: () => void }) {
  const [draft, setDraft] = useState(() => steps ? steps.split(",") : ["", ""]);
  const [typing, setTyping] = useState(false);
  // Load the longer list only while building. An exact name also works for
  // events outside the top 100 and for periods with no matching visits.
  const events = useQuery({
    queryKey: ["analytics-ev", project, query, 100],
    queryFn: () => mod2.events(project, query, 100),
    staleTime: 60_000,
    retry: false,
  });
  const paths = pages.map((p) => "page:" + p.value).filter(validFunnelStep);
  const names = (events.data?.events ?? []).map((e) => e.name).filter((name) => !name.startsWith("page:") && validFunnelStep(name));
  const choices = [...new Set([...paths, ...names, ...draft.map((v) => v.trim()).filter(validFunnelStep)])];
  const options = choices.map((value) => ({
    value,
    label: (
      <span className="flex max-w-[min(18rem,calc(100vw-5rem))] items-baseline gap-2" title={labelOf(value)}>
        <span className="shrink-0 text-xs text-ink-3">{value.startsWith("page:/") ? "Page" : "Event"}</span>
        <span className="truncate">{labelOf(value)}</span>
      </span>
    ),
  }));
  const suggestions = paths.length + names.length;
  const input = typing || (!events.isPending && !suggestions);
  const valid = draft.every(validFunnelStep);
  return (
    <form className="p-4" onSubmit={(e) => {
      e.preventDefault();
      if (!valid) return;
      const next = draft.map((name) => name.trim()).join(",");
      if (next === steps) done();
      else onFunnel(next);
    }}>
      <p className="text-[0.84375rem] text-ink-2">Choose pages or events in the order they should happen in one visit.</p>
      {query.page && <p className="mt-2 text-[0.8125rem] text-ink-3">The Page filter limits every step to one path. Use Entry page to follow visits across pages.</p>}
      {!events.isPending && !suggestions && <p className="mt-2 text-[0.8125rem] text-ink-3">
        {events.isError ? "Couldn’t load event suggestions." : "No pages or events found for this view."} Enter a path or event name, or change the filters.
      </p>}
      <div className="my-3 space-y-2">
        {draft.map((value, i) => {
          const label = `Page or event for step ${i + 1}`;
          const change = (v: string) => setDraft(draft.with(i, v));
          const invalid = value !== "" && !validFunnelStep(value);
          return (
            <div key={i}>
              <div className="flex items-center gap-1">
                <span aria-hidden className="w-5 shrink-0 text-[0.8125rem] text-ink-3 tnum">{i + 1}</span>
                {input ? (
                  <Input aria-label={label} value={labelOf(value)} onChange={(e) => {
                    const text = e.target.value.trimStart();
                    change(text.startsWith("/") ? "page:" + text : text);
                  }} className="min-w-0 flex-1 sm:text-sm" placeholder="/path or event name" aria-invalid={invalid} />
                ) : (
                  <Select aria-label={label} className="min-w-0 flex-1" value={value.trim()} onValueChange={change} options={options} disabled={events.isPending && !paths.length} placeholder={events.isPending && !paths.length ? "Loading…" : "Page or event"} />
                )}
                <Button type="button" size="icon" variant="ghost" aria-label={`Move step ${i + 1} up`} disabled={!i}
                  onClick={() => setDraft(draft.with(i - 1, value).with(i, draft[i - 1]))}><ArrowUp aria-hidden /></Button>
                {draft.length > 2 && <Button type="button" size="icon" variant="ghost" aria-label={`Remove step ${i + 1}`}
                  onClick={() => setDraft(draft.filter((_, k) => k !== i))}><X aria-hidden /></Button>}
              </div>
              {invalid && <p role="alert" className="mt-1 pl-6 text-xs text-danger">{value.startsWith("page:") ? "Use an exact path up to 115 bytes, starting with one slash. Leave out spaces, commas, queries and fragments." : "Use a custom event name up to 120 bytes without commas or control characters."}</p>}
            </div>
          );
        })}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="ghost" size="sm" disabled={draft.length >= MAX_FUNNEL_STEPS}
          onClick={() => setDraft([...draft, ""])}><Plus aria-hidden /> Add step</Button>
        {suggestions > 0 && <Button type="button" variant="ghost" size="sm" disabled={typing && draft.some((v) => v && !validFunnelStep(v))}
          onClick={() => setTyping(!typing)}>{typing ? "Choose from list" : "Type paths or names"}</Button>}
      </div>
      <div className="mt-4 flex justify-end gap-2 border-t border-rule pt-3">
        {steps && <Button type="button" variant="ghost" onClick={done}>Cancel</Button>}
        <Button type="submit" variant="primary" disabled={!valid}>Show funnel</Button>
      </div>
    </form>
  );
}
