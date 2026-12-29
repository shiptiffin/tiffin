import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import type { ReactNode } from "react";
import { notOnBox } from "@/api/client";
import { jq } from "@/api/jobs";
import { hooksQ, mailroomQ, mod2, mq } from "@/api/modules";
import { Skeleton } from "@/components/page";
import { cn } from "@/lib/cn";
import { count, int } from "@/lib/format";
import { undecided } from "@/lib/experiments";
import { projectHooks } from "@/lib/hooks";
import type { ProjectPage } from "@/lib/sections";

const calm = { retry: false, refetchOnWindowFocus: false, staleTime: 15_000 } as const;

/**
 * The first thing on a project's Overview: does anything need me today?
 * People waiting for a reply, open errors, emails the box stopped, jobs that gave up and webhooks
 * that never arrived, experiments with a verdict, each a link to where it’s handled; one quiet line when
 * there is none. A check that can't be read is named, never taken for "fine".
 * A failed deploy isn't repeated here: the project's status line says it.
 */
export function NeedsYou({ project }: { project: string }) {
  const issues = useQuery({ ...mq.issues(project, "unresolved"), ...calm });
  const desk = useQuery(mq.deskStatus);
  const tried = useQuery({ ...mq.experiments(project), ...calm });
  const room = useQuery({ ...mailroomQ.status(project), ...calm });
  const queues = useQuery({ ...jq.stats(project), ...calm, refetchInterval: 60_000 });
  const sources = useQuery({ ...hooksQ.sources, ...calm, refetchInterval: 60_000 });
  // A shared source counts every project's events, so this project's failures are asked for by name.
  const hooks = projectHooks(sources.data ?? [], project);
  const failed = useQueries({ queries: [...new Set(hooks.filter((h) => (h.source.counts?.failed ?? 0) > 0).map((h) => h.source.name))].map((name) => ({ ...hooksQ.events(name, "failed", project), ...calm })) });
  const today = useQuery({ queryKey: ["analytics", project, "today", "box"], queryFn: () => mod2.analytics(project, "today"), ...calm, refetchInterval: 60_000 });

  const waiting = (desk.data?.desks ?? []).reduce((n, d) => (d.project === project ? n + d.waiting : n), 0);
  const errors = issues.data?.length ?? 0;
  const jobs = (queues.data ?? []).reduce((n, s) => n + s.dead, 0);
  const verdicts = undecided(tried.data ?? []).length;
  const stopped = room.data?.on && (room.data.held || (room.data.paused && room.data.why)) ? 1 : 0; // by the box, not by hand
  const events = failed.reduce((n, f) => n + (f.data?.length ?? 0), 0);

  const rows: Array<{ n: number; words: ReactNode; does: string; to: ProjectPage }> = [
    { n: waiting, words: `${count(waiting, "person", "people")} waiting for a reply`, does: "Reply", to: "/projects/$project/front-desk" as ProjectPage },
    { n: errors, words: `${errors >= 200 ? "200+ open errors" : count(errors, "open error")}`, does: "See what broke", to: "/projects/$project/monitoring/errors" as ProjectPage },
    { n: stopped, words: "Your emails have stopped going out", does: "See why", to: "/projects/$project/mailroom" as ProjectPage },
    { n: jobs, words: `${count(jobs, "job")} gave up`, does: "Retry or discard", to: "/projects/$project/jobs/failed" as ProjectPage },
    { n: events, words: `${events >= 50 ? "50+ webhooks" : count(events, "webhook")} didn’t reach your app`, does: "Send again", to: "/projects/$project/webhooks" as ProjectPage },
    { n: verdicts, words: `${count(verdicts, "experiment has", "experiments have")} a verdict`, does: "See who won", to: "/projects/$project/experiments" as ProjectPage },
  ].filter((r) => r.n > 0);

  const checks = [
    { what: "errors", q: issues },
    { what: "conversations", q: desk },
    { what: "emails", q: room },
    { what: "jobs", q: queues },
    { what: "webhooks", q: sources },
    { what: "experiments", q: tried },
    ...failed.map((q) => ({ what: "webhooks", q })),
  ];
  const pending = checks.some((c) => c.q.isPending);
  const unread = [...new Set(checks.filter((c) => c.q.isError && !notOnBox(c.q.error)).map((c) => c.what))];
  const visitors = today.data?.totals.visitors;

  return (
    <section aria-labelledby="needs-h" className="mt-8 rounded-[12px] border border-rule-2 bg-paper-raised shadow-[var(--top-light)]">
      <div className="flex min-h-12 flex-wrap items-center justify-between gap-x-6 gap-y-1 px-4 py-2.5">
        <h2 id="needs-h" className="flex items-center gap-2.5 text-[0.875rem] font-[550] text-ink">
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full", rows.length ? "bg-warn" : pending || unread.length ? "bg-ink-4" : "bg-ok")} />
          {rows.length ? "Needs you" : pending ? "Checking what needs you" : unread.length ? "Nothing found that needs you" : "Nothing needs you right now"}
        </h2>
        {today.isPending ? (
          <Skeleton className="h-4 w-28" />
        ) : (
          visitors !== undefined && (
            <Link to="/projects/$project/analytics" params={{ project }} search={{ period: "today" }} className="text-[0.8125rem] text-ink-3 underline-offset-4 hover:text-ink hover:underline">
              {visitors === 0 ? "No visitors yet today" : <><span className="tnum">{int(visitors)}</span> {visitors === 1 ? "visitor" : "visitors"} today</>}
            </Link>
          )
        )}
      </div>
      {rows.length > 0 && (
        <ul className="divide-y divide-rule border-t border-rule">
          {rows.map((r) => (
            <li key={r.to}>
              <Link to={r.to} params={{ project }} className="flex items-center justify-between gap-4 px-4 py-2.5 text-[0.875rem] text-ink transition-colors hover:bg-paper-hover">
                <span className="min-w-0 tnum">{r.words}</span>
                <span className="inline-flex shrink-0 items-center gap-1 text-[0.8125rem] text-ink-3">
                  {r.does}
                  <ChevronRight aria-hidden className="size-3.5" />
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      {unread.length > 0 && <p className="border-t border-rule px-4 py-2.5 text-[0.8125rem] text-ink-3">Couldn’t check {unread.join(", ").replace(/, ([^,]*)$/, " or $1")} just now.</p>}
    </section>
  );
}
