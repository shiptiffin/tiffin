import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import type { components } from "../src/api/schema";
import { signIn } from "./helpers";

type S = components["schemas"];

// The Mailroom, with the box's answers written here: a list takes weeks to fill.

const P = "/projects/hello/mailroom";
const ago = (d: number) => new Date(Date.now() - d * 86_400_000).toISOString();
const id = (kind: string, n: number) => `${kind}_0${String(n).padStart(25, "A")}`;
const email = (name: string, o: Partial<S["MailroomEmailInfo"]>): S["MailroomEmailInfo"] => ({ name, starts: "joins", of: "tips", start: "Joins Study tips", when: "Right away", offset: 0, subject: name, site: false, waiting: 0, sent: 0, skipped: 0, bought: 0, paused: false, ...o });
const STATUS: S["MailroomStatus"] = {
  on: true, leaves: true, sells: false, problems: [], people: 2, joined: 2, left: 0, sent: 3, bought: 0, paused: false, address: "PO Box 1, Reno, NV",
  topics: [{ key: "tips", name: "Study tips", about: "Once a week", people: 2, form: "https://hello.test/_tiffin/mail/tips" }],
  emails: [email("Your first tip", { sent: 2 }), email("A week in", { when: "7 days after they join", offset: 10080, sent: 1, waiting: 1 })],
};
const PEOPLE: S["MailroomPersonInfo"][] = [
  { id: id("per", 1), project: "hello", email: "ann@example.com", name: "Ann Reed", topics: ["tips"], bought: [], since: ago(3) },
  { id: id("per", 2), project: "hello", email: "ben@example.com", topics: ["tips"], bought: ["pack"], since: ago(9) },
];
const HTML = `<!doctype html><html lang="en"><head><title>Hello</title></head><body><p>Hi Sam,</p><p><a href="/practice">Try them</a></p></body></html>`;

async function look(page: Page, what: string) {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).exclude("iframe").analyze();
  expect(r.violations.map((v) => `${what}: ${v.id} ${v.nodes.map((n) => n.html.slice(0, 120)).join(", ")}`)).toEqual([]);
}

test("mailroom: emails in time, people, and an announcement that keeps every word", async ({ page, baseURL }) => {
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(e.message));
  let kept: S["MailroomAnnouncement"] | undefined;
  await page.route("**/v1/projects/hello/mailroom", (r) => r.fulfill({ json: STATUS }));
  await page.route("**/v1/projects/hello/mailroom/emails/*/preview", (r) => r.fulfill({ json: { subject: "Your first tip", from: "hello@example.com", to: "sam@example.com", html: HTML, text: "Hi Sam," } }));
  await page.route("**/v1/mailroom/people?*", (r) => {
    const q = new URL(r.request().url()).searchParams.get("q") ?? "";
    return r.fulfill({ json: { items: PEOPLE.filter((p) => p.email.includes(q)) } });
  });
  await page.route("**/v1/projects/hello/mailroom/people/*", (r) => r.fulfill({ json: { ...PEOPLE[0], facts: { examDate: "2027-02-07" }, emails: [], history: [{ at: ago(3), what: "joined", topic: "tips", how: "form", page: "/guide" }] } satisfies S["MailroomPersonView"] }));
  await page.route("**/v1/projects/hello/mailroom/announcements", async (r) => {
    if (r.request().method() === "POST") kept = { id: id("ann", 1), state: "draft", people: 2, sent: 0, skipped: 0, left: 0, bought: 0, changedAt: ago(0), ...r.request().postDataJSON() };
    return r.fulfill({ json: r.request().method() === "POST" ? kept : kept ? [kept] : [] });
  });
  await page.route(`**/v1/projects/hello/mailroom/announcements/${id("ann", 1)}`, (r) => {
    if (r.request().method() === "PUT") kept = { ...kept!, ...r.request().postDataJSON() };
    return r.fulfill({ json: kept });
  });
  await page.route("**/v1/projects/hello/mailroom/look", (r) =>
    /\{nam\}/.test(r.request().postDataJSON().words)
      ? r.fulfill({ status: 422, contentType: "application/problem+json", json: { title: "Unprocessable Entity", status: 422, detail: "Nothing is known as {nam}." } })
      : r.fulfill({ json: { subject: "x", from: "hello@example.com", to: "sam@example.com", html: HTML, text: "Hi Sam,", people: 2, minutes: 1 } }),
  );
  await signIn(page, baseURL!);

  await page.goto(P);
  await expect(page.getByRole("heading", { name: "When somebody joins Study tips" })).toBeVisible();
  await expect(page.getByText("2 people are on your list. In the last 30 days 2 joined and 3 emails went out.")).toBeVisible();
  await look(page, "emails");

  await page.getByRole("link", { name: "People", exact: true }).click();
  await page.getByText("ann@example.com").click();
  await expect(page.getByRole("region", { name: "Person" }).getByText("Joined Study tips")).toBeVisible();
  await look(page, "person");

  await page.goto(`${P}/announcements`);
  await page.getByRole("link", { name: "Write one" }).click();
  await page.getByLabel("Subject", { exact: true }).fill("Hello");
  await page.getByLabel("Words").fill("Hi {nam}");
  await expect(page.getByText("Nothing is known as {nam}.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Send…", exact: true })).toBeDisabled();
  await expect(page.getByText(/^Saved\./)).toBeVisible();
  await look(page, "writer");
  // Left at once: the last words are kept, and there when one comes back.
  await page.getByLabel("Words").fill("Hi {name|there}");
  await page.getByRole("link", { name: "Announcements" }).first().click();
  await page.getByRole("link", { name: /^Hello/ }).click();
  await expect(page.getByLabel("Words")).toHaveValue("Hi {name|there}");
  expect(kept?.words).toBe("Hi {name|there}");
  await expect(page.getByRole("button", { name: "Send…", exact: true })).toBeEnabled();
  expect(problems).toEqual([]);
});
