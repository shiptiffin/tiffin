// Experiments: questions asked of a site's visitors. The list says what is
// being tried and what was learned; an experiment's page gives the verdict
// first, then the versions, where they differed and the rounds before.
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronRight, FlaskConical } from "lucide-react";
import { ApiError, notOnBox } from "@/api/client";
import { mq, type Experiment, type ExperimentRound } from "@/api/modules";
import { CopyButton } from "@/components/copy";
import { Actions, DeleteExperiment, Progress, Steps, Versions } from "@/components/experiment-parts";
import { useTitle } from "@/components/favicon";
import { Facts, Group, StateLine } from "@/components/health-kit";
import { Crumbs, Empty, NotOnBox, Page, PageHeader, Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { cn } from "@/lib/cn";
import { day, detail, didWords, latest, liftWords, outcome, span, stillListed, summary } from "@/lib/experiments";
import { count } from "@/lib/format";
import { useMe } from "@/lib/me";

export function ExperimentsPage({ project }: { project: string }) {
  useTitle(`${project} · Experiments`);
  const list = useQuery(mq.experiments(project));
  if (list.isError && notOnBox(list.error)) return <NotOnBox what="Experiments" />;
  const all = list.data ?? [];
  const now = all.filter((e) => latest(e)?.state !== "closed");
  const learned = all.filter((e) => latest(e)?.state === "closed");
  return (
    <Page wide>
      <PageHeader eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params: { project } }]} />} title="Experiments" lede={all.length ? summary(all) : undefined} />
      {list.isPending && <Skeleton className="mt-8 h-40" />}
      {list.isError && <ProblemNote className="mt-8" error={list.error} />}
      {list.isSuccess && !all.length && <Nothing project={project} />}
      {now.length > 0 && (
        <Group label="Now" className="mt-8">
          <List project={project} rows={now} />
        </Group>
      )}
      {learned.length > 0 && (
        <Group label="What you learned" className={now.length ? undefined : "mt-8"}>
          <List project={project} rows={learned} />
        </Group>
      )}
    </Page>
  );
}

function Nothing({ project }: { project: string }) {
  const ask = `Look at how visitors use ${project} (tiffin analytics paths, journeys and funnel) and at tiffin experiments list. Suggest one experiment that this site has enough visitors to answer. Show me the idea and the estimate before you build it.`;
  return (
    <Empty className="mt-8" icon={<FlaskConical />} title="Nothing tried yet">
      Show visitors two versions of something and find out which one works better. Ask your coding agent for a first idea:
      <span className="mt-4 flex items-start gap-2 rounded-[8px] border border-rule-2 bg-paper-raised p-3 text-left text-[0.8125rem] text-ink-2">
        <span className="min-w-0 flex-1">{ask}</span>
        <CopyButton value={ask} label="Copy the question" />
      </span>
    </Empty>
  );
}

function List({ project, rows }: { project: string; rows: Experiment[] }) {
  return (
    <ul className="divide-y divide-rule border-y border-rule">
      {rows.map((e) => {
        const r = latest(e);
        return (
          <li key={e.key}>
            <Link
              to="/projects/$project/experiments/$key"
              params={{ project, key: e.key }}
              className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-6 gap-y-2 px-2 py-3.5 text-[0.875rem] transition-colors hover:bg-paper-hover sm:grid-cols-[minmax(0,1fr)_minmax(0,19rem)_auto]"
            >
              <span className="min-w-0 max-sm:col-start-1 max-sm:row-start-1">
                <span className="block text-ink">{r?.lesson || e.question}</span>
                {r?.lesson && <span className="mt-0.5 block text-[0.8125rem] text-ink-3">{e.question}</span>}
                {e.retry && <span className="mt-0.5 block text-[0.8125rem] text-warn-ink">Worth asking again. {e.retry}</span>}
              </span>
              {r && (
                <span className="min-w-0 max-sm:col-start-1 max-sm:row-start-2">
                  <span className={cn("block", r.state === "closed" ? "text-ink-2" : "font-[550] text-ink")}>{outcome(r)}</span>
                  <span className="mt-0.5 block text-[0.8125rem] text-ink-3">{r.state === "closed" ? day(r.decidedAt!) : r.state === "decided" ? "Remove the losing version, then finish it" : detail(r)}</span>
                  {r.state === "running" && <Progress r={r} className="mt-2" />}
                </span>
              )}
              <ChevronRight aria-hidden className="size-4 text-ink-4 max-sm:col-start-2 max-sm:row-start-1" />
            </Link>
          </li>
        );
      })}
    </ul>
  );
}

export function ExperimentPage({ project, k }: { project: string; k: string }) {
  const { can } = useMe();
  const q = useQuery(mq.experiment(project, k));
  const e = q.data;
  useTitle(`${project} · ${e?.question ?? "Experiment"}`);
  if (q.isError && notOnBox(q.error)) return <NotOnBox what="Experiments" />;
  const r = e && latest(e);
  const crumbs = <Crumbs items={[{ label: project, to: "/projects/$project", params: { project } }, { label: "Experiments", to: "/projects/$project/experiments", params: { project } }]} />;
  if (q.isError)
    return (
      <Page>
        <PageHeader eyebrow={crumbs} title="Experiment" />
        {q.error instanceof ApiError && q.error.status === 404 ? <p className="mt-6 text-[0.875rem] text-ink-3">There is no experiment with this name any more.</p> : <ProblemNote className="mt-8" error={q.error} />}
      </Page>
    );
  return (
    <Page>
      <PageHeader eyebrow={crumbs} title={e?.question ?? <Skeleton className="h-7 w-80 max-w-full" />} />
      {q.isPending && <Skeleton className="mt-8 h-60" />}
      {e && r && (
        <>
          <StateLine className="mt-5" danger={r.verdict === "broken"}>{outcome(r)}.</StateLine>
          <p className="mt-2 max-w-[42rem] text-[0.9375rem] leading-[1.45rem] text-ink-2">{detail(r)}</p>
          {r.state === "running" && <Progress r={r} className="mt-4 max-w-[30rem]" />}
          <p className="mt-3 max-w-[42rem] text-[0.875rem] text-ink-3">{what(e, r)}</p>
          {can("apply:reversible") && <Actions project={project} e={e} />}
          <Group label={r.verdict ? "What each version did" : "Versions"}>
            {r.change && <p className="mb-3 max-w-[42rem] text-[0.875rem] text-ink-2">{r.change}</p>}
            <Versions project={project} k={e.key} r={r} visits={stillListed(r)} />
          </Group>
          {r.verdict && !!r.steps?.length && (
            <Group label="Where they differed">
              <Steps r={r} />
            </Group>
          )}
          <Group label="About this round">
            <About e={e} r={r} />
          </Group>
          {(e.rounds?.length ?? 0) > 1 && (
            <Group label="Earlier rounds">
              <Earlier project={project} e={e} />
            </Group>
          )}
          {can("apply:irreversible") && r.state !== "running" && (
            <div className="mt-10 -ml-2">
              <DeleteExperiment project={project} e={e} />
            </div>
          )}
        </>
      )}
    </Page>
  );
}

/** What to do now, in the page's own words. */
function what(e: Experiment, r: ExperimentRound) {
  switch (r.state) {
    case "draft":
      return r.estimate?.possible ? "Everyone still gets the old version. Put the versions in your code, deploy, open each one below, then start." : "Try a goal closer to the change, a bolder change, or a page with more visitors.";
    case "running":
      return "Which version leads isn’t shown before the verdict: early leads are mostly chance.";
    case "decided":
      return "Keep the winner in your code, delete the other version, deploy, then finish.";
    case "closed":
      return [r.lesson, e.retry && `Worth asking again. ${e.retry}`].filter(Boolean).join(" ");
  }
}

function About({ e, r }: { e: Experiment; r: ExperimentRound }) {
  const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
  return (
    <Facts
      items={[
        ["Seen on", r.pages?.length ? r.pages.join(", ") : "Every page"],
        ["Goal", cap(didWords(r.goal))],
        !!r.guard && ["Must not drop", cap(didWords(r.guard))],
        ["Looking for", liftWords(r.lift)],
        !!r.startedAt && [r.verdict ? "Ran" : "Started", r.countedTo ? span(r.startedAt, r.countedTo) : day(r.startedAt)],
        !!r.mixed && ["Left out", `${count(r.mixed, "visitor")} who got two versions`],
        !!r.releases && ["Changed meanwhile", `${count(r.releases, "release")} went live, for every version alike`],
        ["Name in the code", <span className="ident">{e.key}</span>],
      ]}
    />
  );
}

function Earlier({ project, e }: { project: string; e: Experiment }) {
  return (
    <ul className="divide-y divide-rule border-y border-rule">
      {(e.rounds ?? []).slice(1).map((r) => (
        <li key={r.number}>
          <details className="group">
            <summary className="flex cursor-pointer list-none items-center justify-between gap-4 px-2 py-3 text-[0.875rem] transition-colors hover:bg-paper-hover [&::-webkit-details-marker]:hidden">
              <span className="min-w-0">
                <span className="text-ink">{outcome(r)}</span>
                <span className="text-ink-3"> · {r.startedAt && r.countedTo ? span(r.startedAt, r.countedTo) : `Round ${r.number}`}</span>
                {r.lesson && <span className="mt-0.5 block text-[0.8125rem] text-ink-3">{r.lesson}</span>}
              </span>
              <ChevronRight aria-hidden className="size-4 shrink-0 text-ink-4 transition-transform group-open:rotate-90" />
            </summary>
            <div className="px-2 pt-1 pb-5">
              <p className="mb-3 text-[0.875rem] text-ink-2">{r.why}</p>
              {r.change && <p className="mb-3 text-[0.875rem] text-ink-3">{r.change}</p>}
              <Versions project={project} k={e.key} r={r} />
            </div>
          </details>
        </li>
      ))}
    </ul>
  );
}
