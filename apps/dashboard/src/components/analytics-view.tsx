import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Monitor, Smartphone, Tablet } from "lucide-react";
import type { ReactNode } from "react";
import type { AnalyticsCount, AnalyticsOverview, AnalyticsQuery } from "@/api/modules";
import { q as api } from "@/api/queries";
import { AllRows, isPath, shown, type Row } from "@/components/analytics-kit";
import { customPer, DAY, periods, type Per } from "@/components/analytics-toolbar";
import type { ProjectPage } from "@/lib/sections";
import { analyticsSearch, FILTERS, type AnalyticsSearch, type FilterKey } from "@/routes/analytics-search";

/**
 * What Traffic, Funnels and Page speed share: the days, app and filters in
 * the address, the question they ask the box, and changing them in place.
 */
export function useAnalyticsView(project: string, search: AnalyticsSearch, to: ProjectPage) {
  const navigate = useNavigate();
  const m = useQuery({ ...api.manifest(project), retry: false, staleTime: 60_000 });
  const custom = !!search.from;
  const preset = periods.find((x) => x.v === (search.period ?? "7d")) ?? periods[3];
  const per: Per = custom ? customPer(search.from!, search.to) : preset;
  const filters = Object.fromEntries(FILTERS.map((f) => [f.key, search[f.key]]).filter(([, v]) => v)) as Partial<Record<FilterKey, string>>;
  // Hours up to 92 days (the API's limit); days from two days up.
  const canChoose = per.ms > 2 * DAY && per.ms <= 92 * DAY;
  const interval: "hour" | "day" = per.ms <= 2 * DAY ? "hour" : !canChoose ? "day" : (search.interval ?? "day");
  const query: AnalyticsQuery = {
    ...(custom ? { from: search.from, to: search.to } : { period: preset.v as AnalyticsQuery["period"] }),
    app: search.app,
    interval,
    ...(filters as Partial<AnalyticsQuery>),
  };
  const go = (patch: Partial<AnalyticsSearch>, replace = false) =>
    void navigate({
      to,
      params: { project },
      search: (prev: AnalyticsSearch) => analyticsSearch({ ...prev, ...patch }),
      replace,
      resetScroll: false,
    } as never);
  const setFilter = (key: FilterKey, v: string | undefined) => go({ [key]: v } as Partial<AnalyticsSearch>);
  return {
    manifest: m.data?.manifest,
    apps: Object.keys(m.data?.manifest.apps ?? {}).sort(),
    custom,
    per,
    canChoose,
    interval,
    query,
    compare: search.compare !== "off",
    filters,
    anyFilter: Object.keys(filters).length > 0,
    go,
    setFilter,
    toggle: (key: FilterKey) => (v: string) => setFilter(key, filters[key] === v ? undefined : v),
    clearFilters: () => go(Object.fromEntries(FILTERS.map((f) => [f.key, undefined]))),
    onPeriod: (v: string) => go({ period: v, from: undefined, to: undefined, interval: undefined }),
    onDays: (from: string, to?: string) => go({ from, to, period: undefined, interval: undefined }),
    onCompare: (on: boolean) => go({ compare: on ? undefined : "off" }, true),
  };
}
export type AnalyticsView = ReturnType<typeof useAnalyticsView>;

const titles: Record<FilterKey, string> = {
  page: "Pages",
  entry: "Entry pages",
  exit: "Exit pages",
  source: "Referrers",
  utmSource: "UTM sources",
  utmMedium: "UTM mediums",
  utmCampaign: "UTM campaigns",
  country: "Countries",
  device: "Devices",
  browser: "Browsers",
  os: "Systems",
};

/** The report's rows for one filter. */
export function countsOf(d: AnalyticsOverview | undefined, key: FilterKey): AnalyticsCount[] {
  const lists: Record<FilterKey, AnalyticsCount[] | null | undefined> = {
    page: d?.pages,
    entry: d?.entryPages,
    exit: d?.exitPages,
    source: d?.sources,
    utmSource: d?.utmSources,
    utmMedium: d?.utmMediums,
    utmCampaign: d?.utmCampaigns,
    country: d?.countries,
    device: d?.devices,
    browser: d?.browsers,
    os: d?.os,
  };
  return lists[key] ?? [];
}

function iconFor(key: FilterKey, v: string): ReactNode {
  if (key === "country") return <span className="w-5 shrink-0 font-mono text-[0.6875rem] text-ink-2">{v}</span>;
  if (key === "device") {
    const I = v === "mobile" ? Smartphone : v === "tablet" ? Tablet : Monitor;
    return <I aria-hidden className="size-3.5 shrink-0 text-ink-3" />;
  }
  return undefined;
}

export const filterRow = (key: FilterKey, c: AnalyticsCount): Row => ({
  key: c.value,
  label: shown(key, c.value),
  title: shown(key, c.value),
  value: c.visitors,
  extra: c.pageviews,
  icon: iconFor(key, c.value),
});

/** Every value of one filter in a dialog, to pick one. */
export function FilterDialog({ filter, onClose, view, d, rows }: { filter: FilterKey | null; onClose: () => void; view: AnalyticsView; d: AnalyticsOverview | undefined; rows?: Row[] }) {
  if (!filter) return null;
  const name = FILTERS.find((f) => f.key === filter)!.name;
  return (
    <AllRows
      open
      onOpenChange={(x) => !x && onClose()}
      title={titles[filter]}
      name={name}
      rows={rows ?? countsOf(d, filter).map((c) => filterRow(filter, c))}
      total={d?.totals.visitors ?? 0}
      selected={view.filters[filter]}
      onSelect={view.toggle(filter)}
      mono={isPath(filter)}
      what={name.toLowerCase()}
      extraName={isPath(filter) ? (filter === "page" ? "Views" : "Visits") : undefined}
    />
  );
}
