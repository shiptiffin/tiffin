import { expect, test } from "bun:test";
import type { MailEmail, MailPerson, MailroomStatus } from "../src/api/modules";
import { csv, emailCame, flowsOf, flowTitle, happened, mailroomWords, personStands, plain, takes, whenShort } from "../src/lib/mailroom";

const email = (o: Partial<MailEmail>): MailEmail => ({ name: "x", starts: "joins", of: "tips", start: "Joins Study tips", when: "Right away", offset: 0, site: false, waiting: 0, sent: 0, skipped: 0, bought: 0, paused: false, ...o });

test("emails with one start make one line in time", () => {
  const flows = flowsOf([email({ name: "a" }), email({ name: "b", offset: 60 }), email({ name: "c", starts: "ends", of: "pack", start: "Exam Pack ends" }), email({ name: "d", starts: "app", of: "", start: "Your code" })]);
  expect(flows.map((f) => f.emails.map((e) => e.name).join())).toEqual(["a,b", "c", "d"]);
  expect(flows.map(flowTitle)).toEqual(["When somebody joins Study tips", "Around the end of Exam Pack", "When your code says so"]);
  expect(flowTitle(flowsOf([email({ starts: "abandons", start: "Leaves the checkout of Exam Pack" })])[0])).toBe("When somebody leaves the checkout of Exam Pack");
  expect(flowTitle(flowsOf([email({ starts: "buys", of: "any", start: "Buys anything" })])[0])).toBe("When somebody buys anything");
  expect(flowTitle(flowsOf([email({ starts: "date", of: "examDate", start: "Exam date" })])[0])).toBe("Around the date they gave: exam date");
});

test("times and results in few words", () => {
  expect(whenShort({ starts: "joins", when: "2 days after they join" })).toBe("2 days later");
  expect(whenShort({ starts: "date", when: "7 days before the day" })).toBe("7 days before");
  expect(whenShort({ starts: "date", when: "On the day" })).toBe("On the day");
  expect(emailCame(email({}))).toBe("None sent yet");
  expect(emailCame(email({ sent: 1200, waiting: 3, bought: 2 }))).toBe("1,200 sent · 3 waiting · 2 bought afterwards");
  expect([takes(undefined), takes(12), takes(300)]).toEqual(["about a minute", "about 12 minutes", "about 5 hours"]);
  expect([plain("examDate"), plain("quiz_signup"), plain("cdl-tips")]).toEqual(["Exam date", "Quiz signup", "Cdl tips"]);
});

test("the page's sentence says only what happened", () => {
  const s = { people: 0, sent: 0, joined: 0, left: 0 } as MailroomStatus;
  expect(mailroomWords(s)).toBe("Nobody has signed up yet.");
  expect(mailroomWords({ ...s, people: 1 })).toBe("1 person is on your list. Nothing happened in the last 30 days.");
  expect(mailroomWords({ ...s, people: 9, joined: 4 })).toBe("9 people are on your list. In the last 30 days 4 joined.");
  expect(mailroomWords({ ...s, people: 9, joined: 4, left: 1, sent: 1 })).toBe("9 people are on your list. In the last 30 days 4 joined, 1 left and 1 email went out.");
});

test("a person stands somewhere, and their history reads as sentences", () => {
  const p = { email: "a@example.com", topics: [], bought: [] } as unknown as MailPerson;
  expect(personStands({ ...p, topics: ["tips"] }).word).toBe("Signed up");
  expect(personStands({ ...p, topics: ["tips"], stopped: "2027-01-01T00:00:00Z" }).word).toBe("Unsubscribed");
  expect(personStands({ ...p, asked: true }).word).toBe("Hasn’t confirmed");
  expect(personStands({ ...p, bought: ["pack"] }).word).toBe("Buyer");
  const name = () => "Study tips";
  expect(happened({ at: "", what: "joined", topic: "tips", how: "form", page: "/a", words: "Get Study tips" }, name)).toEqual({ text: "Joined Study tips", quote: "Get Study tips", note: "on /a" });
  expect(happened({ at: "", what: "bought", topic: "pack", words: "Exam Pack", total: 2900, currency: "usd" }, name)).toEqual({ text: "Bought Exam Pack", note: "$29.00" });
});

test("a saved list opens in a spreadsheet and runs nothing", () => {
  expect(csv([["a", 'say "hi", you'], ["=1+1", "@x"]])).toBe('a,"say ""hi"", you"\r\n\'=1+1,\'@x\r\n');
});
