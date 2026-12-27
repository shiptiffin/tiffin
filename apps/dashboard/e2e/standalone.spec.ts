import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import { signIn } from "./helpers";

// New project › no code: a project with no apps. There is nothing to pick:
// every project has its Database, KV, Files, Email, Analytics and Jobs. Its
// sidebar shows only what works without an app. It creates a project on the
// throwaway box, so it runs after the specs that count them.
test("No code makes a project with its data parts and nothing to pick", async ({ page, baseURL }) => {
  page.setDefaultTimeout(20_000);
  await signIn(page, baseURL!);
  await page.goto("/new");
  await page.getByRole("radio", { name: /No code yet/ }).click();
  await expect(page.getByRole("checkbox", { name: /Database/ })).toHaveCount(0);
  const name = `solo${Date.now() % 100000}`;
  await page.locator("#pname").fill(name);
  const plan = page.getByRole("complementary", { name: "The plan" });
  // The plan follows the name a moment later (rows dimmed until then): it is
  // settled once the button names the project. Measure after the fade.
  await expect(plan.getByRole("button", { name: `Create ${name}` })).toBeEnabled();
  await expect(plan).toContainText("ready in seconds");
  await expect(plan).toContainText("Postgres 18");
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa"]).analyze();
  const bad = r.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(bad.map((v) => `${v.id} ${v.nodes.map((n) => `${n.target.join(" ")}: ${n.failureSummary}`).join(", ")}`)).toEqual([]);
  await plan.getByRole("button", { name: `Create ${name}` }).click();

  // Its manifest has no app; the always-there parts are in it.
  await expect.poll(async () => (await page.request.get(`/v1/projects/${name}/manifest`)).status()).toBe(200);
  const m = await (await page.request.get(`/v1/projects/${name}/manifest`)).json();
  expect(Object.keys(m.manifest.services ?? {}).sort()).toEqual(["analytics", "email", "postgres", "storage", "valkey"]);
  expect(m.manifest.apps ?? {}).toEqual({});

  // It opens on its Overview, with a sidebar of what works without an app.
  await page.goto("/");
  await page.getByRole("link", { name, exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/projects/${name}$`));
  const nav = page.getByRole("navigation", { name: "Main" });
  // Overview's name carries "N not working" when a part is down (a Mac's box runs no Postgres or KV).
  for (const part of ["Overview", "Activity", "Settings"]) await expect(nav.getByRole("link", { name: new RegExp(`^${part}( \\d+ not working)?$`) })).toBeVisible();
  // Every service is there: in the list when it holds something (or can't be read), else behind Add.
  const add = nav.getByRole("button", { name: "Add a service" });
  await expect(add).toBeVisible();
  const listed = await nav.getByRole("link").allInnerTexts();
  await add.click();
  await expect(page.getByRole("menuitem").first()).toBeVisible();
  const offered = await page.getByRole("menuitem").allInnerTexts();
  for (const part of ["Database", "KV", "Files", "Jobs", "Webhooks"]) expect([...listed, ...offered].filter((t) => t.trim().startsWith(part)), part).toHaveLength(1);
  expect(offered.some((t) => /^(Email|Auth)/.test(t))).toBe(false);
  await page.keyboard.press("Escape");
  for (const part of ["Deployments", "Analytics", "Email", "Auth"]) await expect(nav.getByRole("link", { name: part, exact: true })).toHaveCount(0);
});
