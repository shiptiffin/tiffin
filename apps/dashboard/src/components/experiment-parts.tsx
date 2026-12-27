import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowUpRight } from "lucide-react";
import { useState, type ReactNode } from "react";
import { mod2, type Experiment, type ExperimentRound } from "@/api/modules";
import { ProblemNote } from "@/components/problem";
import { toast } from "@/components/toast";
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogDescription } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Label } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { changeWords, didWords, latest, progress, rangeWords, versionsOf } from "@/lib/experiments";
import { int, pct } from "@/lib/format";

/** Today's version is grey: the colours are for what is tried. */
const FILL = ["bg-ink-4", "bg-data", "bg-data-2", "bg-chart-3", "bg-chart-4"];
const link = "text-brass-ink underline decoration-brass/40 underline-offset-[3px] hover:decoration-brass";

/** How many came, of how many it takes. */
export function Progress({ r, className }: { r: ExperimentRound; className?: string }) {
  const p = progress(r);
  return (
    <div className={cn("h-1.5 overflow-hidden rounded-full bg-paper-sunk", className)} role="img" aria-label={`${int(p.seen)} of about ${int(p.needed)} visitors`}>
      <div className="h-full rounded-full bg-data" style={{ width: `${Math.max(p.seen ? 2 : 0, p.share * 100)}%` }} />
    </div>
  );
}

/** A round's versions: what each one is, how to see it, and with the verdict what came of it. */
export function Versions({ project, k, r, visits }: { project: string; k: string; r: ExperimentRound; /** Their single visits can still be opened. */ visits?: boolean }) {
  const decided = !!r.verdict;
  return (
    <ul className="divide-y divide-rule border-y border-rule">
      {versionsOf(r).map((v, i) => {
        const goal = v.results?.find((x) => x.kind === "goal");
        const guard = v.results?.find((x) => x.kind === "guard");
        return (
          <li key={v.key} className="grid gap-x-8 gap-y-2 px-2 py-3.5 text-[0.875rem] sm:grid-cols-[minmax(0,1fr)_minmax(0,17rem)]">
            <div className="min-w-0">
              <p className="flex items-baseline gap-2.5 text-ink">
                <span aria-hidden className={cn("size-2.5 shrink-0 rounded-[3px]", FILL[i])} />
                <span className="min-w-0 [overflow-wrap:anywhere]">{v.name}</span>
              </p>
              <p className="mt-1 flex flex-wrap gap-x-3 gap-y-1 pl-5 text-[0.8125rem] text-ink-3">
                <span>{i === 0 ? "As it was" : "New"}</span>
                {decided && r.winner === v.key && <span className="font-[550] text-ink">{r.state === "closed" ? "Kept" : "Everyone gets this now"}</span>}
                {v.look && (
                  <a href={v.look} target="_blank" rel="noreferrer" className={cn(link, "inline-flex items-center gap-0.5")}>
                    Open the page<span className="sr-only"> with “{v.name}”</span>
                    <ArrowUpRight aria-hidden className="size-3.5" />
                  </a>
                )}
                {visits && v.visitors > 0 && (
                  <Link to="/projects/$project/analytics/journeys" params={{ project }} search={{ period: "30d", version: `${k}:${v.key}` }} className={link}>
                    See visits<span className="sr-only"> with “{v.name}”</span>
                  </Link>
                )}
              </p>
            </div>
            <div className="pl-5 text-[0.8125rem] text-ink-3 sm:pl-0 sm:text-right">
              {goal ? (
                <>
                  <p className="text-[0.875rem] text-ink">
                    <span className="font-[550] tnum">{pct(goal.rate, goal.rate < 0.1 ? 1 : 0)}</span> of <span className="tnum">{int(v.visitors)}</span> {didWords(goal.measure)}
                  </p>
                  {goal.change !== undefined && (
                    <p className="mt-0.5 tnum">
                      {changeWords(goal.change)}
                      {goal.low !== undefined && goal.high !== undefined && `, ${rangeWords(goal.low, goal.high)}`}
                    </p>
                  )}
                  {guard && (
                    <p className="mt-0.5 tnum">
                      {pct(guard.rate, guard.rate < 0.1 ? 1 : 0)} {didWords(guard.measure)}
                    </p>
                  )}
                </>
              ) : (
                r.state === "running" && <p className="tnum">{int(v.visitors)} visitors so far</p>
              )}
            </div>
          </li>
        );
      })}
    </ul>
  );
}

/** How far each version's visitors got, step by step: where the difference comes from. */
export function Steps({ r }: { r: ExperimentRound }) {
  const versions = versionsOf(r);
  const names = [...(r.steps ?? []), r.goal, ...(r.guard ? [r.guard] : [])];
  const rate = (i: number, m: string) => versions[i].results?.find((x) => x.measure === m)?.rate ?? 0;
  const most = Math.max(0.01, ...names.flatMap((m) => versions.map((_, i) => rate(i, m))));
  return (
    <ul className="divide-y divide-rule border-y border-rule">
      {names.map((m) => (
        <li key={m} className="grid items-center gap-x-6 gap-y-2 px-2 py-3 text-[0.875rem] sm:grid-cols-[14rem_minmax(0,1fr)]">
          <span className="min-w-0 [overflow-wrap:anywhere] text-ink first-letter:uppercase">{didWords(m)}</span>
          <span className="grid gap-1.5">
            {versions.map((v, i) => (
              <span key={v.key} className="grid grid-cols-[minmax(0,1fr)_3.5rem] items-center gap-3">
                <span aria-hidden className="h-2.5">
                  <span className={cn("block h-full min-w-0.5 rounded-r-[3px]", FILL[i])} style={{ width: `${(100 * rate(i, m)) / most}%` }} />
                </span>
                <span className="text-right text-[0.8125rem] text-ink-2 tnum">
                  <span className="sr-only">{v.name}: </span>
                  {pct(rate(i, m), rate(i, m) < 0.1 ? 1 : 0)}
                </span>
              </span>
            ))}
          </span>
        </li>
      ))}
    </ul>
  );
}

const area =
  "mt-1.5 block w-full resize-y rounded-md border border-rule bg-paper px-3 py-2 text-base text-ink transition-[border-color,box-shadow] outline-hidden placeholder:text-ink-4 hover:border-rule-2 focus-visible:border-brass focus-visible:shadow-[0_0_0_3px_var(--brass-wash)]";

/** What a person can do with an experiment now. */
export function Actions({ project, e }: { project: string; e: Experiment }) {
  const qc = useQueryClient();
  const [asking, setAsking] = useState<"stop" | "finish" | null>(null);
  const r = latest(e);
  const settle = (n: Experiment) => {
    qc.setQueryData(["experiments", project, e.key], n);
    void qc.invalidateQueries({ queryKey: ["experiments", project], exact: true });
  };
  const start = useMutation({
    mutationFn: () => mod2.startExperiment(project, e.key),
    onSuccess: (n) => {
      settle(n);
      toast({ title: "Started. Visitors get one of the versions from now on." });
    },
  });
  if (!r || r.state === "closed" || (r.state === "draft" && !r.estimate?.possible)) return null;
  return (
    <div className="mt-6">
      {r.state === "draft" && (
        <Button variant="primary" disabled={start.isPending} onClick={() => start.mutate()}>
          {start.isPending ? "Starting…" : "Start"}
        </Button>
      )}
      {r.state === "running" && (
        <Button size="sm" onClick={() => setAsking("stop")}>
          Stop it
        </Button>
      )}
      {r.state === "decided" && (
        <Button variant="primary" onClick={() => setAsking("finish")}>
          Finish
        </Button>
      )}
      {start.isError && <ProblemNote className="mt-4" error={start.error} />}
      {asking === "stop" && (
        <Say
          title="Stop without an answer?"
          about="Everyone gets the old version again. Do this when something is wrong with the experiment, not because one version seems ahead."
          label="What was wrong"
          min={5}
          max={500}
          button="Stop it"
          run={(why) => mod2.stopExperiment(project, e.key, why)}
          onDone={settle}
          onClose={() => setAsking(null)}
        />
      )}
      {asking === "finish" && (
        <Say
          title="Finish this round"
          about="First keep the winner in your code, delete the other version and deploy: visitors get no version from the box after this."
          label="What did you learn about your visitors?"
          placeholder="People go on when they know what it costs."
          min={10}
          max={300}
          button="Finish"
          run={(lesson) => mod2.finishExperiment(project, e.key, lesson)}
          onDone={settle}
          onClose={() => setAsking(null)}
        />
      )}
    </div>
  );
}

/** A dialog that asks for one sentence. */
function Say(p: { title: string; about: ReactNode; label: string; placeholder?: string; min: number; max: number; button: string; run: (s: string) => Promise<Experiment>; onDone: (e: Experiment) => void; onClose: () => void }) {
  const [text, setText] = useState("");
  const m = useMutation({
    mutationFn: () => p.run(text.trim()),
    onSuccess: (e) => {
      p.onDone(e);
      p.onClose();
    },
  });
  return (
    <Dialog open onOpenChange={(o) => !o && p.onClose()}>
      <DialogContent className="max-w-md">
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            m.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>{p.title}</DialogTitle>
            <DialogDescription>{p.about}</DialogDescription>
          </DialogHeader>
          <DialogBody>
            <Label htmlFor="say">{p.label}</Label>
            <textarea id="say" autoFocus rows={3} maxLength={p.max} placeholder={p.placeholder} value={text} onChange={(ev) => setText(ev.target.value)} className={area} />
            {m.isError && <ProblemNote className="mt-3" error={m.error} />}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={p.onClose}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={m.isPending || text.trim().length < p.min}>
              {p.button}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Deleting takes the verdicts and lessons with it. */
export function DeleteExperiment({ project, e }: { project: string; e: Experiment }) {
  const [open, setOpen] = useState(false);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const m = useMutation({
    mutationFn: () => mod2.deleteExperiment(project, e.key),
    onSuccess: async () => {
      await navigate({ to: "/projects/$project/experiments", params: { project } });
      qc.removeQueries({ queryKey: ["experiments", project, e.key] });
      void qc.invalidateQueries({ queryKey: ["experiments", project] });
    },
  });
  const answered = (e.rounds ?? []).filter((r) => r.verdict).length;
  return (
    <AlertDialog open={open} onOpenChange={setOpen}>
      <Button size="sm" variant="ghost" onClick={() => setOpen(true)}>
        Delete experiment
      </Button>
      <AlertDialogContent tone="danger" className="max-w-md">
        <AlertDialogHeader>
          <AlertDialogTitle>Delete this experiment?</AlertDialogTitle>
          <AlertDialogDescription>{answered ? "Its verdicts and what you learned are gone for good." : "Nothing has been learned from it yet."}</AlertDialogDescription>
          {m.isError && <ProblemNote className="mt-3" error={m.error} />}
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel asChild>
            <Button variant="ghost">Keep it</Button>
          </AlertDialogCancel>
          <Button variant="danger" disabled={m.isPending} onClick={() => m.mutate()}>
            Delete
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
