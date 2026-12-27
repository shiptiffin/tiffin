import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { q } from "@/api/queries";
import { RevenueView, type RevenuePart } from "@/components/analytics-revenue";
import { useTitle } from "@/components/favicon";
import { Page } from "@/components/page";
import { SectionHeader } from "@/components/section-header";
import { fromSpec, specOf } from "@/lib/attribution";
import { analyticsSearch, type AnalyticsSearch } from "@/routes/analytics-search";

/** Revenue: what the project sells (Sales), and which sources, campaigns, pages and countries the payments came from. */
export function RevenuePage({ project, search, part }: { project: string; search: AnalyticsSearch; part: RevenuePart }) {
  useTitle(part === "sales" ? `${project} · Revenue` : `${project} · Where sales came from`);
  const navigate = useNavigate();
  const m = useQuery({ ...q.manifest(project), retry: false, staleTime: 5_000 });
  const go = (patch: Partial<AnalyticsSearch>, replace = false) =>
    void navigate({
      to: part === "sales" ? "/projects/$project/revenue" : "/projects/$project/revenue/sources",
      params: { project },
      search: (prev: AnalyticsSearch) => analyticsSearch({ ...prev, ...patch }),
      replace,
      resetScroll: false,
    } as never);
  return (
    <Page wide>
      <SectionHeader project={project} section="revenue" />
      <RevenueView project={project} attribution={m.data ? fromSpec(specOf(m.data.manifest)) : undefined} search={search} go={go} part={part} />
    </Page>
  );
}
