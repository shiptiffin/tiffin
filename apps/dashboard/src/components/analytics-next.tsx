import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, X } from "lucide-react";
import { useEffect, useState } from "react";
import { mod2, type AnalyticsNext, type AnalyticsQuery } from "@/api/modules";
import { CodeBox } from "@/components/analytics-kit";
import { Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { Button } from "@/components/ui/button";
import { Checkbox, Select } from "@/components/ui/choice";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { int, pct } from "@/lib/format";
import { MAX_NEXT_EVENTS, validNextStep, type AnalyticsSearch } from "@/routes/analytics-search";

type Props = {
  project: string;
  query: AnalyticsQuery;
  search: AnalyticsSearch;
  steps: string[];
  excluded: string[];
  onChange: (patch: Partial<AnalyticsSearch>) => void;
};

const label = (step: string) => step.startsWith("page:") ? step.slice(5) : step;
const visitCount = (n: number) => int(n) + (n === 1 ? " visit" : " visits");

export function NextAction({ step, onPick }: { step: string; onPick: (value: string) => void }) {
  const title = "What happened next after " + label(step) + "?";
  return (
    <Button type="button" size="icon" variant="ghost" aria-label={title} title={title}
      className="text-ink-3" onClick={() => onPick(step)}>
      <ArrowRight aria-hidden />
    </Button>
  );
}

export function focusJourney() {
  const title = document.getElementById("journey");
  title?.scrollIntoView({ block: "start" });
  title?.focus({ preventScroll: true });
}

/** One query on demand. An overview refresh must never show a previous origin's results here. */
export function Journey({ project, query, search, steps, excluded, onChange }: Props) {
  const { after, events } = search;
  const report = useQuery({
    queryKey: ["analytics-next", project, query, after, events],
    queryFn: ({ signal }) => mod2.next(project, query, after!, events, signal),
    enabled: !!after,
    refetchInterval: 60_000,
    retry: false,
  });
  useEffect(() => {
    if (window.location.hash === "#journey") focusJourney();
  }, []);
  const observed = report.data?.outcomes?.flatMap((row) => row.name ? [row.name] : []) ?? [];
  const choices = [...new Set([...steps, ...observed].filter((v) => validNextStep(v) && !excluded.includes(v)))];
  if (after && !choices.includes(after)) choices.unshift(after);
  if (!choices.length && !steps.length) return null;
  return (
    <section aria-labelledby="journey" className="mt-4 rounded-[12px] border border-rule-2 bg-paper-raised text-[0.8125rem] text-ink-3 shadow-[var(--top-light)]">
      <div className="flex flex-wrap items-center gap-x-6 gap-y-3 px-4 py-3">
        <div className="min-w-0 flex-[1_1_18rem]">
          <h2 id="journey" tabIndex={-1} className="scroll-mt-20 text-[0.9375rem] font-[550] text-ink lg:scroll-mt-8">What happened next?</h2>
          <p>See the next different page or event in the same visit.</p>
        </div>
        <OriginPicker key={after} after={after} choices={choices} excluded={excluded} onChange={onChange} />
      </div>
      {after && (
        <div className="border-t border-rule px-4 py-4">
          {query.page && <p className="mb-3 text-ink-2">This report ignores the Page filter so visits can continue across pages. Use Entry page to narrow where visits start.</p>}
          {report.isPending ? <Skeleton className="h-28" /> : report.isError ? (
            <div className="space-y-3">
              <ProblemNote error={report.error} title="Couldn’t load the next steps" />
              <Button type="button" onClick={() => void report.refetch()}>Try again</Button>
              {events && <Button type="button" variant="ghost" onClick={() => onChange({ events: undefined })}>Use all events</Button>}
            </div>
          ) : (
            <>
              <div className="grid gap-5 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)] lg:gap-8">
                <Results data={report.data} search={search} />
                <aside aria-label="Journey scope" className="min-w-0 space-y-3 border-t border-rule pt-4 lg:border-t-0 lg:border-l lg:pt-0 lg:pl-6">
                  <EventScope key={events} project={project} query={query} data={report.data} onChange={(v) => onChange({ events: v })} />
                  {!!report.data.reached && <Coverage data={report.data} />}
                  <details>
                    <summary className="cursor-pointer font-[550] text-ink-2 hover:text-ink">How visits are counted</summary>
                    <div className="mt-2 space-y-2">
                      <p>Only visits with a page view count. Each app is counted separately. We start at the first occurrence of the chosen step in this period.</p>
                      {!!report.data.withoutPage && <p>Excluded {int(report.data.withoutPage)} groups of actions that had no recorded page in this period.</p>}
                      <p>Recorded order can differ from click order. A missing next step can mean the visit is still open or tracking missed an action. It cannot show why a visitor stopped.</p>
                      {report.data.repeatCoverage && <p>{report.data.repeatCoverage}</p>}
                      {!!report.data.excludedEvents?.length && <p className="wrap-anywhere">Excluded by this project · {report.data.excludedEvents.join(", ")}</p>}
                    </div>
                  </details>
                </aside>
              </div>
              <details className="mt-4 border-t border-rule pt-3">
                <summary className="cursor-pointer font-[550] text-ink-2 hover:text-ink">View the same data as your agent</summary>
                <CodeBox className="mt-3" name="analytics_next" code={JSON.stringify(report.data, null, 2)} />
              </details>
            </>
          )}
        </div>
      )}
    </section>
  );
}

function OriginPicker({ after, choices, excluded, onChange }: Pick<Props, "excluded" | "onChange"> & { after?: string; choices: string[] }) {
  const [typing, setTyping] = useState(false);
  const [value, setValue] = useState("");
  const step = value.startsWith("/") ? "page:" + value : value;
  const valid = validNextStep(step) && !excluded.includes(step);
  if (typing) {
    return (
      <form className="min-w-0 flex-[1_1_19rem] sm:max-w-sm" onSubmit={(e) => {
        e.preventDefault();
        if (valid) { onChange({ after: step }); setTyping(false); }
      }}>
        <div className="flex items-center gap-1">
          <Input autoFocus aria-label="Exact path or event name" value={value} onChange={(e) => setValue(e.target.value)}
            placeholder="/pricing or Signup" aria-invalid={!!value && !valid} className="min-w-0 flex-1" />
          <Button type="submit" disabled={!valid}>Show</Button>
          <Button type="button" size="icon" variant="ghost" aria-label="Cancel" onClick={() => setTyping(false)}><X aria-hidden /></Button>
        </div>
        {value && !valid && <p role="alert" className="mt-1.5 text-danger">Use a public path or eligible event name. Leave out IDs, queries and private data.</p>}
      </form>
    );
  }
  const options = choices.map((value) => ({
    value,
    label: (
      <span className="flex max-w-[min(21rem,calc(100vw-5rem))] items-baseline gap-2" title={label(value)}>
        <span className="shrink-0 text-xs text-ink-3">{value.startsWith("page:") ? "Page" : "Event"}</span>
        <span className="truncate">{label(value)}</span>
      </span>
    ),
  }));
  options.push({ value: "@other", label: <span>Type another page or event…</span> });
  return (
    <div className="flex min-w-0 flex-[1_1_19rem] items-center gap-1 sm:max-w-sm">
      <Select aria-label="Starting page or event" options={options} placeholder="Choose a page or event" value={after ?? ""}
        onValueChange={(v) => v === "@other" ? setTyping(true) : onChange({ after: v })} />
      {after && <Button type="button" size="icon" variant="ghost" aria-label="Close journey" onClick={() => onChange({ after: undefined, events: undefined })}><X aria-hidden /></Button>}
    </div>
  );
}

function EventScope({ project, query, data, onChange }: { project: string; query: AnalyticsQuery; data: AnalyticsNext; onChange: (events?: string) => void }) {
  const [editing, setEditing] = useState(false);
  const selected = data.events ?? [];
  const [draft, setDraft] = useState<string[]>(selected);
  const scope = { ...query, page: undefined };
  const list = useQuery({
    queryKey: ["analytics-ev", project, scope, 100],
    queryFn: () => mod2.events(project, scope, 100),
    enabled: editing,
    staleTime: 60_000,
    retry: false,
  });
  const names = [...new Set([...selected, ...(list.data?.events ?? []).map((e) => e.name)])]
    .filter((v) => validNextStep(v) && !v.startsWith("page:") && !data.excludedEvents?.includes(v) && (v !== data.after || selected.includes(v)));
  return (
    <div>
      <h3 className="font-[550] text-ink">Steps included</h3>
      <p className="mt-1 wrap-anywhere">{selected.length ? "Pages and " + selected.join(", ") : "Pages and all eligible events"}</p>
      {!editing ? (
        <button type="button" className="mt-1 font-[550] text-ink-2 underline decoration-rule-3 underline-offset-4 hover:decoration-ink"
          onClick={() => { setDraft(selected); setEditing(true); }}>Choose events</button>
      ) : (
        <div className="mt-2">
          {list.isPending ? <Skeleton className="h-16" /> : list.isError ? <ProblemNote error={list.error} title="Couldn’t load event names" /> : !names.length ? (
            <p>No other eligible events found in this period.</p>
          ) : (
            <>
              <p>Pick up to {MAX_NEXT_EVENTS} events to follow. Every page still counts.</p>
              <div role="group" aria-label="Events to follow" className="mt-1 max-h-48 overflow-y-auto py-1 pl-1">
                {names.map((name) => (
                  <label key={name} className="flex min-h-7 cursor-pointer items-center gap-2 wrap-anywhere text-ink-2">
                    <Checkbox checked={draft.includes(name)} disabled={!draft.includes(name) && draft.length >= MAX_NEXT_EVENTS}
                      onCheckedChange={(checked) => setDraft(checked ? [...draft, name] : draft.filter((v) => v !== name))} />
                    {name}
                  </label>
                ))}
              </div>
            </>
          )}
          <div className="mt-2 flex flex-wrap gap-1">
            <Button type="button" size="sm" disabled={!draft.length || list.isPending || list.isError}
              onClick={() => { onChange(draft.join(",")); setEditing(false); }}>Apply</Button>
            {!!selected.length && <Button type="button" size="sm" onClick={() => { onChange(undefined); setEditing(false); }}>All events</Button>}
            <Button type="button" size="sm" variant="ghost" onClick={() => setEditing(false)}>Cancel</Button>
          </div>
        </div>
      )}
    </div>
  );
}

function Coverage({ data }: { data: AnalyticsNext }) {
  const { tagged, referred, unknown } = data.sources;
  return (
    <div className="border-y border-rule py-3">
      <h3 className="font-[550] text-ink">Source coverage</h3>
      <p className="mt-1 tnum">{int(tagged)} tagged · {int(referred)} referrer only · {int(unknown)} unknown</p>
      <p className="mt-1">Across the {visitCount(data.reached)} that reached this step. A tag alone cannot confirm an ad click.</p>
    </div>
  );
}

const limits: Record<string, string> = {
  other: "Other recorded steps",
  unclassified: "Unclassified step",
  ambiguous: "Order unclear",
  open: "Visit still open",
  truncated: "Visit cut short by the time window",
  none: "Nothing further recorded",
};

function Results({ data, search }: { data: AnalyticsNext; search: AnalyticsSearch }) {
  const { eligible, reached } = data;
  const rows = data.outcomes ?? [];
  const hasLinks = rows.some((row) => row.kind === "page" || row.kind === "event");
  return (
    <div className="min-w-0">
      <div role="status">
        <h3 className="wrap-anywhere font-[550] text-ink">{label(data.after)}</h3>
        <p className="mt-1 text-[1.0625rem] font-[550] text-ink tnum">{eligible ? <>{int(reached)} of {visitCount(eligible)} reached this step</> : "No eligible visits"}</p>
      </div>
      {!reached ? (
        <p className="mt-2">{eligible ? "Check that this step is recorded in the selected app and period." : "Try a longer period or remove a visit filter."}</p>
      ) : (
        <>
          <div className="mt-4 flex justify-between text-[0.75rem]"><span>Next different step</span><span>Visits</span></div>
          <ol aria-label="Next steps" className="mt-2.5 space-y-3">
            {rows.map(({ kind, name, sessions }) => {
              const observed = (kind === "page" || kind === "event") && !!name;
              return (
                <li key={kind + ":" + name}>
                  <div className="flex items-baseline gap-2">
                    {observed && validNextStep(name) ? (
                      <Link to="/projects/$project/analytics/funnels" params={{ project: data.project }}
                        search={{ ...search, page: undefined, funnel: data.after + "," + name, after: undefined, events: undefined }}
                        aria-label={`Check later reach of ${label(name)} in a funnel`}
                        className="min-w-0 wrap-anywhere text-ink hover:underline hover:decoration-rule-3 hover:underline-offset-4">
                        <span className="mr-1.5 text-xs text-ink-3">{kind === "page" ? "Page" : "Event"}</span>
                        {label(name)}<ArrowRight aria-hidden className="ml-1 inline size-3.5 text-ink-3" />
                      </Link>
                    ) : <span className="min-w-0 wrap-anywhere text-ink-2">{limits[kind] ?? "Unknown"}</span>}
                    <span className="ml-auto w-12 shrink-0 text-right font-[550] text-ink tnum">{int(sessions)}</span>
                    <span className="w-11 shrink-0 text-right text-xs tnum">{sessions && sessions / reached < 0.001 ? "<" + pct(0.001, 1) : pct(sessions / reached, 1)}</span>
                  </div>
                  <div aria-hidden className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-paper-sunk">
                    <div className={cn("h-full min-w-px rounded-full", observed ? "bg-data" : "bg-ink-4")} style={{ width: `${100 * sessions / reached}%` }} />
                  </div>
                </li>
              );
            })}
          </ol>
          {hasLinks && <p className="mt-4 text-xs">Select a step to see how many visits reached it at any later point, even with other steps in between.</p>}
        </>
      )}
    </div>
  );
}
