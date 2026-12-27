import { useNavigate } from "@tanstack/react-router";
import { SearchView, type SearchPart } from "@/components/analytics-search-view";
import { useTitle } from "@/components/favicon";
import { Page } from "@/components/page";
import { SectionHeader } from "@/components/section-header";
import { searchPageSearch, type AnalyticsSearch } from "@/routes/analytics-search";

const PAGES = {
  google: { to: "/projects/$project/search", title: "Search" },
  ai: { to: "/projects/$project/search/ai", title: "AI search" },
  indexing: { to: "/projects/$project/search/indexing", title: "Indexing" },
} as const;

/** Search: how people find the project through Google, through AI apps, and what search engines have read. */
export function SearchPage({ project, search, part }: { project: string; search: AnalyticsSearch; part: SearchPart }) {
  const { to, title } = PAGES[part];
  useTitle(`${project} · ${title}`);
  const navigate = useNavigate();
  const go = (patch: Partial<AnalyticsSearch>, replace = false) =>
    void navigate({ to, params: { project }, search: (prev: AnalyticsSearch) => searchPageSearch({ ...prev, ...patch }), replace, resetScroll: false } as never);
  return (
    <Page wide>
      <SectionHeader project={project} section="search" />
      <SearchView project={project} search={search} go={go} part={part} />
    </Page>
  );
}
