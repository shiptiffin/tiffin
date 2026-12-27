// The Analytics, Search, Revenue and Page speed pages' URL, kept out of the page's own chunk so the router
// can read it without loading the page.

export const FILTERS = [
  { key: "page", name: "Page" },
  { key: "entry", name: "Entry page" },
  { key: "exit", name: "Exit page" },
  { key: "source", name: "Referrer" },
  { key: "utmSource", name: "UTM source" },
  { key: "utmMedium", name: "UTM medium" },
  { key: "utmCampaign", name: "UTM campaign" },
  { key: "country", name: "Country" },
  { key: "device", name: "Device" },
  { key: "browser", name: "Browser" },
  { key: "os", name: "System" },
] as const;
export type FilterKey = (typeof FILTERS)[number]["key"];
export type Metric = "visitors" | "pageviews" | "bounce" | "duration";
export const VITALS = ["LCP", "INP", "CLS", "FCP", "TTFB"] as const;
export type Vital = (typeof VITALS)[number];
export const PERIODS = ["today", "yesterday", "24h", "7d", "30d", "90d", "12mo"] as const;
/** Search's periods are whole weeks (Google's numbers by weekday line up): 28 days and 13 weeks for 30 and 90. */
const SEARCH_ONLY = ["28d", "91d"];
export type AnalyticsSearch = {
  period?: string;
  from?: string;
  to?: string;
  app?: string;
  /** Ordered page views and events, or build for an empty funnel editor. */
  funnel?: string;
  /** A journey starts at the first occurrence of this page or event. */
  after?: string;
  /** Limit the next step to these custom events, plus all page views. */
  events?: string;
  interval?: "hour" | "day";
  metric?: Metric;
  /** "off" hides the period before (on by default). */
  compare?: "off";
  /** The Web Vital the speed chart shows (LCP by default). */
  vital?: Vital;
  /** Search: one address of the project (every findable one by default). */
  host?: string;
  /** Revenue's attribution model: "first" touch (last touch by default). */
  touch?: "first";
} & Partial<Record<FilterKey, string>>;

const str = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);
const day = (v: unknown) => (typeof v === "string" && /^\d{4}-\d{2}-\d{2}$/.test(v) ? v : undefined);

export const MAX_FUNNEL_STEPS = 12;

export function validFunnelStep(name: string) {
  const value = name.trim();
  if (value.startsWith("page:") && !/^page:\/(?!\/)[^?#\s]*$/u.test(value)) return false;
  return !!value && value !== "pageview" && !/[,\p{Cc}]/u.test(value) && new TextEncoder().encode(value).length <= 120;
}

function funnelParam(value: unknown) {
  if (typeof value !== "string" || value.length > 1451) return;
  if (value === "build") return value;
  const steps = value.split(",").map((s) => s.trim());
  return steps.length >= 2 && steps.length <= MAX_FUNNEL_STEPS && steps.every(validFunnelStep) ? steps.join(",") : undefined;
}

// Keep private-looking paths out of shared journey URLs and the picker.
// The server validates the same constraints before reading any visits.
export const MAX_NEXT_EVENTS = 30;
export function validNextStep(value: string) {
  if (value === "Outbound Link: Click") return true;
  if (!value || /\d{6}|[a-f\d]{20}|[a-z\d]{41}|[a-f\d]{8}-[a-f\d]{4}-/i.test(value)) return false;
  if (!value.startsWith("page:")) return value !== "pageview" && value === value.trim() && /^[a-z][a-z\d _.-]{0,79}$/i.test(value);
  if (!validFunnelStep(value)) return false;
  const path = value.slice(5);
  if (path === "/") return true;
  if (path.includes("//")) return false;
  const parts = path.slice(1).replace(/\/$/, "").split("/");
  if (parts.length > 5 || !parts.every((s) => /^[a-z][a-z\d]*(?:[_.-][a-z\d]+)*$/i.test(s))) return false;
  return parts.slice(0, -1).every((s, i) => {
    if (/^pass$/i.test(s)) return i + 2 === parts.length && parts[i + 1] === "welcome";
    return !/^(?:users?|account|reset|invite|orders?|checkout|auth|token|receipt|password|sign-in|verify|magic|session|payment|profile|share|callback|recover|login|download|access|admin|api|private|customers?|billing|secret|link|email|unsubscribe|confirm|oauth|reset-password|host|play|make|proof|gift|return|studio|parcel|edit|party|members|subscriber|unsubscribe-token|c)$/i.test(s);
  });
}

function journeyParams(after: unknown, events: unknown) {
  if (typeof after !== "string" || !validNextStep(after)) return {};
  if (events === undefined || events === "") return { after };
  // A malformed selection must never silently widen the audience.
  if (typeof events !== "string" || events.length > MAX_NEXT_EVENTS * 81 - 1) return {};
  const names = [...new Set(events.split(",").map((v) => v.trim()))];
  if (names.length > MAX_NEXT_EVENTS || !names.every((v) => !v.startsWith("page:") && validNextStep(v))) return {};
  return { after, events: names.join(",") };
}

/** Only what the pages understand; empty values are left out of the URL. */
export const analyticsSearch = (s: Record<string, unknown>): AnalyticsSearch => read(s, false);
/** The same for the Search pages, whose periods are whole weeks. */
export const searchPageSearch = (s: Record<string, unknown>): AnalyticsSearch => read(s, true);

function read(s: Record<string, unknown>, weeks: boolean): AnalyticsSearch {
  const out: AnalyticsSearch = {
    period:
      (PERIODS as readonly unknown[]).includes(s.period) || (weeks && SEARCH_ONLY.includes(s.period as string))
        ? (s.period as string)
        : undefined,
    from: day(s.from),
    to: day(s.to),
    app: str(s.app),
    funnel: funnelParam(s.funnel),
    ...journeyParams(s.after, s.events),
    interval: s.interval === "hour" || s.interval === "day" ? s.interval : undefined,
    metric: s.metric === "pageviews" || s.metric === "bounce" || s.metric === "duration" ? s.metric : undefined,
    compare: s.compare === "off" ? "off" : undefined,
    vital: (VITALS as readonly unknown[]).includes(s.vital) && s.vital !== "LCP" ? (s.vital as Vital) : undefined,
    host: str(s.host),
    touch: s.touch === "first" ? "first" : undefined,
  };
  for (const f of FILTERS) out[f.key] = str(s[f.key]);
  // What the API would refuse: a device it doesn't know, a country that isn't a code.
  if (out.device && !["desktop", "mobile", "tablet"].includes(out.device)) out.device = undefined;
  if (out.country && !/^[A-Z]{2}$/.test(out.country)) out.country = undefined;
  // The default period stays out of the URL: 7 days, or 28 for Search (Google's numbers lag).
  if (out.period === (weeks ? "28d" : "7d")) out.period = undefined;
  return Object.fromEntries(Object.entries(out).filter(([, v]) => v !== undefined)) as AnalyticsSearch;
}
