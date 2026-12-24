import { expect, test } from "bun:test";
import type { Experiment, ExperimentRound } from "../src/api/modules";
import { changeWords, detail, didWords, liftWords, outcome, progress, stillListed, summary, undecided } from "../src/lib/experiments";

const round = (r: Partial<ExperimentRound>): ExperimentRound =>
  ({ number: 1, state: "running", goal: "page:/start", steps: [], pages: [], lift: 0.5, createdAt: "2026-12-01T00:00:00Z", versions: [{ key: "a", name: "Today", visitors: 100 }, { key: "b", name: "Price shown", visitors: 96 }], ...r }) as ExperimentRound;
const exp = (r: Partial<ExperimentRound>) => ({ key: "x", project: "p", question: "?", next: "", createdAt: "", rounds: [round(r)] }) as Experiment;

test("a verdict in a few words", () => {
  expect(outcome(round({ state: "decided", verdict: "won", winner: "b" }))).toBe("“Price shown” won");
  expect(outcome(round({ state: "closed", verdict: "none", winner: "a" }))).toBe("No real difference");
  expect(outcome(round({}))).toBe("Still collecting");
  expect(outcome(round({ state: "draft", estimate: { possible: false } as never }))).toBe("Can’t start yet");
});

test("while it runs: how far, never who leads", () => {
  const r = round({ needed: 294, endsAt: "2027-01-14T12:00:00Z" });
  expect(progress(r)).toEqual({ seen: 196, needed: 588, share: 1 / 3 });
  expect(detail(r)).toStartWith("196 of about 588 visitors. The verdict comes by ");
  expect(progress(round({ needed: 50 })).share).toBe(1);
});

test("measures and sizes a person would say", () => {
  expect([didWords("page:/start"), didWords("parcel_click"), didWords("outcome:bought"), didWords("outcome:signed_up")]).toEqual(["reached /start", "did “parcel click”", "bought", "signed up"]);
  expect([liftWords(0.5), liftWords(1), liftWords(2)]).toEqual(["Half as many again, or more", "Twice as many, or more", "3 times as many, or more"]);
  expect(changeWords(0.6)).toContain("+60");
  expect(changeWords(2.5)).toContain("3.5");
});

test("what waits for a person, and the page's sentence", () => {
  const all = [exp({}), exp({ state: "decided", verdict: "won", winner: "b" }), exp({ state: "closed", verdict: "none" })];
  expect(undecided(all).length).toBe(1);
  expect(summary(all)).toBe("One experiment is running; two questions have an answer.");
  expect(summary([exp({ state: "draft" })])).toBe("Nothing is running yet.");
});

test("single visits are linked while Journeys still lists them", () => {
  const now = Date.parse("2027-03-01T00:00:00Z");
  expect(stillListed(round({ state: "draft" }), now)).toBe(false);
  expect(stillListed(round({ startedAt: "2026-12-01T00:00:00Z" }), now)).toBe(true);
  expect(stillListed(round({ startedAt: "2026-12-01T00:00:00Z", countedTo: "2027-02-20T00:00:00Z" }), now)).toBe(true);
  expect(stillListed(round({ startedAt: "2026-12-01T00:00:00Z", countedTo: "2026-12-20T00:00:00Z" }), now)).toBe(false);
});
