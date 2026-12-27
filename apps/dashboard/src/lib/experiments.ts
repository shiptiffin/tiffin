import type { Experiment, ExperimentRound } from "@/api/modules";
import { count, countWords, int, pct, signed, withUnit } from "@/lib/format";

/** The latest round: the one a page is about. */
export const latest = (e: Experiment): ExperimentRound | undefined => e.rounds?.[0];
export const versionsOf = (r: ExperimentRound) => r.versions ?? [];

/** A goal, guard or step as something a visitor did: "reached /start", "bought", "sent “parcel click”". */
export function didWords(measure: string): string {
  if (measure === "outcome:bought") return "bought";
  if (measure === "outcome:signed_up") return "signed up";
  if (measure.startsWith("page:")) return `reached ${measure.slice(5)}`;
  return `did “${measure.replace(/[_-]+/g, " ")}”`;
}

const plain = (d: string) => d.slice(0, 10);
const dayMonth = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "long" });
const dayMonthYear = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "long", year: "numeric" });
/** "14 January", with the year once it is another one. */
export function day(iso: string, now = new Date()) {
  const d = new Date(iso);
  return (d.getFullYear() === now.getFullYear() ? dayMonth : dayMonthYear).format(d);
}
/** "3 to 17 January", or one day. */
export const span = (from: string, to: string) => (plain(from) === plain(to) ? day(from) : `${day(from)} to ${day(to)}`);

/** Visitors so far against what every version together needs, 0 to 1. */
export function progress(r: ExperimentRound) {
  const all = versionsOf(r);
  const seen = all.reduce((n, v) => n + v.visitors, 0);
  const needed = (r.needed ?? 0) * all.length;
  return { seen, needed, share: needed ? Math.min(1, seen / needed) : 0 };
}

/** What came of a round, in a few words. */
export function outcome(r: ExperimentRound): string {
  const won = versionsOf(r).find((v) => v.key === r.winner)?.name;
  switch (r.verdict) {
    case "won":
      return `“${won}” won`;
    case "lost":
      return versionsOf(r).length > 2 ? "The new versions did worse" : "The new version did worse";
    case "none":
      return "No real difference";
    case "broken":
      return "The numbers can’t be compared";
    case "stopped":
      return "Stopped without an answer";
  }
  if (r.state === "running") return "Still collecting";
  return r.estimate?.possible ? "Ready to start" : "Can’t start yet";
}

/** One line under it: how far it is, or what it says. */
export function detail(r: ExperimentRound): string {
  if (r.state === "running") {
    const p = progress(r);
    return `${int(p.seen)} of about ${count(p.needed, "visitor")}. The verdict comes by ${day(r.endsAt!)}.`;
  }
  if (r.state === "draft") return r.estimate?.why ?? "";
  return r.why ?? "";
}

/** 0.5 → "+50 %"; from 200 % up "3 times as many". */
export function changeWords(c: number): string {
  if (c >= 2) return `${withUnit(String(Math.round((c + 1) * 10) / 10), "times")} as many`;
  return withUnit(signed(c * 100), "%");
}

/** What is still likely true, from the lowest to the highest: "likely +8 % to +61 %". */
export const rangeWords = (low: number, high: number) => `likely ${withUnit(signed(low * 100), "%")} to ${withUnit(signed(high * 100), "%")}`;

/** "half as many again", "twice as many": the smallest change a round looks for. */
export function liftWords(l: number): string {
  if (l === 0.5) return "Half as many again, or more";
  if (l === 1) return "Twice as many, or more";
  return l > 1 ? `${Math.round((l + 1) * 10) / 10} times as many, or more` : `${pct(l)} more, or better`;
}

/** The experiments that wait for a person: a verdict whose losing code is still there. */
export const undecided = (all: Experiment[]) => all.filter((e) => latest(e)?.state === "decided");

/** The page's one sentence. */
export function summary(all: Experiment[]): string {
  const n = (s: string) => all.filter((e) => latest(e)?.state === s).length;
  const running = n("running");
  const done = n("closed") + n("decided");
  if (!running) return done ? `Nothing is running. ${countWords(done, "question has an answer", "questions have an answer", true)}.` : "Nothing is running yet.";
  return `${countWords(running, "experiment is", "experiments are", true)} running${done ? `; ${countWords(done, "question has an answer", "questions have an answer")}` : ""}.`;
}

/** Journeys lists the last 30 days: a round's visits are in it while it runs and a while after. */
export const stillListed = (r: ExperimentRound, now = Date.now()) => !!r.startedAt && now - (r.countedTo ? Date.parse(r.countedTo) : now) < 30 * 86_400_000;
