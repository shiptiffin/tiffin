import { useQuery } from "@tanstack/react-query";
import { Link, Navigate } from "@tanstack/react-router";
import { ArrowUpRight, LayoutGrid, List, Plus, Search } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { q } from "@/api/queries";
import type { BoxResources } from "@/api/client";
import { useTitle } from "@/components/favicon";
import { FirstSteps, NameAsk } from "@/components/name-ask";
import { Page, Skeleton, TitleCount } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { Button } from "@/components/ui/button";
import { RadioGroup, RadioItem, Select } from "@/components/ui/choice";
import { cn } from "@/lib/cn";
import { bytes, dec } from "@/lib/format";
import { toneClass, useProjectPulse } from "@/lib/pulse";
import { memWords, useBoxShares, type Shares } from "@/lib/usage";
import { useRecentProjects } from "@/lib/recent";
import { useProjectHome } from "@/lib/switch";
import { ProjectIcon } from "@/components/project-icon";
import { ProjectName, useProjectTitles } from "@/components/project-name";

/**
 * Home: your projects. One line about the box and one bar split by project,
 * then a card per project (icon, name, live address, one status line, its
 * parts, its share of the box) and New project. Sort, a list view and (with
 * many projects) search keep it usable at any size. An empty box gets the
 * first run.
 * Everything about the machine itself lives in Settings.
 */
export function HomePage() {
  useTitle("Projects");
  const projects = useQuery(q.projects);
  const changes = useQuery({ ...q.changes(), staleTime: 30_000 });
  const recent = useRecentProjects();
  const names = useMemo(() => (projects.data ?? []).map((p) => p.name), [projects.data]);
  const titleOf = useProjectTitles();
  const { res, shares } = useBoxShares();
  const [view, setView] = useStoredState<"grid" | "list">("tiffin.home-view", "grid");
  const [sort, setSort] = useStoredState<Sort>("tiffin.home-sort", "active");
  const [query, setQuery] = useState("");
  const [deployed, setDeployed] = useState(false);

  // Recently active: the newest change in each project, then the ones you opened last.
  const lastChange = useMemo(() => {
    const m = new Map<string, string>();
    for (const c of changes.data ?? []) if (!m.has(c.project)) m.set(c.project, c.at);
    return m;
  }, [changes.data]);
  const list = useMemo(() => {
    const find = query.trim().toLowerCase();
    const l = names.filter((n) => n.includes(find) || !!titleOf(n)?.toLowerCase().includes(find));
    if (sort === "name") return l.sort((a, b) => (titleOf(a) ?? a).localeCompare(titleOf(b) ?? b));
    if (sort === "size") return l.sort((a, b) => (shares?.projects[b] ?? 0) - (shares?.projects[a] ?? 0));
    const rank = (n: string) => lastChange.get(n) ?? "";
    return l.sort((a, b) => rank(b).localeCompare(rank(a)) || recent.indexOf(a) - recent.indexOf(b));
  }, [names, query, sort, shares, lastChange, recent, titleOf]);

  if (projects.isError) {
    return (
      <Page>
        <ProblemNote error={projects.error} title="Can’t read the box." />
      </Page>
    );
  }
  // An empty box has nothing to list: it opens on New project, which says so in its own heading.
  if (projects.data && names.length === 0) return <Navigate to="/new" replace />;

  return (
    <Page wide>
      <header className="flex items-end justify-between gap-4">
        <div className="min-w-0">
          <h1 className="title text-ink">
            Projects
            <TitleCount n={projects.data ? names.length : undefined} />
          </h1>
          <BoxStats res={res} shares={shares} />
        </div>
        <Button asChild variant="primary" size="lg">
          <Link to="/new">
            <Plus /> New project
          </Link>
        </Button>
      </header>

      {names.length === 1 ? <FirstSteps live={deployed} /> : deployed && <NameAsk />}

      {names.length > 0 && (
        <div className="mt-9 flex flex-wrap items-center gap-2">
          {names.length > 6 && (
            <label className="relative min-w-0 flex-1 basis-56">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-ink-3" />
              <input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="Find a project"
                aria-label="Find a project"
                className="h-8 w-full max-w-[18rem] rounded-[7px] border border-rule-2 bg-paper-raised pr-2 pl-8 text-[0.8125rem] text-ink outline-hidden placeholder:text-ink-4 focus-visible:border-brass"
              />
            </label>
          )}
          {query.trim() && list.length > 0 && (
            <span className="text-[0.8125rem] text-ink-3 tnum" role="status">
              {list.length} of {names.length}
            </span>
          )}
          <div className="ml-auto flex items-center gap-2">
            <Select
              size="sm"
              value={sort}
              onValueChange={(v) => setSort(v as Sort)}
              aria-label="Sort projects"
              className="w-44"
              options={[
                { value: "active", label: "Recently active" },
                { value: "name", label: "Name" },
                { value: "size", label: "Most resources" },
              ]}
            />
            <RadioGroup
              aria-label="View"
              orientation="horizontal"
              value={view}
              onValueChange={(v) => setView(v as typeof view)}
              className="flex rounded-[7px] border border-rule-2 bg-paper-raised p-0.5"
            >
              {(
                [
                  ["grid", <LayoutGrid key="g" />, "Cards"],
                  ["list", <List key="l" />, "List"],
                ] as const
              ).map(([v, icon, label]) => (
                <RadioItem
                  key={v}
                  value={v}
                  aria-label={label}
                  title={label}
                  className="grid size-7 place-items-center rounded-[5px] text-ink-3 data-[state=checked]:bg-paper-select data-[state=checked]:text-ink [&_svg]:size-3.5"
                >
                  {icon}
                </RadioItem>
              ))}
            </RadioGroup>
          </div>
        </div>
      )}

      {view === "list" ? (
        <ul className="mt-3 divide-y divide-rule border-y border-rule" aria-label="Projects">
          {list.map((p) => (
            <ProjectRow key={p} project={p} onLive={setDeployed} />
          ))}
        </ul>
      ) : (
        <ul className="mt-3 grid gap-3 sm:grid-cols-2 xl:grid-cols-3" aria-label="Projects">
          {projects.isPending
            ? [0, 1, 2].map((i) => (
                <li key={i}>
                  <Skeleton className="h-[176px] rounded-[12px]" />
                </li>
              ))
            : list.map((p) => <ProjectCard key={p} project={p} onLive={setDeployed} />)}
        </ul>
      )}
      {query && list.length === 0 && <p className="mt-4 text-sm text-ink-3">No project called that.</p>}
    </Page>
  );
}

type Sort = "active" | "name" | "size";

/** A small preference kept in this browser (view, sort). */
function useStoredState<T extends string>(key: string, initial: T): [T, (v: T) => void] {
  const [v, setV] = useState<T>(() => {
    try {
      return (localStorage.getItem(key) as T | null) ?? initial;
    } catch {
      return initial;
    }
  });
  return [
    v,
    (next: T) => {
      setV(next);
      try {
        localStorage.setItem(key, next);
      } catch {
        /* private window: for this page only */
      }
    },
  ];
}

/** "Your box is about two-fifths full. Room for about four more apps." and the bar. */
/**
 * The box in three quiet numbers under the title, linking to Usage. They
 * only take a colour when one is running short: the projects are the page.
 */
function BoxStats({ res, shares }: { res?: BoxResources; shares?: Shares }) {
  if (!res || !shares) return <p className="mt-1 h-5" aria-hidden />;
  const disk = res.disks.data;
  const tone = (f: number) => (f >= 0.95 ? "text-danger" : f >= 0.85 ? "text-warn-ink" : "text-ink-2");
  const stats = [
    { label: "Memory", value: `${memWords(shares.usedMB)} of ${memWords(shares.totalMB)}`, f: shares.full },
    { label: "CPU", value: `${dec(res.cpu.usedPercent, 0)}%`, f: res.cpu.usedPercent / 100 },
    ...(disk?.totalBytes ? [{ label: "Disk", value: `${bytes(disk.usedBytes)} of ${bytes(disk.totalBytes, 0)}`, f: disk.usedBytes / disk.totalBytes }] : []),
  ];
  return (
    <Link to="/usage" aria-label="Usage" className="group mt-1 flex flex-wrap gap-x-4 gap-y-0.5 text-[0.8125rem] text-ink-3">
      {stats.map((x) => (
        <span key={x.label}>
          {x.label} <span className={cn("tnum group-hover:text-ink", tone(x.f))}>{x.value}</span>
        </span>
      ))}
    </Link>
  );
}

/** The app's og:image, when the box has one for this project; nothing otherwise. */
function usePreview(project: string, live: boolean) {
  const r = useQuery({
    queryKey: ["project-preview", project],
    queryFn: async () => {
      const url = `/v1/projects/${encodeURIComponent(project)}/preview`;
      const res = await fetch(url, { method: "HEAD", credentials: "same-origin" });
      return res.ok ? url : null;
    },
    enabled: live,
    staleTime: 10 * 60_000,
    retry: false,
    refetchOnWindowFocus: false,
  });
  return r.data ?? undefined;
}

function Status({ project, pulse }: { project: string; pulse: ReturnType<typeof useProjectPulse> }) {
  if (pulse.loading) return <Skeleton className="h-4 w-40" />;
  const action = "relative z-10 shrink-0 font-[550] text-ink underline decoration-rule-3 underline-offset-4 hover:decoration-ink";
  return (
    <>
      {pulse.tone === "busy" ? <span className="spinner text-brass-ink" aria-hidden /> : <span className={cn("size-2 shrink-0 rounded-full", toneClass[pulse.tone])} aria-hidden />}
      <span className={cn("min-w-0", pulse.tone === "bad" ? "text-danger [overflow-wrap:anywhere]" : "truncate")}>
        {pulse.words}
        {pulse.why?.impact && <span className="block text-[0.8125rem] text-ink-2">{pulse.why.impact}</span>}
      </span>
      {pulse.why?.deploy ? (
        <Link to="/projects/$project/apps/$app/deploys/$id" params={{ project, app: pulse.why.app, id: pulse.why.deploy }} className={action}>
          View deploy
        </Link>
      ) : pulse.why ? (
        <Link to="/projects/$project/apps/$app" params={{ project, app: pulse.why.app }} className={action}>
          Check app
        </Link>
      ) : pulse.tone === "bad" ? <Link to="/status" className={action}>View health</Link> : null}
      {pulse.retry && (
        <button type="button" onClick={pulse.retry} className="relative z-10 shrink-0 font-[550] text-ink underline decoration-rule-3 underline-offset-4 hover:decoration-ink">
          Retry
        </button>
      )}
      {pulse.wake && (
        <button type="button" onClick={pulse.wake} className="relative z-10 shrink-0 font-[550] text-ink underline decoration-rule-3 underline-offset-4 hover:decoration-ink">
          Wake
        </button>
      )}
    </>
  );
}

const host = (url: string) => url.replace(/^https?:\/\//, "").replace(/:\d+$/, "");

/**
 * Whether an element is on screen (or nearly): a card out of view keeps what
 * it read but stops polling, so a box with many projects asks for little.
 */
function useOnScreen<T extends Element>() {
  const ref = useRef<T>(null);
  const [on, setOn] = useState(true);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(([e]) => setOn(e.isIntersecting), { rootMargin: "200px 0px" });
    io.observe(el);
    return () => io.disconnect();
  }, []);
  return [ref, on] as const;
}

type CardProps = { project: string; onLive: (ready: boolean) => void };

// Reuse the card's production deploy check, including when the list is
// off-screen. A project record or a preview alone is not a successful deploy.
function useCardPulse(project: string, onScreen: boolean, onLive: CardProps["onLive"]) {
  const pulse = useProjectPulse(project, onScreen);
  useEffect(() => {
    if (pulse.hasLive) onLive(true);
  }, [onLive, pulse.hasLive]);
  return pulse;
}

function ProjectCard({ project, onLive }: CardProps) {
  const [ref, onScreen] = useOnScreen<HTMLLIElement>();
  const pulse = useCardPulse(project, onScreen, onLive);
  const preview = usePreview(project, pulse.tone === "ok" && !!pulse.url);
  const home = useProjectHome(project);
  const title = useProjectTitles()(project);
  return (
    <li
      ref={ref}
      className="group relative flex min-h-[176px] flex-col overflow-hidden rounded-[12px] border border-rule-2 bg-paper-raised shadow-[var(--top-light)] transition-[border-color,box-shadow] duration-[var(--dur-state)] hover:border-rule-3 hover:shadow-raised"
    >
      {preview && <img src={preview} alt="" className="aspect-[1200/630] w-full border-b border-rule object-cover" loading="lazy" />}
      <div className="flex flex-1 flex-col p-4 pb-3.5">
        <div className="flex items-center gap-2.5">
          <ProjectIcon project={project} size={24} />
          <h2 className="min-w-0 truncate text-[1.0625rem] leading-6 font-[550] tracking-[-0.01em] text-ink">
            <Link to={home.to} params={home.params} className="outline-hidden after:absolute after:inset-0 after:rounded-[12px] focus-visible:after:shadow-[0_0_0_2px_var(--brass)]">
              <ProjectName name={project} title={title} />
            </Link>
          </h2>
        </div>
        <div className="mt-1 min-h-5 pl-[34px] text-[0.8125rem]">
          {pulse.url ? (
            <a href={pulse.url} target="_blank" rel="noopener noreferrer" className="ident relative z-10 inline-flex max-w-full items-center gap-1 text-[0.75rem] text-ink-3 hover:text-brass-ink">
              <span className="truncate">{host(pulse.url)}</span>
              <ArrowUpRight className="size-3 shrink-0" />
            </a>
          ) : (
            <span className="text-ink-3">{pulse.loading ? " " : "No address yet"}</span>
          )}
        </div>
        <div className="mt-4 flex min-h-5 items-center gap-2 text-[0.875rem] text-ink-2">
          <Status project={project} pulse={pulse} />
        </div>
      </div>
    </li>
  );
}

/** One project as a list row, for boxes with many projects. */
function ProjectRow({ project, onLive }: CardProps) {
  const [ref, onScreen] = useOnScreen<HTMLLIElement>();
  const pulse = useCardPulse(project, onScreen, onLive);
  const home = useProjectHome(project);
  const title = useProjectTitles()(project);
  return (
    <li
      ref={ref}
      className="relative grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 py-3 transition-colors hover:bg-paper-hover sm:grid-cols-[minmax(0,14rem)_minmax(0,1fr)] sm:px-2"
    >
      <span className="flex min-w-0 items-center gap-2.5">
        <ProjectIcon project={project} size={20} />
        <Link to={home.to} params={home.params} className="min-w-0 text-[0.9375rem] font-[550] text-ink outline-hidden after:absolute after:inset-0 focus-visible:underline">
          <ProjectName name={project} title={title} />
        </Link>
      </span>
      <span className="col-span-2 row-start-2 flex min-w-0 items-center gap-2 text-[0.8125rem] text-ink-2 sm:col-span-1 sm:row-start-auto">
        <Status project={project} pulse={pulse} />
      </span>
    </li>
  );
}

