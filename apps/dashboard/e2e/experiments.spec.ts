import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { mkdirSync } from "node:fs";
import { ownerToken, signIn } from "./helpers";

// Experiments: a draft from the box itself, then every state a round can be
// in (answers written here, as a verdict takes weeks of visitors).
// SHOTS=1 also saves screenshots (1440 and 390, light and dark) to SHOTS_DIR.

const out = process.env.SHOTS_DIR ?? "screenshots/experiments";
const P = "/projects/hello/experiments";
const ago = (d: number) => new Date(Date.now() - d * 86_400_000).toISOString();

const res = (measure: string, kind: string, reached: number, of: number, change?: [number, number, number]) => ({ measure, kind, reached, rate: reached / of, ...(change ? { change: change[0], low: change[1], high: change[2] } : {}) });
const base = { goal: "page:/start", guard: "outcome:bought", steps: ["plan_click"], pages: ["/pricing"], lift: 0.5, needed: 294, createdAt: ago(40), estimate: { perDay: 41, rate: 0.2, needed: 294, weeks: 3, possible: true, why: "20% of about 41 visitors a day reached the goal before it started." } };
const won = {
  ...base, number: 2, state: "decided", change: "The price sits under the button, with the yearly saving.", startedAt: ago(24), endsAt: ago(-11), decidedAt: ago(3), countedTo: ago(3), verdict: "won", winner: "b", mixed: 4, releases: 2,
  why: "“Price under the button”: 32% of 420 visitors reached /start, against 20% of 420 with “No price” (+60%, likely between +22% and +98%).",
  versions: [
    { key: "a", name: "No price", visitors: 420, look: "https://hello.test/pricing?tiffin-version=price-on-home%3Aa", results: [res("page:/start", "goal", 84, 420), res("outcome:bought", "guard", 12, 420), res("plan_click", "step", 160, 420)] },
    { key: "b", name: "Price under the button", visitors: 420, look: "https://hello.test/pricing?tiffin-version=price-on-home%3Ab", results: [res("page:/start", "goal", 134, 420, [0.6, 0.22, 0.98]), res("outcome:bought", "guard", 15, 420, [0.25, -0.4, 0.9]), res("plan_click", "step", 210, 420, [0.31, 0.1, 0.5])] },
  ],
};
const first = {
  ...base, number: 1, state: "closed", startedAt: ago(200), decidedAt: ago(180), countedTo: ago(180), verdict: "none", winner: "a", closedAt: ago(179), change: undefined, why: "“Price in the headline”: 21% of 300 visitors reached /start, against 20% of 300 with “No price”. A difference like this comes up by chance.", lesson: "A price in the headline is read as an ad.",
  versions: [{ key: "a", name: "No price", visitors: 300, results: [res("page:/start", "goal", 60, 300)] }, { key: "b", name: "Price in the headline", visitors: 300, results: [res("page:/start", "goal", 63, 300, [0.05, -0.26, 0.36])] }],
};
const running = { ...base, number: 1, state: "running", startedAt: ago(8), endsAt: ago(-20), reached: 41, versions: [{ key: "a", name: "Three questions first", visitors: 98 }, { key: "b", name: "One question first", visitors: 104 }] };
const ALL = [
  { project: "hello", key: "price-on-home", question: "Does showing the price send more people on?", createdAt: ago(200), next: "", rounds: [won, first] },
  { project: "hello", key: "short-form", question: "Do more people finish a shorter form?", createdAt: ago(9), next: "", rounds: [running] },
  { project: "hello", key: "guide-links", question: "Do links to the calculator belong at the top of a guide?", createdAt: ago(300), next: "", retry: "The answer is over six months old; the site and its visitors have changed since.", rounds: [{ ...first, lesson: "Readers want the answer first and the tool second." }] },
];

async function answers(page: Page) {
  await page.route("**/v1/projects/hello/experiments", (r) => r.fulfill({ json: { experiments: ALL } }));
  for (const e of ALL) await page.route(`**/v1/projects/hello/experiments/${e.key}`, (r) => r.fulfill({ json: e }));
}

async function noSeriousA11y(page: Page, what: string) {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(r.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => `${what}: ${v.id} ${v.nodes.map((n) => n.html.slice(0, 120)).join(", ")}`)).toEqual([]);
}

test("experiments: a first draft, from nothing to gone", async ({ page, baseURL }) => {
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(e.message));
  await signIn(page, baseURL!);
  await page.goto(P);
  await expect(page.getByText("Nothing tried yet")).toBeVisible();
  const r = await page.request.post(`${baseURL}/v1/projects/hello/experiments`, {
    headers: { Authorization: `Bearer ${ownerToken()}` },
    data: { key: "hero", question: "Does a shorter headline help?", versions: ["Long", "Short"], pages: ["/"], goal: "page:/pricing" },
  });
  expect(r.ok(), await r.text()).toBe(true);
  await page.reload();
  await page.getByRole("link", { name: /Does a shorter headline help/ }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Does a shorter headline help?");
  await expect(page.getByRole("listitem").filter({ hasText: "Short" }).first()).toBeVisible();
  await expect(page.getByText("Name in the code")).toBeVisible();
  await page.getByRole("button", { name: "Delete experiment" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(page.getByText("Nothing tried yet")).toBeVisible();
  expect(problems).toEqual([]);
});

test("experiments: the verdict first, then why", async ({ page, baseURL }) => {
  await signIn(page, baseURL!);
  await answers(page);
  await page.goto("/projects/hello");
  await expect(page.getByRole("link", { name: /1 experiment has a verdict/ })).toBeVisible();
  await page.goto(P);
  const main = page.locator("main");
  await expect(main).toContainText("One experiment is running; two questions have an answer.");
  await expect(main).toContainText("202 of about 588 visitors.");
  await expect(main).toContainText("Worth asking again.");
  await noSeriousA11y(page, "list");

  await page.getByRole("link", { name: /Does showing the price/ }).click();
  await expect(main).toContainText("“Price under the button” won.");
  await expect(main).toContainText("Everyone gets this now");
  await expect(main).toContainText("Where they differed");
  await expect(page.getByRole("link", { name: /See visits with “Price under the button”/ })).toHaveAttribute("href", /version=price-on-home%3Ab/);
  await page.getByText("No real difference").click();
  await expect(main).toContainText("Price in the headline");
  await noSeriousA11y(page, "decided");

  // The lesson closes it.
  let lesson = "";
  await page.route("**/experiments/price-on-home/finish", (r) => {
    lesson = r.request().postDataJSON().lesson;
    return r.fulfill({ json: { ...ALL[0], rounds: [{ ...won, state: "closed", closedAt: ago(0), lesson }, first] } });
  });
  await page.getByRole("button", { name: "Finish" }).click();
  await page.getByLabel("What did you learn about your visitors?").fill("People go on when they know what it costs.");
  await page.getByRole("dialog").getByRole("button", { name: "Finish" }).click();
  await expect(main).toContainText("People go on when they know what it costs.");
  expect(lesson).toBe("People go on when they know what it costs.");
  await expect(page.getByRole("button", { name: "Finish" })).toHaveCount(0);

  // A running one says how far it is and keeps quiet about who leads.
  await page.goto(`${P}/short-form`);
  await expect(main).toContainText("Still collecting.");
  await expect(main).toContainText("early leads are mostly chance");
  await expect(main).not.toContainText("41");
  await noSeriousA11y(page, "running");

  // One version's visits.
  await page.goto("/projects/hello/analytics/journeys?period=30d&version=price-on-home%3Ab");
  await expect(page.getByRole("button", { name: /Version b of price-on-home/ })).toBeVisible();
});

test("experiments: screenshots", async ({ page, baseURL }) => {
  test.skip(!process.env.SHOTS, "set SHOTS=1");
  test.setTimeout(120_000);
  mkdirSync(out, { recursive: true });
  await signIn(page, baseURL!);
  await answers(page);
  for (const [w, h] of [[1440, 900], [390, 844]] as const)
    for (const scheme of ["light", "dark"] as const) {
      await page.setViewportSize({ width: w, height: h });
      await page.emulateMedia({ colorScheme: scheme });
      for (const [name, path] of [["list", P], ["won", `${P}/price-on-home`], ["running", `${P}/short-form`]]) {
        await page.goto(path);
        await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
        await page.waitForLoadState("networkidle");
        await page.screenshot({ path: `${out}/${name}-${w}-${scheme}.png`, fullPage: true });
      }
    }
});
