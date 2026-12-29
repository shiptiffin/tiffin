// Cash Register: what a project sells through Stripe, who bought it, and
// what an owner does for a buyer: refund, close, open for free. The offers
// themselves are in tiffin.config.ts.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useDeferredValue, useState, type ReactNode } from "react";
import { notOnBox } from "@/api/client";
import { paymentsApi, paymentsQ, type PaymentsOffer, type PaymentsOrder } from "@/api/modules";
import { CodeBox } from "@/components/analytics-kit";
import { Confirm } from "@/components/confirm";
import { CopyValue } from "@/components/copy";
import { useTitle } from "@/components/favicon";
import { Facts, Group, Rows, StateLine } from "@/components/health-kit";
import { Crumbs, NotOnBox, Page, PageHeader, Skeleton, Step } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input, Label } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { count } from "@/lib/format";
import { useMe } from "@/lib/me";
import { money } from "@/lib/money";
import { orderMoney, orderSpan, orderState, refundable, sellsWords } from "@/lib/payments";
import { full, relative } from "@/lib/time";

const SNIPPET = `services: {
  payments: {
    offers: {
      pack: { price: "29 USD", lasts: "90 days" },
      pro: { price: "9 USD / month" },
    },
  },
},`;

const BUTTON = `<form method="post" action="/_tiffin/pay/pack">
  <button>Get the pack, $29</button>
</form>`;

const CHECK = `import { hasPaid } from "@shiptiffin/sdk/payments";

if (await hasPaid(request, "pack")) { /* it is theirs */ }`;

export function PaymentsPage({ project }: { project: string }) {
  useTitle(`${project} · Cash Register`);
  const { can } = useMe();
  const status = useQuery(paymentsQ.status(project));
  const [typed, setTyped] = useState("");
  const find = useDeferredValue(typed.trim());
  const orders = useQuery({ ...paymentsQ.orders(project, find), enabled: status.isSuccess, placeholderData: (prev) => prev });
  const [open, setOpen] = useState<PaymentsOrder | null>(null);
  const [connecting, setConnecting] = useState(false);
  const [giving, setGiving] = useState(false);
  const s = status.data;

  if (status.isError && notOnBox(status.error)) return <NotOnBox what="Cash Register" />;
  const offers = s?.offers ?? [];
  const problems = s?.problems ?? [];
  const shown = open && (orders.data?.find((o) => o.id === open.id) ?? open);

  return (
    <Page wide>
      <PageHeader
        eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params: { project } }, { label: "Cash Register" }]} />}
        title="Cash Register"
        lede="What this project sells, and everyone who bought it. Stripe takes the money; the box keeps who has what."
      />
      {status.isPending && <Skeleton className="mt-8 h-40" />}
      {status.isError && <ProblemNote className="mt-8" error={status.error} />}

      {s && offers.length > 0 && <StateLine>{sellsWords({ ...s, offers })}</StateLine>}
      {s && offers.length > 0 && problems.length > 0 && (
        <ul className="mt-5 max-w-[46rem] space-y-2 rounded-[10px] border border-rule-2 px-4 py-3 text-[0.875rem] text-warn-ink">
          {problems.map((p) => (
            <li key={p}>{p.charAt(0).toUpperCase() + p.slice(1)}.</li>
          ))}
          {!s.selling && can("apply:reversible") && (
            <li>
              <Button size="sm" onClick={() => setConnecting(true)}>
                Connect Stripe…
              </Button>
            </li>
          )}
        </ul>
      )}

      {s && offers.length === 0 && <Start onConnect={can("apply:reversible") ? () => setConnecting(true) : undefined} />}

      {offers.length > 0 && (
        <Group label="On sale" id="offers" aside={s?.account ? `Stripe account “${s.account}”${s.live ? "" : ", test mode"}` : undefined}>
          <Rows>
            {offers.map((o) => (
              <OfferRow key={o.key} o={o} />
            ))}
          </Rows>
        </Group>
      )}

      {s && (offers.length > 0 || s.sold > 0) && (
        <Group
          label="Orders"
          id="orders"
          aside={
            offers.length > 0 && can("apply:reversible") ? (
              <Button size="sm" variant="ghost" onClick={() => setGiving(true)}>
                Open one for free…
              </Button>
            ) : undefined
          }
        >
          <Input
            type="search"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder="Find by email, order or Stripe id"
            aria-label="Find an order"
            className="mb-3 max-w-sm"
          />
          {orders.isPending && <Skeleton className="h-24" />}
          {orders.isError && <ProblemNote error={orders.error} />}
          {orders.data?.length === 0 && (
            <p className="border-y border-rule py-4 text-[0.875rem] text-ink-2">{find ? "No order matches that." : "Nobody has bought yet. Orders show here the moment they are paid."}</p>
          )}
          {!!orders.data?.length && (
            <ul className={cn("divide-y divide-rule border-y border-rule", orders.isPlaceholderData && "opacity-60")}>
              {orders.data.map((o) => (
                <OrderRow key={o.id} o={o} onOpen={() => setOpen(o)} />
              ))}
            </ul>
          )}
          {(orders.data?.length ?? 0) >= 100 && <p className="mt-2 px-2 text-[0.8125rem] text-ink-3">Showing the newest 100. Find older ones by email.</p>}
        </Group>
      )}

      {s?.restore && offers.length > 0 && (
        <p className="mt-6 max-w-[46rem] text-[0.8125rem] text-ink-3">
          A buyer on a new device gets back in at <CopyValue value={s.restore} />
        </p>
      )}

      <OrderDialog project={project} order={shown} editable={can("apply:irreversible")} onClose={() => setOpen(null)} />
      <ConnectDialog open={connecting} onClose={() => setConnecting(false)} />
      <GiveDialog project={project} offers={offers} open={giving} onClose={() => setGiving(false)} />
    </Page>
  );
}

/** Nothing on sale yet: three steps. */
function Start({ onConnect }: { onConnect?: () => void }) {
  const accounts = useQuery(paymentsQ.accounts);
  const has = (accounts.data?.length ?? 0) > 0;
  return (
    <section aria-labelledby="start" className="mt-8 max-w-[46rem]">
      <h2 id="start" className="state-sentence text-ink">
        Nothing on sale yet.
      </h2>
      <ol className="mt-7">
        <Step n={1} title={has ? "Stripe is connected" : "Connect Stripe"}>
          {has ? (
            <p>Every project on this box can sell through it.</p>
          ) : (
            <>
              <p>Once for the whole box. It takes one API key, and the box sets up the rest in Stripe.</p>
              {onConnect && accounts.isSuccess && (
                <Button className="mt-3" onClick={onConnect}>
                  Connect Stripe…
                </Button>
              )}
            </>
          )}
        </Step>
        <Step n={2} title="Say what is for sale in tiffin.config.ts">
          <CodeBox name="tiffin.config.ts" code={SNIPPET} />
          <p className="mt-3">
            Then <span className="font-mono text-[0.8125rem] text-ink">tiffin apply</span>. The products and prices in Stripe are made for you.
          </p>
        </Step>
        <Step n={3} title="Add the button, and ask who paid" last>
          <CodeBox name="pricing.html" code={BUTTON} />
          <CodeBox className="mt-3" name="page.ts" code={CHECK} />
        </Step>
      </ol>
    </section>
  );
}

function OfferRow({ o }: { o: PaymentsOffer }) {
  const gives = (o.gives ?? []).filter((g) => g !== o.key);
  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-4 px-2 py-3">
      <div className="min-w-0">
        <span className="text-[0.9375rem] text-ink">{o.name}</span> <span className="ident ml-1.5 text-[0.75rem] text-ink-3">{o.key}</span>
        <p className="text-[0.8125rem] text-ink-3">
          {[o.lasts && `Open for ${o.lasts}`, gives.length > 0 && `Opens ${gives.join(", ")}`, o.server && "Sold by your own code only"].filter(Boolean).join(" · ") || "Open for good"}
        </p>
      </div>
      <span className="tnum text-[0.875rem] text-ink">{o.price === "any" ? "Priced each time" : o.price}</span>
    </li>
  );
}

const DOT = { ok: "bg-ok", warn: "bg-warn", bad: "bg-danger", quiet: "shadow-[inset_0_0_0_1.5px_var(--ink-4)]" };
const TEXT = { ok: "text-ink-2", warn: "text-warn-ink", bad: "text-danger", quiet: "text-ink-3" };

function State({ o }: { o: PaymentsOrder }) {
  const s = orderState(o);
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-xs whitespace-nowrap", TEXT[s.tone])}>
      <span aria-hidden className={cn("inline-block size-[7px] shrink-0 rounded-full", DOT[s.tone])} />
      {s.word}
    </span>
  );
}

const buyer = (o: PaymentsOrder) => o.email || o.for || "Unknown buyer";

function OrderRow({ o, onOpen }: { o: PaymentsOrder; onOpen: () => void }) {
  const at = o.paidAt ?? o.createdAt;
  return (
    <li>
      <button
        type="button"
        onClick={onOpen}
        className="group grid w-full grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-0.5 px-2 py-2.5 text-left transition-colors hover:bg-paper-hover"
      >
        <span className="min-w-0 truncate text-[0.875rem] text-ink group-hover:underline group-hover:underline-offset-4">{buyer(o)}</span>
        <span className="tnum text-right text-[0.875rem] text-ink">{orderMoney(o)}</span>
        <span className="min-w-0 truncate text-[0.8125rem] text-ink-3">
          {[o.name || o.offer, orderSpan(o), !o.live && o.account && "Test"].filter(Boolean).join(" · ")}
        </span>
        <span className="flex items-center justify-end gap-3">
          <time dateTime={at} title={full(at)} className="tnum text-xs text-ink-3">
            {relative(at)}
          </time>
          <State o={o} />
        </span>
      </button>
    </li>
  );
}

/** One order: the facts, and what can be done about it. */
function OrderDialog({ project, order: o, editable, onClose }: { project: string; order: PaymentsOrder | null; editable: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [ask, setAsk] = useState<"refund" | "end" | null>(null);
  const refresh = () => void qc.invalidateQueries({ queryKey: ["payments", project] });
  const stripe = (path: string, id?: string): ReactNode =>
    id ? (
      <a className="ident underline underline-offset-4" href={`https://dashboard.stripe.com/${o?.live ? "" : "test/"}${path}/${id}`} target="_blank" rel="noreferrer">
        {id}
      </a>
    ) : undefined;
  const fact = (k: string, v: ReactNode): [ReactNode, ReactNode] | false => (v ? [k, v] : false);
  const left = o ? o.total - o.refunded : 0;
  return (
    <>
      <Dialog open={!!o && !ask} onOpenChange={(x) => !x && onClose()}>
        <DialogContent className="sm:max-w-xl" aria-describedby={undefined}>
          {o && (
            <>
              <DialogHeader>
                <DialogTitle>{buyer(o)}</DialogTitle>
                <DialogDescription>{[o.name || o.offer, orderMoney(o)].filter(Boolean).join(" · ")}</DialogDescription>
              </DialogHeader>
              <DialogBody>
                <Facts
                  narrow
                  items={[
                    ["State", <State key="s" o={o} />],
                    fact("Access", orderSpan(o)),
                    fact("Opens", (o.gives ?? []).join(", ")),
                    fact("For", o.for),
                    fact("Quantity", o.quantity > 1 ? String(o.quantity) : ""),
                    fact("Your ref", o.ref),
                    fact("Paid", o.paidAt && full(o.paidAt)),
                    fact("Payment", stripe("payments", o.paymentIntent)),
                    fact("Subscription", stripe("subscriptions", o.subscription)),
                    fact("Customer", stripe("customers", o.customer)),
                    ["Order", <CopyValue key="o" value={o.id} />],
                  ]}
                />
              </DialogBody>
              {editable && (refundable(o) || o.open) && (
                <DialogFooter>
                  {o.open && (
                    <Button variant="ghost" onClick={() => setAsk("end")}>
                      Close access…
                    </Button>
                  )}
                  {refundable(o) && <Button onClick={() => setAsk("refund")}>Refund…</Button>}
                </DialogFooter>
              )}
            </>
          )}
        </DialogContent>
      </Dialog>
      {o && (
        <Confirm
          open={ask === "refund"}
          onClose={() => setAsk(null)}
          title={o.subscription ? "Refund the latest payment?" : `Refund ${money(left, o.currency ?? "usd", "exact")}?`}
          body={
            o.subscription
              ? `${buyer(o)} gets their latest payment back, and it can’t be taken again. The subscription goes on until you close it.`
              : `${buyer(o)} gets it back on their card, and what they bought closes. It can’t be taken again.`
          }
          action="Refund"
          run={() => paymentsApi.refund(project, o.id)}
          done={() => {
            refresh();
            toast({ title: "Refunded.", detail: "Banks take a few days to show it." });
          }}
        />
      )}
      {o && (
        <Confirm
          open={ask === "end"}
          onClose={() => setAsk(null)}
          title="Close this order now?"
          body={o.subscription ? "What it opened closes at once and the subscription is cancelled in Stripe. No money goes back." : "What it opened closes at once. No money goes back."}
          action="Close it"
          run={() => paymentsApi.end(project, o.id)}
          done={() => {
            refresh();
            toast({ title: "Closed." });
          }}
        />
      )}
    </>
  );
}

/** Connects a Stripe account for the whole box. The key is sent once. */
function ConnectDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [key, setKey] = useState("");
  const save = useMutation({
    mutationFn: () => paymentsApi.connect(key.trim()),
    onSuccess: (a) => {
      setKey("");
      void qc.invalidateQueries({ queryKey: ["payments-accounts"] });
      void qc.invalidateQueries({ queryKey: ["payments"] });
      toast({
        title: a.live ? "Stripe is connected." : "Stripe’s test mode is connected.",
        detail: a.lacks?.length ? `The key still needs ${a.lacks.join(", ")}. Add them to the key in Stripe.` : "Every project on this box can sell through it.",
      });
      onClose();
    },
  });
  return (
    <Dialog open={open} onOpenChange={(x) => !x && !save.isPending && onClose()}>
      <DialogContent className="sm:max-w-lg" aria-describedby={undefined}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (key.trim() && !save.isPending) save.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>Connect Stripe</DialogTitle>
            <DialogDescription>
              Make a restricted key in Stripe under Developers, API keys. Give it write access to Checkout, Customers, the customer portal, Products, Prices, Subscriptions, Charges and Refunds, and Webhook Endpoints, and read access to PaymentIntents, Disputes, Invoices, Events and Balance.
            </DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3">
            <Label htmlFor="stripe-key">API key</Label>
            <Input id="stripe-key" autoFocus type="password" autoComplete="off" spellCheck={false} value={key} onChange={(e) => setKey(e.target.value)} placeholder="rk_live_…" className="ident" />
            <p className="text-[0.8125rem] text-ink-3">Kept encrypted on the box and never shown again. A test key connects test mode beside the live one.</p>
            {save.isError && <ProblemNote error={save.error} />}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={!key.trim() || save.isPending}>
              {save.isPending ? "Connecting…" : "Connect"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Opens an offer for an email address without a payment. */
function GiveDialog({ project, offers, open, onClose }: { project: string; offers: PaymentsOffer[]; open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [email, setEmail] = useState("");
  const [picked, setPicked] = useState("");
  const offer = picked || offers[0]?.key || "";
  const give = useMutation({
    mutationFn: () => paymentsApi.give(project, offer, email.trim()),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["payments", project] });
      toast({ title: `Open for ${email.trim()}.`, detail: "They get in by signing in with that address, or with a link from the restore page." });
      setEmail("");
      onClose();
    },
  });
  return (
    <Dialog open={open} onOpenChange={(x) => !x && !give.isPending && onClose()}>
      <DialogContent className="sm:max-w-md" aria-describedby={undefined}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (email.trim() && !give.isPending) give.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>Open one for free</DialogTitle>
            <DialogDescription>For a friend, a reviewer or a mistake put right.</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3">
            <Label htmlFor="give-email">Their email address</Label>
            <Input id="give-email" autoFocus type="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} />
            <fieldset>
              <legend className="mb-1.5 text-[0.8125rem] text-ink-2">What to open ({count(offers.length, "offer")})</legend>
              <div className="flex flex-col gap-1.5">
                {offers.map((o) => (
                  <label key={o.key} className="flex items-center gap-2 text-[0.875rem] text-ink">
                    <input type="radio" name="offer" value={o.key} checked={offer === o.key} onChange={() => setPicked(o.key)} className="accent-[var(--ink)]" />
                    {o.name} <span className="text-ink-3">{o.price === "any" ? "" : o.price}</span>
                  </label>
                ))}
              </div>
            </fieldset>
            {give.isError && <ProblemNote error={give.error} />}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={onClose} disabled={give.isPending}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={!email.trim() || !offer || give.isPending}>
              {give.isPending ? "Opening…" : "Open it"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
