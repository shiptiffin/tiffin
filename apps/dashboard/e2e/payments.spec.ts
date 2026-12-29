import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { mkdirSync } from "node:fs";
import { signIn } from "./helpers";

// Cash Register, with the box's answers written here: a sale needs Stripe.
// SHOTS_DIR also saves screenshots (1440 and 390, light and dark).

const P = "/projects/hello/payments";
const ago = (d: number) => new Date(Date.now() - d * 86_400_000).toISOString();
const id = (n: number) => `order_0${String(n).padStart(25, "A")}`;
const order = (n: number, o: object) => ({ id: id(n), account: "stripe", live: true, offer: "pack", name: "Exam pack", gives: ["pack"], quantity: 1, amount: 2900, total: 2900, currency: "usd", refunded: 0, status: "paid", createdAt: ago(n), paidAt: ago(n), version: 1, open: true, ...o });
const ORDERS = [
  order(1, { email: "ann@example.com", closesAt: ago(-89), paymentIntent: "pi_1", customer: "cus_1" }),
  order(2, { email: "ben@example.com", offer: "monthly", name: "Membership", gives: ["pro"], every: "month", subscription: "sub_2", subscriptionStatus: "past_due", paidUntil: ago(-20) }),
  order(3, { email: "cleo@example.com", refunded: 2900, open: false }),
  order(5, { email: "dan@example.com", dispute: "open", open: false }),
  order(9, { email: "friend@example.com", account: undefined, total: 0, amount: undefined }),
];
const STATUS = {
  selling: true, live: true, account: "stripe", sold: 5, members: 1, restore: "https://hello.test/_tiffin/pay/restore", problems: ["the project's email does not leave the box yet, so buyers get no link: tiffin email sending-domain set"],
  offers: [
    { key: "monthly", name: "Membership", price: "9 USD / month", gives: ["pro"] },
    { key: "pack", name: "Exam pack", price: "29 USD", lasts: "90 days", gives: ["pack"] },
    { key: "quote", name: "Quote", price: "any", gives: ["quote"], server: true },
  ],
};

async function look(page: Page, what: string) {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(r.violations.filter((v) => v.impact === "serious" || v.impact === "critical").map((v) => `${what}: ${v.id} ${v.nodes.map((n) => n.html.slice(0, 120)).join(", ")}`)).toEqual([]);
  const dir = process.env.SHOTS_DIR;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: `${dir}/${what}.png`, fullPage: true });
}

test("cash register: nothing on sale, then orders and a refund", async ({ page, baseURL }) => {
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(e.message));
  let orders = ORDERS;
  let status: object = { selling: false, live: false, sold: 0, members: 0, offers: [], problems: [] };
  await page.route("**/v1/payments/accounts", (r) => r.fulfill({ json: [] }));
  await page.route("**/v1/projects/hello/payments", (r) => r.fulfill({ json: status }));
  await page.route("**/v1/projects/hello/payments/orders?*", (r) => {
    const find = new URL(r.request().url()).searchParams.get("find");
    return r.fulfill({ json: orders.filter((o) => !find || (o as { email?: string }).email === find) });
  });
  await page.route(`**/v1/projects/hello/payments/orders/${id(1)}/refund`, (r) => {
    orders = [order(1, { email: "ann@example.com", refunded: 2900, open: false }), ...ORDERS.slice(1)];
    return r.fulfill({ json: orders[0] });
  });
  await signIn(page, baseURL!);

  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(P);
  await expect(page.getByText("Nothing on sale yet.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Connect Stripe…" })).toBeVisible();
  await look(page, "start");

  status = STATUS;
  await page.reload();
  await expect(page.getByText("3 offers on sale, 5 orders paid and 1 membership running.")).toBeVisible();
  for (const w of ["Card failed", "Refunded", "Disputed", "Given"]) await expect(page.getByText(w, { exact: true })).toBeVisible();
  await look(page, "orders");
  await page.emulateMedia({ colorScheme: "dark" });
  await page.setViewportSize({ width: 390, height: 844 });
  await look(page, "orders-phone-dark");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.emulateMedia({ colorScheme: "light" });
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.getByRole("searchbox", { name: "Find an order" }).fill("ann@example.com");
  await expect(page.getByText("ben@example.com")).toHaveCount(0);
  await page.getByText("ann@example.com").click();
  await expect(page.getByRole("dialog").getByText("pi_1")).toBeVisible();
  await look(page, "order");
  await page.getByRole("button", { name: "Refund…" }).click();
  await expect(page.getByText("Refund $29.00?")).toBeVisible();
  await page.getByRole("button", { name: "Refund", exact: true }).click();
  await expect(page.getByRole("dialog").getByText("Refunded", { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Open one for free…" }).click();
  await look(page, "give");
  expect(problems).toEqual([]);
});
