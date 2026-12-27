// Shared by the Journeys pages: how far visits got, in one bar, one colour
// and one word each, wherever it is shown.
import { cn } from "@/lib/cn";
import { int, pct } from "@/lib/format";
import { OUTCOMES, type JourneyOutcome } from "@/routes/journeys-search";

/** How many visits got how far (AnalyticsOutcomes, on every roll-up row). */
export type Outcomes = { bounced: number; left: number; goal: number; signedUp: number; bought: number };

export const outcomeCount = (o: Outcomes, k: JourneyOutcome) => (k === "signed_up" ? o.signedUp : o[k]);

export const OUTCOME: Record<JourneyOutcome, { word: string; means: string; fill: string; text: string }> = {
  bounced: { word: "Left at once", means: "Saw one page and did nothing on it", fill: "bg-rule-2", text: "text-ink-3" },
  left: { word: "Looked around", means: "Read on or clicked something, then left", fill: "bg-data/35", text: "text-ink-2" },
  goal: { word: "Reached goal", means: "Got to the end of the project’s funnel", fill: "bg-data", text: "text-ink" },
  signed_up: { word: "Signed up", means: "Made an account, subscribed or left their details", fill: "bg-brass", text: "font-[550] text-ink" },
  bought: { word: "Bought", means: "Paid", fill: "bg-ok", text: "font-[550] text-ok" },
};

/** One bar for a set of visits. `of` scales it against a bigger set: a row's bar is as long as its share. */
export function OutcomeBar({ o, visits, of = visits, className }: { o: Outcomes; visits: number; of?: number; className?: string }) {
  if (!visits) return null;
  return (
    <span aria-hidden className={cn("flex [:where(&)]:h-2 gap-px overflow-hidden rounded-full", className)} style={{ width: `${Math.max(2, (100 * visits) / (of || 1))}%` }}>
      {OUTCOMES.map((k) => {
        const n = outcomeCount(o, k);
        return n > 0 && <span key={k} className={cn("min-w-[3px]", OUTCOME[k].fill)} style={{ flexGrow: n }} />;
      })}
    </span>
  );
}

/** The bar's key, with the numbers: each part a button that narrows the visits below to it, when given onPick. */
export function OutcomeKey({ o, visits, goal, picked, onPick }: { o: Outcomes; visits: number; goal?: string; picked?: JourneyOutcome; onPick?: (k: JourneyOutcome | undefined) => void }) {
  const Part = onPick ? "button" : "div";
  return (
    <div className="mt-3 flex flex-wrap gap-x-1 gap-y-1">
      {OUTCOMES.map((k) => {
        const n = outcomeCount(o, k);
        if (k === "goal" && !n && !goal) return null;
        return (
          <Part
            key={k}
            {...(onPick && { type: "button" as const, onClick: () => onPick(picked === k ? undefined : k), "aria-pressed": picked === k })}
            title={k === "goal" && goal ? `Got to ${goalWords(goal)}` : OUTCOME[k].means}
            className={cn("flex min-w-[8.25rem] flex-1 flex-col items-start rounded-[8px] px-2.5 py-2 text-left transition-colors", onPick && "hover:bg-paper-hover", picked === k && "bg-paper-select hover:bg-paper-select")}
          >
            <span className="flex items-center gap-2 text-[0.8125rem] text-ink-2">
              <span aria-hidden className={cn("size-2.5 shrink-0 rounded-[3px]", OUTCOME[k].fill)} />
              {OUTCOME[k].word}
            </span>
            <span className="mt-1 text-[1.25rem] leading-6 text-ink tnum">
              {int(n)} <span className="text-[0.8125rem] text-ink-3">{visits ? pct(n / visits) : ""}</span>
            </span>
          </Part>
        );
      })}
    </div>
  );
}

/** "page:/download/" as "/download/"; an event keeps its name. */
export const goalWords = (goal: string) => goal.replace(/^page:/, "");
