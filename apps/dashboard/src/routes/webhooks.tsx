// Webhooks: where a project's senders post its events. Each hook shows the
// address to paste into the sender, whether its signing secret is set, and
// the events that came in through it. An event opens its drawer, where it
// can be replayed. The box's own page lists every source (settings-webhooks).
import { useQuery, useQueries } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { notOnBox } from "@/api/client";
import { hooksQ, type HookSource, type HookEvent } from "@/api/modules";
import { CodeBox } from "@/components/analytics-kit";
import { useTitle } from "@/components/favicon";
import { StateLine, Group, Rows } from "@/components/health-kit";
import { Crumbs, NotOnBox, Page, PageHeader, Skeleton, Step } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { PasteField } from "@/components/signin-parts";
import { EventDialog, HookStatusMark, SecretWord, SetSecretDialog } from "@/components/webhooks-parts";
import { Button } from "@/components/ui/button";
import { useMe } from "@/lib/me";
import { countWords, int } from "@/lib/format";
import { belongsTo, firstLine, newestFirst, projectHooks, VERIFY_NAME, type ProjectHook } from "@/lib/hooks";
import { relative, full } from "@/lib/time";

const OWN_SNIPPET = `hooks: {
  stripe: { verify: "stripe", path: "/api/stripe/event" },
},`;

const shareSnippet = (source: string) => `hooks: {
  stripe: { source: "${source}", match: "<metadata.app tag>", path: "/api/stripe/event" },
},`;

/** A project's webhooks: its hooks, their addresses and secrets, and the events that came in through them. */
export function WebhooksPage({ project }: { project: string }) {
  useTitle(`${project} · Webhooks`);
  const { can } = useMe();
  const editable = can("apply:reversible");
  const sources = useQuery(hooksQ.sources);
  const hooks = useMemo(() => projectHooks(sources.data ?? [], project), [sources.data, project]);
  const feeds = useQueries({ queries: hooks.map((h) => hooksQ.events(h.source.name, undefined, h.own ? undefined : project)) });
  const [open, setOpen] = useState<string | null>(null);
  const [setting, setSetting] = useState<HookSource | null>(null);

  if (sources.isError && notOnBox(sources.error)) return <NotOnBox what="Webhooks" />;

  // A shared source is read as this project's share only (the API filters it), and can reach a project through two of its hooks: each event once.
  const seen = new Map<string, HookEvent>();
  hooks.forEach((h, i) => {
    for (const ev of feeds[i]?.data ?? []) if (belongsTo(h, ev, project) && !seen.has(ev.id)) seen.set(ev.id, ev);
  });
  const events = newestFirst([...seen.values()]);
  const feedError = feeds.find((f) => f.isError)?.error;
  const feedsPending = feeds.some((f) => f.isPending);
  const unset = hooks.filter((h) => h.own && !h.source.secretSet).length;

  return (
    <Page wide>
      <PageHeader
        eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params: { project } }, { label: "Webhooks" }]} />}
        title="Webhooks"
        lede="Where senders post this project’s events. The box checks each signature, keeps the event for 30 days and hands it to your app as a job."
      />
      {sources.isSuccess && hooks.length > 0 && (
        <StateLine>{`${countWords(hooks.length, "hook")}${unset ? `; ${int(unset)} still ${unset === 1 ? "needs" : "need"} a secret` : ", all set up"}.`}</StateLine>
      )}

      {sources.isPending && <Skeleton className="mt-8 h-40" />}
      {sources.isError && !notOnBox(sources.error) && <ProblemNote className="mt-8" error={sources.error} />}

      {sources.isSuccess && hooks.length === 0 && <NoHooks project={project} shared={(sources.data ?? []).filter((x) => x.kind === "shared")} />}

      {hooks.length > 0 && (
        <Group label="Hooks" id="hooks" aside={countWords(hooks.length, "hook")}>
          <Rows>
            {hooks.map((h) => (
              <HookRow key={h.source.name} h={h} editable={editable} onSet={() => setSetting(h.source)} />
            ))}
          </Rows>
        </Group>
      )}

      {hooks.length > 0 && (
        <Group label="Recent events" id="events" aside={sources.isSuccess && feeds.every((f) => f.isSuccess) ? countWords(events.length, "event") : undefined}>
          {feedError && <ProblemNote error={feedError} />}
          {feedsPending && events.length === 0 && <Skeleton className="h-24" />}
          {!feedsPending && events.length === 0 && (
            <p className="border-y border-rule py-4 text-[0.875rem] text-ink-2">
              Nothing received yet. Events show here once a sender posts to an address above.
            </p>
          )}
          {events.length > 0 && (
            <ul className="divide-y divide-rule border-y border-rule">
              {events.slice(0, 100).map((ev) => (
                <li key={ev.id}>
                  <button
                    type="button"
                    onClick={() => setOpen(ev.id)}
                    className="group grid w-full grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-2 py-2.5 text-left transition-colors hover:bg-paper-hover"
                  >
                    <span className="min-w-0">
                      <span className="flex flex-wrap items-baseline gap-x-2 text-[0.8125rem] text-ink-3">
                        <span className="font-mono text-[0.75rem] text-ink group-hover:underline group-hover:underline-offset-4">
                          {ev.type ?? "No type"}
                        </span>
                        <span className="font-mono text-[0.75rem]">{ev.id}</span>
                        <span className="ident">{ev.source}</span>
                        <time dateTime={ev.receivedAt} title={full(ev.receivedAt)} className="tnum">
                          {relative(ev.receivedAt)}
                        </time>
                      </span>
                      {ev.error && <span className="mt-0.5 block truncate font-mono text-[0.75rem] text-ink-2">{firstLine(ev.error)}</span>}
                    </span>
                    <HookStatusMark status={ev.status} />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {events.length > 100 && <p className="mt-2 px-2 text-[0.8125rem] text-ink-3">Showing the newest 100 of {int(events.length)}.</p>}
        </Group>
      )}

      {setting && <SetSecretDialog source={setting} open onOpenChange={(o) => !o && setSetting(null)} />}
      <EventDialog id={open} editable={editable} onClose={() => setOpen(null)} />
    </Page>
  );
}

/** No hooks yet: how to add one, as three steps. A box that shares a source (one Stripe account for every project, say) offers it first. */
function NoHooks({ project, shared }: { project: string; shared: HookSource[] }) {
  const first = shared[0];
  return (
    <section aria-labelledby="no-hooks" className="mt-8 max-w-[46rem]">
      <h2 id="no-hooks" className="state-sentence text-ink">
        No webhooks for {project} yet.
      </h2>
      <p className="mt-2 max-w-[38rem] text-[0.875rem] text-ink-3">
        A hook gives this project an address that a sender such as Stripe or GitHub posts to. The box checks each signature, keeps the event for 30 days and hands
        it to your app as a job.
      </p>
      <ol className="mt-7">
        <Step n={1} title="Add a hook to tiffin.config.ts">
          {first ? (
            <>
              <p>
                Take this project’s share of <span className="ident text-ink">{first.name}</span>, the {VERIFY_NAME[first.verify] ?? first.verify} source this box
                shares. Events tagged for this project come here.
              </p>
              <CodeBox className="mt-3" name="tiffin.config.ts" code={shareSnippet(first.name)} />
              <p className="mt-3">Or give the project its own address:</p>
              <CodeBox className="mt-3" name="tiffin.config.ts" code={OWN_SNIPPET} />
            </>
          ) : (
            <>
              <p>Name the hook, say how the sender signs, and where the app takes the events.</p>
              <CodeBox className="mt-3" name="tiffin.config.ts" code={OWN_SNIPPET} />
            </>
          )}
        </Step>
        <Step n={2} title="Apply it">
          <p>
            Run <span className="font-mono text-[0.8125rem] text-ink">tiffin plan</span>, then <span className="font-mono text-[0.8125rem] text-ink">tiffin apply</span>.
          </p>
        </Step>
        <Step n={3} title="Point the sender at it" last>
          <p>This page then shows the address to paste into the sender, and where to set its signing secret.</p>
        </Step>
      </ol>
    </section>
  );
}

/** One hook: its name and verifier, the address to paste into the sender, and its secret (or what the box shares). */
function HookRow({ h, editable, onSet }: { h: ProjectHook; editable: boolean; onSet: () => void }) {
  const s = h.source;
  const verifier = VERIFY_NAME[s.verify] ?? s.verify;
  return (
    <li className="grid gap-3 py-4">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h3 className="ident text-[0.9375rem] text-ink">{s.name}</h3>
        <span className="text-[0.8125rem] text-ink-3">{verifier}</span>
        {!h.own && <span className="text-[0.8125rem] text-ink-3">Shared on the box · this project takes its events</span>}
      </div>
      <div>
        <p className="mb-1.5 text-[0.8125rem] text-ink-3">Paste this address into the sender</p>
        <PasteField value={s.url} label={`Copy the address for ${s.name}`} />
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-[0.8125rem]">
        {h.own ? (
          <SecretWord s={s} />
        ) : s.secretSet ? (
          <span className="text-ink">Secret set on the box</span>
        ) : (
          <span className="text-warn-ink">No secret yet: the box’s owner sets it</span>
        )}
        {h.own && editable && (
          <Button size="sm" variant="ghost" className="-ml-2.5" onClick={onSet}>
            {s.secretSet ? "Replace the secret…" : "Set the secret…"}
          </Button>
        )}
      </div>
      <p className="text-[0.8125rem] text-ink-3">
        {h.own
          ? s.path
            ? `Delivered to ${s.path}.`
            : "Kept in the inbox, not sent to an app."
          : h.taker?.path
            ? `Its share is delivered to ${h.taker.path}.`
            : "Its share is kept in the inbox, not sent to an app."}
        {s.lastEventAt ? ` Last event ${relative(s.lastEventAt)}.` : ""}
      </p>
    </li>
  );
}
