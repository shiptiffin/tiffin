// One visit, beside the list: where it came from, what it did page by page,
// and the same person's other visits.
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AlertCircle, ChevronDown, ChevronUp, FileText, MessageCircle, MousePointer2, PenLine, Star, X } from "lucide-react";
import { useEffect, useRef, type ReactNode } from "react";
import { mod2, type Visit, type VisitStep } from "@/api/modules";
import { countryName, visitLength } from "@/components/analytics-kit";
import { OUTCOME } from "@/components/journey-kit";
import { Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { cn } from "@/lib/cn";
import { count, countWords } from "@/lib/format";
import { money } from "@/lib/money";
import { useShortcut } from "@/lib/shortcuts";
import { clock, dayLabel, full, relative } from "@/lib/time";

const icon = "grid size-8 shrink-0 place-items-center rounded-[7px] text-ink-3 transition-colors hover:bg-paper-hover hover:text-ink disabled:pointer-events-none disabled:opacity-35 [&_svg]:size-4";

/** Who a visit was by, in a word or two. Empty when they aren't remembered. */
export function whoWords(v: Visit): string {
  if (!v.person) return "";
  if (!v.before) return "First visit";
  if (v.before.bought) return "Customer";
  if (v.before.signedUp) return "Has signed up";
  return v.before.visits ? `Visit ${v.before.visits + 1}` : "Been here before";
}

export const cameFrom = (v: Visit) => v.source || "Direct";

export function VisitPanel({ project, id, first, onClose, onStep, onOpen }: { project: string; id: string; first?: Visit; onClose: () => void; onStep: { prev?: () => void; next?: () => void }; onOpen: (id: string) => void }) {
  const heading = useRef<HTMLHeadingElement>(null);
  const q = useQuery({ queryKey: ["analytics", project, "visit", id], queryFn: () => mod2.visit(project, id), placeholderData: first });
  const v = q.data;
  const others = useQuery({ queryKey: ["analytics", project, "person", v?.person], queryFn: () => mod2.personVisits(project, v!.person!), enabled: !!v?.before });
  // Braces matter: focus returns a promise in newer browsers.
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, [id]);
  useShortcut("Escape", "Close the visit", onClose);
  useShortcut("j", "Next visit", () => onStep.next?.());
  useShortcut("k", "Previous visit", () => onStep.prev?.());
  const rest = (others.data?.visits ?? []).filter((x) => x.id !== id);

  return (
    <section
      aria-label="Visit"
      className="fixed inset-0 z-40 flex flex-col border-rule-2 bg-paper-raised sm:left-auto sm:w-[30rem] sm:border-l sm:shadow-overlay sm:animate-[sheet-from-right_var(--dur-tray)_var(--ease-tray)_both] lg:inset-y-2 lg:right-2 lg:rounded-r-[12px] xl:shadow-none"
    >
      <header className="border-b border-rule px-5 pt-3 pb-3.5">
        <div className="-mr-2 flex items-center gap-0.5">
          <button type="button" className={cn(icon, "-ml-2")} onClick={onStep.prev} disabled={!onStep.prev} aria-label="Previous visit" title="Previous (K)">
            <ChevronUp />
          </button>
          <button type="button" className={icon} onClick={onStep.next} disabled={!onStep.next} aria-label="Next visit" title="Next (J)">
            <ChevronDown />
          </button>
          <span className="flex-1" />
          <button type="button" className={icon} onClick={onClose} aria-label="Close" title="Close (Esc)">
            <X />
          </button>
        </div>
        <h2 ref={heading} tabIndex={-1} className="mt-1.5 flex items-center gap-2 text-[1.0625rem] font-[600] tracking-[-0.01em] text-ink outline-hidden">
          {v ? (
            <>
              <span aria-hidden className={cn("size-2.5 shrink-0 rounded-[3px]", OUTCOME[v.outcome].fill)} />
              {OUTCOME[v.outcome].word}
              {!!v.paid && <span className="text-ok">{money(v.paid, v.currency ?? "usd")}</span>}
            </>
          ) : (
            " "
          )}
        </h2>
        {v && (
          <p className="mt-0.5 text-[0.8125rem] text-ink-3 [overflow-wrap:anywhere]" title={full(v.startedAt)}>
            {[dayLabel(v.startedAt) + ", " + clock(v.startedAt), v.source ? `from ${v.source}` : "came directly", v.campaign && `ad or link “${v.campaign}”`, v.country && countryName(v.country), v.device, v.seconds > 0 && `${visitLength(v.seconds)} in view`].filter(Boolean).join(" · ")}
          </p>
        )}
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-5" tabIndex={0} role="group" aria-label="What happened">
        {q.isPending && <Skeleton className="h-40" />}
        {q.isError && <ProblemNote error={q.error} />}
        {q.isSuccess && !v && <p className="text-[0.875rem] text-ink-3">This visit is no longer kept.</p>}
        {v?.before && (
          <p className="mb-5 rounded-[8px] bg-paper-sunk px-3.5 py-2.5 text-[0.84375rem] leading-[1.3125rem] text-ink-2">
            {v.before.visits ? `Had been here ${v.before.visits === 1 ? "once" : count(v.before.visits, "time")} before, first ` : "Had been here before, first "}
            <span title={full(v.before.firstAt)}>{relative(v.before.firstAt)}</span>
            {v.before.bought ? ", and had bought." : v.before.signedUp ? ", and had signed up." : "."}
          </p>
        )}
        {v && <Timeline v={v} project={project} />}
        {rest.length > 0 && (
          <div className="mt-8">
            <h3 className="label">Their other visits</h3>
            <ul className="mt-2 divide-y divide-rule border-y border-rule">
              {rest.map((x) => (
                <li key={x.id}>
                  <button type="button" onClick={() => onOpen(x.id)} className="grid w-full grid-cols-[minmax(0,1fr)_auto] gap-x-4 px-2 py-2.5 text-left text-[0.84375rem] transition-colors hover:bg-paper-hover">
                    <span className="truncate text-ink">{x.landing}</span>
                    <span className={OUTCOME[x.outcome].text}>{OUTCOME[x.outcome].word}</span>
                    <span className="truncate text-xs text-ink-3">{[cameFrom(x), countWords(x.pages, "page")].join(" · ")}</span>
                    <span className="text-right text-xs text-ink-3" title={full(x.startedAt)}>{relative(x.startedAt)}</span>
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
    </section>
  );
}

/** The visit from top to bottom: each page, and under it what was done there. */
function Timeline({ v, project }: { v: Visit; project: string }) {
  return (
    <ol className="relative text-[0.84375rem] before:absolute before:top-2 before:bottom-2 before:left-[0.6875rem] before:w-px before:bg-rule-2">
      {(v.steps ?? []).map((s, i) => {
        const bad = s.kind === "error" || s.kind === "form_invalid" || s.rage;
        return (
          <li key={i} className={cn("relative grid grid-cols-[1.4375rem_minmax(0,1fr)_auto] items-start gap-x-3", s.kind === "page" ? "pt-4 pb-1.5 first:pt-0" : "py-1.5")}>
            <span aria-hidden className={cn("relative grid h-5 place-items-center bg-paper-raised [&_svg]:size-3.5", bad ? "text-danger" : s.kind === "page" ? "text-ink" : "text-ink-3")}>
              <Mark s={s} />
            </span>
            <span className={cn("leading-5 [overflow-wrap:anywhere]", s.shown ? "text-ink-3" : "text-ink-2")}>
              <Said s={s} project={project} />
            </span>
            <span className="text-xs leading-5 text-ink-3 tnum">{s.at ? visitLength(s.at) : "0s"}</span>
          </li>
        );
      })}
    </ol>
  );
}

function Mark({ s }: { s: VisitStep }) {
  switch (s.kind) {
    case "page":
      return <FileText />;
    case "click":
      return <MousePointer2 />;
    case "form_start":
    case "form_submit":
    case "form_invalid":
      return <PenLine />;
    case "error":
      return <AlertCircle />;
    case "question":
      return <MessageCircle />;
    default:
      return s.shown ? <span className="size-1.5 rounded-full bg-rule-3" /> : <Star />;
  }
}

function Said({ s, project }: { s: VisitStep; project: string }): ReactNode {
  switch (s.kind) {
    case "page":
      return (
        <>
          <span className="font-[550] text-ink">{s.page}</span>
          {(!!s.seconds || !!s.loads) && (
            <span className="block text-xs text-ink-3">
              {[s.seconds && `Read for ${visitLength(s.seconds)}${s.scroll ? `, down to ${s.scroll}%` : ""}`, s.loads && `loaded ${s.loads} times`].filter(Boolean).join(" · ")}
            </span>
          )}
        </>
      );
    case "click":
      return (
        <>
          Clicked “{s.text || s.to || "no words"}”{s.rage && <span className="text-danger"> again and again</span>}
        </>
      );
    case "form_start":
      return (
        <>
          Began the form “{s.text}”{s.field && ` at “${s.field}”`}
        </>
      );
    case "form_submit":
      return <>Sent the form “{s.text}”</>;
    case "form_invalid":
      return <span className="text-danger">The form “{s.text}” was missing something</span>;
    case "error":
      return <span className="text-danger">Error: {s.text}</span>;
    case "question":
      return (
        <>
          Asked the front desk{s.text ? ` about ${s.text}` : " a question"}
          {s.chat && (
            <>
              {". "}
              <Link to="/projects/$project/front-desk" params={{ project }} search={{ chat: s.chat }} className="text-brass-ink underline decoration-brass/40 underline-offset-[3px] hover:decoration-brass">
                Read it
              </Link>
            </>
          )}
        </>
      );
    default: {
      const props = Object.entries(s.props ?? {}).filter(([, x]) => x !== "" && x !== null && typeof x !== "object");
      return (
        <>
          <span className={cn(!s.shown && "font-[550] text-ink")}>{s.text}</span>
          {props.length > 0 && <span className="block text-xs text-ink-3">{props.map(([k, x]) => `${k}: ${String(x)}`).join(" · ")}</span>}
        </>
      );
    }
  }
}
