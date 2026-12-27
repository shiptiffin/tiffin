// The Journeys pages' URL, kept out of the page's own chunk so the router can
// read it without loading the page.

export const PERIODS = ["24h", "7d", "30d"] as const;
export type JourneyPeriod = (typeof PERIODS)[number];
/** The furthest a visit got, from nothing to a sale. */
export const OUTCOMES = ["bounced", "left", "goal", "signed_up", "bought"] as const;
export type JourneyOutcome = (typeof OUTCOMES)[number];
export const WHO = ["new", "returning", "customers"] as const;
export type JourneyWho = (typeof WHO)[number];
export const VIEWS = ["sources", "ads", "landings", "exits", "clicks", "forms"] as const;
export type JourneyView = (typeof VIEWS)[number];

export type JourneySearch = {
  /** Left out: 7 days. */
  period?: JourneyPeriod;
  /** Which way the visits are added up. */
  by?: JourneyView;
  outcome?: JourneyOutcome;
  who?: JourneyWho;
  source?: string;
  ad?: string;
  entry?: string;
  exit?: string;
  page?: string;
  /** One version of an experiment: "price-on-home:b". */
  version?: string;
  /** The open visit. */
  visit?: string;
};

const str = (v: unknown) => (typeof v === "string" && v !== "" ? v : typeof v === "number" ? String(v) : undefined);
const one = <T extends string>(all: readonly T[], v: unknown) => all.find((x) => x === v);

export const journeySearch = (s: Record<string, unknown>): JourneySearch => ({
  period: one(PERIODS, s.period),
  by: one(VIEWS, s.by),
  outcome: one(OUTCOMES, s.outcome),
  who: one(WHO, s.who),
  source: str(s.source),
  ad: str(s.ad),
  entry: str(s.entry),
  exit: str(s.exit),
  page: str(s.page),
  version: str(s.version),
  visit: str(s.visit),
});
