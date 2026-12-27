import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { mkdirSync } from "node:fs";
import { signIn } from "./helpers";

// A project's menu and the addresses behind it: every item opens, old links
// land on the new pages with their filters, services not used yet wait
// behind Add, and the Overview says what needs a person.
// SHOTS=1 also saves screenshots (1440 and 390, light and dark) to SHOTS_DIR.

const out = process.env.SHOTS_DIR ?? "screenshots/menu";
const P = "/projects/hello";

async function noSeriousA11y(page: Page, what: string) {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const bad = r.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(bad.map((v) => `${what}: ${v.id} ${v.nodes.map((n) => `${n.target.join(" ")} ${n.html.slice(0, 120)}`).join(", ")}`)).toEqual([]);
}

const PAGES: Array<[path: string, title: string]> = [
  ["", "hello"],
  ["/analytics", "Analytics"],
  ["/analytics/journeys", "Analytics"],
  ["/analytics/funnels", "Analytics"],
  ["/search", "Search"],
  ["/search/ai", "Search"],
  ["/search/indexing", "Search"],
  ["/revenue", "Revenue"],
  ["/revenue/sources", "Revenue"],
  ["/experiments", "Experiments"],
  ["/front-desk", "Front Desk"],
  ["/monitoring", "Monitoring"],
  ["/monitoring/errors", "Monitoring"],
  ["/monitoring/logs", "Monitoring"],
  ["/monitoring/requests", "Monitoring"],
  ["/monitoring/speed", "Monitoring"],
  ["/monitoring/resources", "Monitoring"],
  ["/settings#tracking", "Settings"],
];

test("menu: every section opens, one item is current, one tab too", async ({ page, baseURL }) => {
  test.setTimeout(120_000);
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(e.message));
  await signIn(page, baseURL!);
  for (const [path, title] of PAGES) {
    await page.goto(P + path);
    await expect(page.getByRole("heading", { level: 1 }), path).toContainText(title);
    const nav = page.getByRole("navigation", { name: "Main" });
    await expect(nav.locator("[aria-current=page]"), path).toHaveCount(1);
    await expect(nav.locator("[aria-current=page]"), path).toHaveText(new RegExp(`^${title === "hello" ? "Overview" : title}`));
    if (/^\/(analytics|search|revenue|monitoring)/.test(path)) await expect(page.locator("main").getByRole("navigation", { name: title }).locator("[aria-current=page]"), path).toHaveCount(1);
  }
  expect(problems).toEqual([]);
});

test("menu: old addresses land on the new pages with their filters", async ({ page, baseURL }) => {
  await signIn(page, baseURL!);
  const moved: Array<[string, string]> = [
    ["/analytics?tab=search&period=91d", "/search?period=91d"],
    ["/analytics?tab=revenue&period=30d&country=DE", "/revenue?period=30d&country=DE"],
    ["/analytics?tab=attribution", "/settings#tracking"],
    ["/analytics?funnel=build", "/analytics/funnels?funnel=build"],
    ["/observability", "/monitoring"],
    ["/observability?tab=resources&range=7d", "/monitoring/resources?range=7d"],
    ["/observability?tab=errors", "/monitoring/errors"],
    ["/observability?tab=requests", "/monitoring/requests"],
    ["/usage#storage", "/monitoring/resources#storage"],
    ["/logs?q=boom", "/monitoring/logs?q=boom"],
  ];
  for (const [from, to] of moved) {
    await page.goto(P + from);
    await expect.poll(() => page.evaluate(() => location.pathname + location.search + location.hash), { message: from }).toBe(P + to);
  }
});

test("menu: a service waits behind Add until it holds something", async ({ page, baseURL }) => {
  await page.route("**/v1/hooks/sources", (r) => r.fulfill({ json: [] }));
  await signIn(page, baseURL!);
  await page.goto(P);
  const nav = page.getByRole("navigation", { name: "Main" });
  const add = nav.getByRole("button", { name: "Add a service" });
  await expect(add).toBeVisible();
  await expect(nav.getByRole("link", { name: "Webhooks" })).toHaveCount(0);
  await add.click();
  await page.getByRole("menuitem", { name: /^Webhooks/ }).click();
  await expect(page).toHaveURL(/\/webhooks$/);
  // Its page is open, so the menu shows where you are.
  await expect(nav.getByRole("link", { name: "Webhooks" })).toHaveAttribute("aria-current", "page");
});

test("overview: what needs a person, a quiet line when nothing does, and no false all-clear", async ({ page, baseURL }) => {
  await signIn(page, baseURL!);
  const issue = { id: "1", project: "hello", title: "boom" };
  let issues: unknown = [issue, { ...issue, id: "2" }];
  let status = 200;
  await page.route("**/issues?*", (r) => (status === 200 ? r.fulfill({ json: { items: issues, nextCursor: "" } }) : r.fulfill({ status, contentType: "application/problem+json", json: { status, title: "Internal", detail: "no" } })));
  await page.route("**/v1/hooks/sources", (r) => r.fulfill({ json: [] }));
  await page.route("**/queue/stats", (r) => r.fulfill({ json: [] }));
  await page.goto(P);
  const block = page.getByRole("region", { name: "Needs you" });
  await block.getByRole("link", { name: /^2 open errors/ }).click();
  await expect(page).toHaveURL(/\/monitoring\/errors$/);
  issues = [];
  await page.goto(P);
  await expect(page.getByRole("heading", { name: "Nothing needs you right now" })).toBeVisible();
  status = 500;
  await page.reload();
  await expect(page.getByText(/^Couldn’t check .*errors.* just now\.$/)).toBeVisible();
  await expect(page.getByRole("heading", { name: "Nothing needs you right now" })).toHaveCount(0);
});

for (const scheme of ["light", "dark"] as const)
  for (const width of [1440, 390])
    test(`menu: no serious accessibility problems, nothing scrolls sideways, ${scheme} ${width}`, async ({ page, baseURL }) => {
      test.setTimeout(150_000);
      if (process.env.SHOTS) mkdirSync(out, { recursive: true });
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width, height: width > 400 ? 900 : 844 });
      await signIn(page, baseURL!);
      for (const [path] of PAGES) {
        await page.goto(P + path);
        await page.getByRole("heading", { level: 1 }).waitFor();
        await page.waitForTimeout(700);
        const name = path.replace(/[/#]/g, "-").slice(1) || "overview";
        if (process.env.SHOTS) await page.screenshot({ path: `${out}/${name}-${width}-${scheme}.png`, fullPage: false });
        await noSeriousA11y(page, `${name} ${scheme} ${width}`);
        expect(await page.evaluate(() => document.documentElement.scrollWidth), name).toBeLessThanOrEqual(width + 1);
      }
    });
