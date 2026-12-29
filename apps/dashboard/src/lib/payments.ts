import type { PaymentsOrder } from "@/api/modules";
import { count } from "./format";
import { money } from "./money";

const dated = new Intl.DateTimeFormat("en-US", { day: "numeric", month: "long", year: "numeric" });
const day = (iso: string) => dated.format(new Date(iso));

/** An order's state as one word and how it should look. */
export function orderState(o: PaymentsOrder): { word: string; tone: "ok" | "warn" | "bad" | "quiet" } {
  if (o.status === "open") return { word: "Not paid", tone: "quiet" };
  if (o.status === "clearing") return { word: "Bank is paying", tone: "warn" };
  if (o.status === "expired") return { word: "Never paid", tone: "quiet" };
  if (o.dispute === "open") return { word: "Disputed", tone: "bad" };
  if (o.dispute === "lost") return { word: "Dispute lost", tone: "bad" };
  if (o.refunded > 0 && o.refunded >= o.total) return { word: "Refunded", tone: "quiet" };
  if (o.open && (o.subscriptionStatus === "past_due" || o.subscriptionStatus === "unpaid")) return { word: "Card failed", tone: "warn" };
  if (!o.open) return { word: "Ended", tone: "quiet" };
  if (o.subscriptionStatus === "trialing") return { word: "On trial", tone: "ok" };
  if (o.cancelsAt) return { word: "Cancelled", tone: "warn" };
  return { word: "Open", tone: "ok" };
}

/** Until when: "Renews 3 March 2027", "Ends …", "For good". */
export function orderSpan(o: PaymentsOrder): string {
  if (o.status !== "paid") return "";
  if (!o.open) return o.endedAt ? `Closed ${day(o.endedAt)}` : o.closesAt ? `Ran out ${day(o.closesAt)}` : "";
  if (o.cancelsAt) return `Ends ${day(o.cancelsAt)}`;
  if (o.subscription) return o.paidUntil ? `Renews ${day(o.paidUntil)}` : "";
  return o.closesAt ? `Until ${day(o.closesAt)}` : "For good";
}

/** What was paid: "$29.00", "$29.00, $5.00 back", "Given". */
export function orderMoney(o: PaymentsOrder): string {
  if (!o.account) return "Given";
  if (o.status !== "paid") return o.amount && o.currency ? money(o.amount, o.currency, "exact") : "";
  const paid = money(o.total, o.currency ?? "usd", "exact");
  return o.refunded > 0 && o.refunded < o.total ? `${paid}, ${money(o.refunded, o.currency ?? "usd", "exact")} back` : paid;
}

/** Whether there is money to give back. A subscription's is its latest payment, which only Stripe knows. */
export const refundable = (o: PaymentsOrder) => !!o.account && o.status === "paid" && (o.subscription ? true : o.total > o.refunded);

/** The page's one sentence. */
export function sellsWords(s: { selling: boolean; live: boolean; sold: number; members: number; offers: unknown[] }): string {
  if (!s.selling) return "Not selling yet: no Stripe account is connected.";
  const on = `${count(s.offers.length, "offer")} on sale${s.live ? "" : " in Stripe’s test mode, so no real card is charged"}`;
  const n = s.sold ? `, ${count(s.sold, "order")} paid` : ", nothing sold yet";
  return `${on}${n}${s.members ? ` and ${count(s.members, "membership")} running` : ""}.`;
}
