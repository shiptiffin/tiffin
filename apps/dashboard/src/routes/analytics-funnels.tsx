import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { notOnBox } from "@/api/client";
import { mod2 } from "@/api/modules";
import { FunnelPanel } from "@/components/analytics-funnel";
import { AppPicker, FilterChips, FilterMenu, RangePicker } from "@/components/analytics-toolbar";
import { FilterDialog, useAnalyticsView } from "@/components/analytics-view";
import { useTitle } from "@/components/favicon";
import { NotOnBox, Page, Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { SectionHeader } from "@/components/section-header";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import type { AnalyticsSearch, FilterKey } from "@/routes/analytics-search";

/**
 * Analytics › Funnels: the steps of one funnel and how many visits reach
 * each. It opens on the project's primary funnel, or on an empty editor when
 * there is none; the steps in view are in the address (?funnel=…).
 */
export function FunnelsPage({ project, search }: { project: string; search: AnalyticsSearch }) {
  useTitle(`${project} · Funnels`);
  const view = useAnalyticsView(project, search, "/projects/$project/analytics/funnels");
  const [all, setAll] = useState<FilterKey | null>(null);
  const o = useQuery({ queryKey: ["analytics", project, view.query], queryFn: () => mod2.analyticsView(project, view.query, 50), refetchInterval: 60_000, placeholderData: keepPreviousData, retry: 1 });
  if (o.isError && notOnBox(o.error)) return <NotOnBox what="Funnels" />;
  const d = o.data;
  return (
    <Page wide>
      <SectionHeader
        project={project}
        section="analytics"
        actions={
          search.funnel !== "build" && d?.funnel ? (
            <Button size="lg" onClick={() => view.go({ funnel: "build" })}>
              New funnel
            </Button>
          ) : undefined
        }
      />
      <div className="mt-5 flex flex-wrap items-center gap-2">
        {view.apps.length > 1 && <AppPicker apps={view.apps} app={search.app} onChange={(a) => view.go({ app: a })} />}
        <RangePicker per={view.per} from={search.from} to={search.to} compare={view.compare} onPeriod={view.onPeriod} onDays={view.onDays} onCompare={view.onCompare} />
        <FilterMenu filters={view.filters} onPick={setAll} />
      </div>
      {view.anyFilter && (
        <div className="mt-3">
          <FilterChips filters={view.filters} onRemove={(k) => view.setFilter(k, undefined)} onClear={view.clearFilters} />
        </div>
      )}
      {o.isPending && <Skeleton className="mt-6 h-80 rounded-[12px]" />}
      {o.isError && (
        <div className="mt-6 flex max-w-[46rem] flex-col items-start gap-3">
          <ProblemNote className="w-full" error={o.error} title="Couldn’t load the funnel" />
          <Button size="md" onClick={() => void o.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {d && (
        <div className={cn("mt-6 max-w-[60rem] transition-opacity duration-200", o.isPlaceholderData && "opacity-60")} aria-busy={o.isFetching}>
          <FunnelPanel project={project} query={view.query} pages={d.pages ?? []} primary={d.funnel} funnel={search.funnel} onFunnel={(funnel) => view.go({ funnel })} />
        </div>
      )}
      <FilterDialog filter={all} onClose={() => setAll(null)} view={view} d={d} />
    </Page>
  );
}
