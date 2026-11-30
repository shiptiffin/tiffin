// Settings › Webhooks: every source the box takes events on, shared ones and
// each project's own. Each shows its address, its secret and key, the
// reconciler's state, who takes its events and how many came in by status.
// The Unrouted tab lists events no project takes, with replay.
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { ApiError, notOnBox } from "@/api/client";
import { hooksApi, hooksQ, type HookEvent, type HookSource } from "@/api/modules";
import { accessCrumbs, Alarm, Facts, Group, Rows, Segmented } from "@/components/health-kit";
import { useTitle } from "@/components/favicon";
import { Empty, NotOnBox, Page, PageHeader, Skeleton } from "@/components/page";
import { ProblemNote, sentence } from "@/components/problem";
import { toast } from "@/components/toast";
import { PasteField } from "@/components/signin-parts";
import { EventDialog, HookStatusMark, SecretWord, SetSecretDialog } from "@/components/webhooks-parts";
import { Button } from "@/components/ui/button";
import { countWords, int } from "@/lib/format";
import { countsLine, firstLine, keyLine, newestFirst, reconTrouble, takerLine, unroutedTotal, VERIFY_NAME } from "@/lib/hooks";
import { useMe } from "@/lib/me";
import { full, relative } from "@/lib/time";

type Tab = "sources" | "unrouted";

/** Settings › Webhooks: the box's inbox, source by source, and the events no project takes. */
export function WebhooksSettingsPage() {
  useTitle("Webhooks");
  const { can } = useMe();
  const editable = can("apply:reversible");
  const sources = useQuery(hooksQ.sources);
  const list = sources.data ?? [];
  const unrouted = unroutedTotal(list);
  const [tab, setTab] = useState<Tab>("sources");
  const [setting, setSetting] = useState<HookSource | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  // The unrouted events of every source that has any (the Unrouted tab's list).
  const feeds = useQueries({ queries: list.filter((s) => (s.counts?.unrouted ?? 0) > 0).map((s) => hooksQ.events(s.name, "unrouted")) });

  if (sources.isError && notOnBox(sources.error)) return <NotOnBox what="Webhooks" />;

  const troubles = list.flatMap((s) => {
    const t = reconTrouble(s);
    return t ? [{ s, ...t }] : [];
  });
  const loose = newestFirst(feeds.flatMap((f) => f.data ?? []));
  const feedError = feeds.find((f) => f.isError)?.error;

  return (
    <Page wide>
      <PageHeader
        eyebrow={accessCrumbs}
        title="Webhooks"
        lede="Every address senders post to on this box, and where each event goes. Events are kept for 30 days."
      />
      {sources.isSuccess && (
        <p className="state-sentence mt-3 max-w-[46rem] text-ink">
          {list.length === 0
            ? "No webhook sources yet."
            : `${countWords(list.length, "source", "sources", true)}${unrouted ? `, ${int(unrouted)} event${unrouted === 1 ? "" : "s"} no project takes` : ", every event routed"}.`}
        </p>
      )}

      {sources.isError && !notOnBox(sources.error) && <ProblemNote className="mt-8" error={sources.error} />}

      {(unrouted > 0 || troubles.length > 0) && (
        <div className="mt-7 grid gap-3">
          {unrouted > 0 && (
            <Alarm
              tone="warn"
              title={`${countWords(unrouted, "event")} unrouted`}
              detail="No project takes them, so they reach no app. Add a hook that takes their source, then replay each one from the Unrouted tab."
            />
          )}
          {troubles.map(({ s, tone, message }) => (
            <Alarm key={s.name} tone={tone} title={`${s.name}: the Stripe check ${tone === "danger" ? "failed" : "can’t run"}`} detail={sentence(message)} />
          ))}
        </div>
      )}

      {sources.isSuccess && list.length > 0 && (
        <div className="mt-8">
          <Segmented<Tab>
            label="Webhooks view"
            value={tab}
            onChange={setTab}
            options={[
              { v: "sources", label: `Sources ${int(list.length)}` },
              { v: "unrouted", label: <span className={unrouted ? "text-warn-ink" : undefined}>{`Unrouted ${int(unrouted)}`}</span> },
            ]}
          />
        </div>
      )}

      {sources.isPending && <Skeleton className="mt-8 h-48" />}

      {sources.isSuccess && list.length === 0 && (
        <Empty title="No webhook sources yet." className="mt-8">
          <p className="text-center">
            A project’s hooks in <span className="font-mono text-ink">tiffin.config.ts</span> create their own sources. A shared source, such as one Stripe account for
            several apps, comes from <span className="font-mono text-ink">tiffin hooks sources create</span>.
          </p>
        </Empty>
      )}

      {sources.isSuccess && list.length > 0 && tab === "sources" && (
        <Group label="Sources" id="sources" aside={countWords(list.length, "source")} className="mt-6">
          <Rows>
            {list.map((s) => (
              <SourceRow key={s.name} s={s} editable={editable} onSet={() => setSetting(s)} />
            ))}
          </Rows>
        </Group>
      )}

      {sources.isSuccess && list.length > 0 && tab === "unrouted" && (
        <section className="mt-6" aria-labelledby="unrouted">
          <h2 id="unrouted" className="label mb-2.5">
            Unrouted events
          </h2>
          {feedError && <ProblemNote error={feedError} />}
          {feeds.some((f) => f.isPending) && loose.length === 0 && <Skeleton className="h-24" />}
          {loose.length === 0 && !feeds.some((f) => f.isPending) && (
            <Empty title="Nothing is unrouted.">Every event reaches a project. An event no project takes shows here, with why, until a hook takes it.</Empty>
          )}
          {loose.length > 0 && (
            <ul className="divide-y divide-rule border-y border-rule">
              {loose.map((ev) => (
                <UnroutedRow key={ev.id} ev={ev} editable={editable} onOpen={() => setOpen(ev.id)} />
              ))}
            </ul>
          )}
        </section>
      )}

      {setting && <SetSecretDialog source={setting} open onOpenChange={(o) => !o && setSetting(null)} />}
      <EventDialog id={open} editable={editable} onClose={() => setOpen(null)} />
    </Page>
  );
}

/** One source: its kind, address, secret and key, the reconciler, who takes its events and what came in. */
function SourceRow({ s, editable, onSet }: { s: HookSource; editable: boolean; onSet: () => void }) {
  const stripe = s.verify === "stripe";
  const r = s.reconciler;
  const takers = s.takers ?? [];
  return (
    <li className="grid gap-4 py-5">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h3 className="ident text-[0.9375rem] text-ink">{s.name}</h3>
        <span className="text-[0.8125rem] text-ink-3">{s.kind === "shared" ? "Shared on the box" : `Hook of ${s.project}`}</span>
        <span className="text-[0.8125rem] text-ink-3">{VERIFY_NAME[s.verify] ?? s.verify}</span>
      </div>
      <PasteField value={s.url} label={`Copy the address for ${s.name}`} />
      <Facts
        narrow
        items={[
          ["Secret", <span className="flex flex-wrap items-center gap-x-3 gap-y-1"><SecretWord s={s} />{editable && <Button size="sm" variant="ghost" className="-ml-2.5" onClick={onSet}>{s.secretSet ? "Replace…" : "Set the secret…"}</Button>}</span>],
          stripe && ["Key", s.key ? <span className="tnum">{keyLine(s)}</span> : <span className="text-ink-3">{keyLine(s)} · checks and revenue need one</span>],
          stripe &&
            r && [
              "Missed events",
              <span className={r.state === "error" ? "text-danger" : r.state === "unavailable" ? "text-warn-ink" : undefined}>
                {r.state === "ok"
                  ? `Checked ${r.lastRun ? relative(r.lastRun) : "recently"}${r.inserted ? `; took ${countWords(r.inserted, "missed event")}` : ""}`
                  : r.state === "error"
                    ? `Failed${r.message ? `: ${sentence(r.message)}` : ""}`
                    : r.state === "unavailable"
                      ? `Unavailable${r.message ? `: ${sentence(r.message)}` : ""}`
                      : "Not run yet"}
              </span>,
            ],
          ["Events, 30 days", countsLine(s.counts)],
          ["Taken by", takers.length ? <ul className="grid gap-1">{takers.map((t) => <li key={`${t.project}-${t.hook}`} className="ident text-[0.8125rem]">{takerLine(t)}</li>)}</ul> : <span className="text-ink-3">No project takes its events</span>],
          !!s.lastEventAt && ["Last event", <time dateTime={s.lastEventAt} title={full(s.lastEventAt)}>{relative(s.lastEventAt)}</time>],
        ]}
      />
    </li>
  );
}

/** An event no project takes: why, when, and replay (which routes it again with the config as it is now). */
function UnroutedRow({ ev, editable, onOpen }: { ev: HookEvent; editable: boolean; onOpen: () => void }) {
  const qc = useQueryClient();
  const replay = useMutation({
    mutationFn: () => hooksApi.replay(ev.id),
    onSuccess: (r) => {
      void qc.invalidateQueries({ queryKey: ["hook-events"] });
      void qc.invalidateQueries({ queryKey: ["hooks-sources"] });
      toast(
        r.status === "unrouted"
          ? { title: `${ev.id} is still unrouted.`, detail: sentence(r.error ?? "No project takes it."), tone: "danger" }
          : { title: `Replayed ${ev.id}.`, detail: "It reached its project again." },
      );
    },
    onError: (e) => toast({ title: `Couldn’t replay ${ev.id}.`, detail: e instanceof ApiError ? sentence(e.problem.detail ?? e.message) : String(e), tone: "danger" }),
  });
  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-2 py-2.5">
      <button type="button" onClick={onOpen} className="group min-w-0 text-left">
        <span className="flex flex-wrap items-baseline gap-x-2 text-[0.8125rem] text-ink-3">
          <span className="font-mono text-[0.75rem] text-ink group-hover:underline group-hover:underline-offset-4">{ev.id}</span>
          <span className="ident">{ev.source}</span>
          <span className="font-mono text-[0.75rem]">{ev.type ?? "No type"}</span>
          <time dateTime={ev.receivedAt} title={full(ev.receivedAt)} className="tnum">
            {relative(ev.receivedAt)}
          </time>
        </span>
        <span className="mt-0.5 block truncate font-mono text-[0.75rem] text-ink-2">{firstLine(ev.error) || "No project takes it yet."}</span>
      </button>
      <span className="flex items-center gap-2">
        <HookStatusMark status={ev.status} />
        {editable && (
          <Button size="sm" variant="ghost" onClick={() => replay.mutate()} disabled={replay.isPending}>
            {replay.isPending ? "Replaying…" : "Replay"}
          </Button>
        )}
      </span>
    </li>
  );
}
