import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { mq } from "@/api/modules";
import { Crumbs, PageHeader, Tabs } from "@/components/page";

/**
 * The head of a project section that has several views: the section's name
 * and its views as link tabs. Each view is a page of its own, so it can be
 * linked, opened in a new tab and kept when you switch projects.
 */
const SECTIONS = {
  analytics: {
    title: "Analytics",
    tabs: [
      { to: "/projects/$project/analytics", label: "Traffic", exact: true },
      { to: "/projects/$project/analytics/journeys", label: "Journeys" },
      { to: "/projects/$project/analytics/funnels", label: "Funnels" },
    ],
  },
  search: {
    title: "Search",
    tabs: [
      { to: "/projects/$project/search", label: "Google", exact: true },
      { to: "/projects/$project/search/ai", label: "AI" },
      { to: "/projects/$project/search/indexing", label: "Indexing" },
    ],
  },
  revenue: {
    title: "Revenue",
    tabs: [
      { to: "/projects/$project/revenue", label: "Sales", exact: true },
      { to: "/projects/$project/revenue/sources", label: "Where they came from" },
    ],
  },
  monitoring: {
    title: "Monitoring",
    tabs: [
      { to: "/projects/$project/monitoring", label: "Health", exact: true },
      { to: "/projects/$project/monitoring/errors", label: "Errors" },
      { to: "/projects/$project/monitoring/logs", label: "Logs" },
      { to: "/projects/$project/monitoring/requests", label: "Requests" },
      { to: "/projects/$project/monitoring/speed", label: "Page speed" },
      { to: "/projects/$project/monitoring/resources", label: "Resources" },
    ],
  },
} as const;

/** What follows you between a section's tabs: the days, the app and the filters; each page drops what it doesn't know. */
const KEPT = ["period", "from", "to", "compare", "range", "app", "page", "entry", "exit", "source", "utmSource", "utmMedium", "utmCampaign", "country", "device", "browser", "os"];
const keep = (prev: Record<string, unknown>) => Object.fromEntries(KEPT.filter((k) => prev[k] !== undefined).map((k) => [k, prev[k]]));

type Props = { project: string; actions?: ReactNode };

export function SectionHeader({ project, section, actions, counts }: Props & { section: keyof typeof SECTIONS; counts?: Record<string, number> }) {
  const s = SECTIONS[section];
  return (
    <PageHeader eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params: { project } }]} />} title={s.title} actions={actions}>
      <Tabs label={s.title} items={s.tabs.map((t) => ({ ...t, params: { project }, search: keep, count: counts?.[t.label] || undefined }))} />
    </PageHeader>
  );
}

/** Monitoring's head: the open errors are counted on their tab. */
export function MonitoringHeader({ project, actions }: Props) {
  const open = useQuery({ ...mq.issues(project, "unresolved"), retry: false });
  return <SectionHeader project={project} section="monitoring" actions={actions} counts={{ Errors: open.data?.length ?? 0 }} />;
}
