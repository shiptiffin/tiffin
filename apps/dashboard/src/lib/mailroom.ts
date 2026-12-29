// The Mailroom in words. No rendering here, so the pages and their tests agree.
import type { Announcement, MailEmail, MailHappened, MailPerson, MailroomStatus } from "@/api/modules";
import { count, int } from "./format";
import { money } from "./money";

/** A key from the config, as words: "examDate" → "Exam date". */
export function plain(key: string): string {
  const s = key.replaceAll(/([a-z0-9])([A-Z])/g, "$1 $2").replaceAll(/[-_]/g, " ").toLowerCase();
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** Emails with the same start, in the order of their times. */
export type Flow = { key: string; start: string; emails: MailEmail[] };

/** The server lists emails by what sets them off, then by time; this only cuts the list where the start changes. */
export function flowsOf(emails: MailEmail[]): Flow[] {
  const out: Flow[] = [];
  for (const e of emails) {
    const key = `${e.starts}:${e.of ?? ""}`;
    const last = out.at(-1);
    if (last?.key === key) last.emails.push(e);
    else out.push({ key, start: e.start, emails: [e] });
  }
  return out;
}

/** What sets a flow off, as the head of its line: "When somebody joins Exam news". */
export function flowTitle(f: Flow): string {
  const { starts, of } = f.emails[0];
  if (starts === "app") return "When your code says so";
  if (starts === "date") return `Around the date they gave: ${f.start.toLowerCase()}`;
  if (starts === "ends") return `Around the end of ${f.start.replace(/ ends$/, "")}`;
  const verb: Record<string, string> = { joins: "joins", buys: "buys", abandons: "leaves the checkout of" };
  const rest = f.start.replace(/^(Joins|Buys|Leaves the checkout of) /, "");
  return `When somebody ${verb[starts] ?? starts} ${rest || of || ""}`.trim();
}

/** The time on the line, short: "Right away", "2 days later", "3 days before". */
export function whenShort(e: Pick<MailEmail, "when" | "starts">): string {
  if (e.starts === "app") return "At your call";
  const m = e.when.match(/^(\d+ \w+) (after|before) /);
  return m ? `${m[1]} ${m[2] === "after" ? "later" : "before"}` : e.when;
}

/** What came of an email, in one line. */
export function emailCame(e: Pick<MailEmail, "sent" | "waiting" | "bought">): string {
  const parts = [e.sent ? `${int(e.sent)} sent` : "", e.waiting ? `${int(e.waiting)} waiting` : "", e.bought ? `${int(e.bought)} bought afterwards` : ""].filter(Boolean);
  return parts.join(" · ") || "None sent yet";
}

/** The page's one sentence, about the last 30 days. */
export function mailroomWords(s: MailroomStatus): string {
  if (!s.people && !s.sent && !s.joined) return "Nobody has signed up yet.";
  const now = `${count(s.people, "person is", "people are")} on your list.`;
  const month = [s.joined ? `${int(s.joined)} joined` : "", s.left ? `${int(s.left)} left` : "", s.sent ? `${count(s.sent, "email")} went out` : ""].filter(Boolean);
  if (!month.length) return `${now} Nothing happened in the last 30 days.`;
  const said = month.length > 1 ? `${month.slice(0, -1).join(", ")} and ${month.at(-1)}` : month[0];
  return `${now} In the last 30 days ${said}.`;
}

/** What became of a person, for the table. */
export function personStands(p: MailPerson): { word: string; tone: "on" | "quiet" | "wait" } {
  if (p.stopped) return { word: "Unsubscribed", tone: "quiet" };
  if (p.topics?.length) return { word: "Signed up", tone: "on" };
  if (p.asked) return { word: "Hasn’t confirmed", tone: "wait" };
  return { word: p.bought?.length ? "Buyer" : "Wrote to you", tone: "quiet" };
}

const HOW: Record<string, string> = {
  form: "",
  link: "with the link in an email",
  app: "through your site’s code",
  owner: "by you",
  "mail program": "with the button in their mail program",
  "mail service": "told by the mail service",
};

/** One line of a person's history. */
export function happened(h: MailHappened, topic: (key: string) => string): { text: string; quote?: string; note?: string } {
  const t = h.topic ? topic(h.topic) : "";
  const note = [HOW[h.how ?? ""] ?? h.how, h.page && `on ${h.page}`].filter(Boolean).join(" ") || undefined;
  switch (h.what) {
    case "asked":
      return { text: `Signed up for ${t}, asked to confirm`, quote: h.words, note };
    case "joined":
      return { text: `Joined ${t}`, quote: h.words, note };
    case "changed":
      return { text: `Changed what they gave${t && ` for ${t}`}`, note };
    case "left":
      return { text: `Left ${t}`, note };
    case "stopped":
      return { text: "Unsubscribed from everything", note };
    case "back":
      return { text: "Came back", note };
    case "complained":
      return { text: "Marked an email as spam", note };
    case "bought":
      return { text: `Bought ${h.words || h.topic || ""}`.trim(), note: h.total && h.currency ? money(h.total, h.currency, "exact") : undefined };
    case "wrote":
      return { text: "Wrote to the front desk", quote: h.words, note };
  }
}

/** Where an announcement stands. */
export function announcementStands(a: Announcement): { word: string; dot: string; tone: string } {
  switch (a.state) {
    case "draft":
      return { word: "Draft", dot: "shadow-[inset_0_0_0_1.5px_var(--ink-4)]", tone: "text-ink-3" };
    case "scheduled":
      return { word: "Scheduled", dot: "bg-brass", tone: "text-ink" };
    case "sending":
      return { word: "Going out", dot: "bg-brass", tone: "text-ink" };
    case "sent":
      return { word: "Sent", dot: "bg-ok", tone: "text-ink-2" };
    case "stopped":
      return { word: "Stopped", dot: "bg-rule-3", tone: "text-ink-3" };
  }
}

/** Rows as CSV. A cell that a spreadsheet would run as a formula starts with a quote mark. */
export function csv(rows: string[][]): string {
  const cell = (v: string) => {
    const s = /^[=+\-@\t\r]/.test(v) ? `'${v}` : v;
    return /[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
  };
  return rows.map((r) => r.map(cell).join(",")).join("\r\n") + "\r\n";
}

export const peopleCSV = (people: MailPerson[]) =>
  csv([
    ["email", "name", "project", "topics", "bought", "since", "unsubscribed"],
    ...people.map((p) => [p.email, p.name ?? "", p.project, (p.topics ?? []).join(" "), (p.bought ?? []).join(" "), p.since, p.stopped ?? ""]),
  ]);

/** "about a minute", "about 12 minutes", "about 3 hours": how long an announcement takes to go out. */
export function takes(minutes: number | undefined): string {
  if (!minutes || minutes <= 1) return "about a minute";
  return minutes < 90 ? `about ${int(minutes)} minutes` : `about ${int(Math.round(minutes / 60))} hours`;
}
