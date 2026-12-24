import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { notOnBox } from "@/api/client";
import { mod2 } from "@/api/modules";
import { AppPicker, FilterChips, RangePicker } from "@/components/analytics-toolbar";
import { useAnalyticsView } from "@/components/analytics-view";
import { SetupDialog } from "@/components/analytics-setup";
import { WebVitals } from "@/components/analytics-vitals";
import { useTitle } from "@/components/favicon";
import { NotOnBox, Page, Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { MonitoringHeader } from "@/components/section-header";
import { Button } from "@/components/ui/button";
import type { AnalyticsSearch, Vital } from "@/routes/analytics-search";

/** Monitoring › Page speed: how fast pages load for real visitors (Web Vitals), by day and by page. */
export function PageSpeedPage({ project, search }: { project: string; search: AnalyticsSearch }) {
  useTitle(`${project} · Page speed`);
  const view = useAnalyticsView(project, search, "/projects/$project/monitoring/speed");
  const [guide, setGuide] = useState(false);
  const vitals = useQuery({ queryKey: ["analytics-vitals", project, view.query], queryFn: () => mod2.vitals(project, view.query), placeholderData: keepPreviousData, retry: false });
  const setup = useQuery({ queryKey: ["analytics-setup", project], queryFn: () => mod2.analyticsSetup(project), staleTime: Infinity, retry: false });
  if (vitals.isError && notOnBox(vitals.error)) return <NotOnBox what="Page speed" />;
  return (
    <Page wide>
      <MonitoringHeader project={project} actions={setup.data && <SetupDialog setup={setup.data} open={guide} onOpenChange={setGuide} />} />
      <div className="mt-5 flex flex-wrap items-center gap-2">
        {view.apps.length > 1 && <AppPicker apps={view.apps} app={search.app} onChange={(a) => view.go({ app: a })} />}
        <RangePicker per={view.per} from={search.from} to={search.to} onPeriod={view.onPeriod} onDays={view.onDays} />
      </div>
      {view.anyFilter && (
        <div className="mt-3">
          <FilterChips filters={view.filters} onRemove={(k) => view.setFilter(k, undefined)} onClear={view.clearFilters} />
        </div>
      )}
      {vitals.isPending && <Skeleton className="mt-6 h-96 rounded-[12px]" />}
      {vitals.isError && (
        <div className="mt-6 flex max-w-[46rem] flex-col items-start gap-3">
          <ProblemNote className="w-full" error={vitals.error} title="Couldn’t load page speed" />
          <Button size="md" onClick={() => void vitals.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {vitals.data && (
        <div className="mt-6">
          <WebVitals
            v={vitals.data}
            code={setup.data?.vitals}
            onSetup={setup.data ? () => setGuide(true) : undefined}
            vital={search.vital ?? "LCP"}
            onVital={(x: Vital) => view.go({ vital: x }, true)}
            selected={view.filters.page}
            onPage={view.toggle("page")}
            ignored={Object.keys(view.filters).some((k) => k !== "page")}
          />
        </div>
      )}
    </Page>
  );
}
