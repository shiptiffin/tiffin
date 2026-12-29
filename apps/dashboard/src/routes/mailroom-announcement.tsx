// One announcement. A draft is written here, with the email beside it as
// people will get it; one that went out shows what came of it.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { notOnBox } from "@/api/client";
import { mailroomApi, mailroomQ, type Announcement, type MailLetter, type MailroomStatus } from "@/api/modules";
import { Confirm } from "@/components/confirm";
import { useTitle } from "@/components/favicon";
import { Facts, StateLine } from "@/components/health-kit";
import { TestDialog, Viewer } from "@/components/mail-parts";
import { Crumbs, NotOnBox, Page, PageHeader, Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Radio, RadioGroup, Select } from "@/components/ui/choice";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { useDebounced } from "@/lib/debounced";
import { count, int } from "@/lib/format";
import { takes } from "@/lib/mailroom";
import { useMe } from "@/lib/me";
import { clock, dayLabel } from "@/lib/time";

const area =
  "block w-full resize-y rounded-md border border-rule bg-paper px-3 py-2.5 text-base leading-6 text-ink transition-[border-color,box-shadow] outline-hidden placeholder:text-ink-4 hover:border-rule-2 focus-visible:border-brass focus-visible:shadow-[0_0_0_3px_var(--brass-wash)]";

export function AnnouncementPage({ project, id }: { project: string; id: string }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const status = useQuery(mailroomQ.status(project));
  // A new one gets its address with its first words; the page stays as it is.
  const [born, setBorn] = useState<string>();
  const one = useQuery({ queryKey: ["mailroom", project, "announcement", id], queryFn: () => mailroomApi.announcement(project, id), enabled: id !== "new", refetchInterval: (x) => (x.state.data?.state === "sending" ? 3000 : false) });
  if (status.isError && notOnBox(status.error)) return <NotOnBox what="The Mailroom" />;
  const put = (a: Announcement) => {
    qc.setQueryData(["mailroom", project, "announcement", a.id], a);
    void qc.invalidateQueries({ queryKey: mailroomQ.announcements(project).queryKey });
  };
  const a = one.data;
  const error = status.error ?? one.error;
  return (
    <Page wide>
      {error && <ProblemNote error={error} />}
      {!error && (!status.data || (id !== "new" && !a)) && <Skeleton className="h-96" />}
      {status.data && (id === "new" || a?.state === "draft") && (
        <Writer
          key={born === id ? "new" : id}
          project={project}
          s={status.data}
          draft={a}
          onSaved={(x) => {
            put(x);
            if (id === "new") {
              setBorn(x.id);
              void navigate({ to: "/projects/$project/mailroom/announcements/$announcement", params: { project, announcement: x.id }, replace: true, resetScroll: false });
            }
          }}
          onChanged={put}
        />
      )}
      {status.data && a && a.state !== "draft" && <Sent project={project} s={status.data} a={a} onChanged={put} />}
    </Page>
  );
}

const crumbs = (project: string) => (
  <Crumbs
    items={[
      { label: project, to: "/projects/$project", params: { project } },
      { label: "Mailroom", to: "/projects/$project/mailroom", params: { project } },
      { label: "Announcements", to: "/projects/$project/mailroom/announcements", params: { project } },
    ]}
  />
);

const letterOf = (a: Pick<Announcement, "topic" | "subject" | "preview" | "words">): MailLetter => ({ topic: a.topic ?? "", subject: a.subject, preview: a.preview ?? "", words: a.words });

function Writer({ project, s, draft, onSaved, onChanged }: { project: string; s: MailroomStatus; draft?: Announcement; onSaved: (a: Announcement) => void; onChanged: (a: Announcement) => void }) {
  useTitle(`Announcement · ${project}`);
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { can } = useMe();
  const topics = s.topics ?? [];
  const [l, setL] = useState<MailLetter>(() => (draft ? letterOf(draft) : { topic: topics.length === 1 ? topics[0].key : "", subject: "", preview: "", words: "" }));
  const [ask, setAsk] = useState<"test" | "send" | "discard" | null>(null);
  const id = useRef(draft?.id);
  const [kept, setKept] = useState(() => JSON.stringify(l));
  const saved = useRef(kept);
  const read = useRef(draft?.changedAt);
  const here = useRef(true);
  const gone = useRef(false);
  const editable = can("apply:reversible");

  // One save at a time, in order, so the second never makes a second draft.
  const save = useMutation({
    scope: { id: `announcement-${project}` },
    mutationFn: async (x: MailLetter) => {
      const now = JSON.stringify(x);
      if (now === saved.current || gone.current) return undefined;
      const a = await mailroomApi.save(project, id.current, x);
      id.current = a.id;
      read.current = a.changedAt;
      saved.current = now;
      return a;
    },
    onSuccess: (a, x) => {
      if (!a) return;
      setKept(JSON.stringify(x));
      if (here.current) onSaved(a);
      else onChanged(a);
    },
    onError: () => {
      if (here.current) return;
      toast({ tone: "danger", title: "Your last words on the announcement weren’t saved." });
      void qc.invalidateQueries({ queryKey: ["mailroom", project] });
    },
  });
  const settled = useDebounced(l, 700);
  // Also when it is what was kept last: a save of other words may be on its way.
  const keep = useEffectEvent((x: MailLetter) => {
    if (editable && (save.isPending || JSON.stringify(x) !== saved.current)) save.mutate(x);
  });
  useEffect(() => keep(settled), [settled]);
  // Leaving at once keeps the last words too.
  const latest = useRef(l);
  useEffect(() => {
    latest.current = l;
  });
  const leave = useEffectEvent(() => {
    const x = latest.current;
    if (!editable || gone.current || (!save.isPending && JSON.stringify(x) === saved.current)) return;
    // Whoever comes back before the save lands finds these words, not the ones before.
    if (id.current) qc.setQueryData<Announcement>(["mailroom", project, "announcement", id.current], (a) => (a?.state === "draft" ? { ...a, ...x } : a));
    save.mutate(x);
  });
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
      leave();
    };
  }, []);

  const looked = useDebounced(l, 350);
  const blank = !looked.words?.trim();
  const look = useQuery({ queryKey: ["mailroom", project, "look", looked], queryFn: () => mailroomApi.look(project, looked), enabled: !blank, placeholderData: (p) => p, retry: false, staleTime: 60_000 });
  const shown = look.data;
  const people = shown?.people ?? (l.topic ? topics.find((t) => t.key === l.topic)?.people : s.people) ?? 0;
  const dirty = JSON.stringify(l) !== kept || save.isPending;
  const set = (p: Partial<MailLetter>) => setL({ ...l, ...p });
  const ready = !!l.subject.trim() && !!l.words.trim() && !look.isError && people > 0;
  /** Everything typed is on the box, then act on it. */
  const flush = async () => {
    const a = await save.mutateAsync(l);
    return a?.id ?? id.current!;
  };
  /** It was not as it was read: show what the box has now. */
  const again = async () => {
    void qc.invalidateQueries({ queryKey: ["mailroom", project] });
    const a = await mailroomApi.announcement(project, id.current!).catch(() => undefined);
    if (!a || a.changedAt === read.current) return;
    onChanged(a);
    if (a.state !== "draft") return;
    const x = letterOf(a);
    read.current = a.changedAt;
    saved.current = JSON.stringify(x);
    setKept(saved.current);
    setL(x);
  };

  return (
    <>
      <PageHeader
        eyebrow={crumbs(project)}
        title={draft ? "Announcement" : "New announcement"}
        actions={
          editable && (
            <div className="flex items-center gap-2">
              <Button variant="ghost" disabled={!l.words.trim() || look.isError} onClick={() => setAsk("test")}>
                Send me a test…
              </Button>
              <Button variant="primary" disabled={!ready} onClick={() => setAsk("send")}>
                Send…
              </Button>
            </div>
          )
        }
      />
      <div className="mt-8 grid gap-x-12 gap-y-10 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.15fr)]">
        <fieldset disabled={!editable} className="min-w-0 space-y-5">
          <div>
            <span id="to" className="text-sm text-ink-2">
              To
            </span>
            <Select
              className="mt-1.5"
              aria-labelledby="to"
              value={l.topic || "*"}
              onValueChange={(v) => set({ topic: v === "*" ? "" : v })}
              disabled={!editable}
              options={[
                ...(topics.length !== 1 || !l.topic ? [{ value: "*", label: `Everybody on your list (${int(s.people)})` }] : []),
                ...topics.map((t) => ({ value: t.key, label: `${t.name} (${int(t.people)})` })),
              ]}
            />
          </div>
          <label className="block">
            <span className="text-sm text-ink-2">Subject</span>
            <Input value={l.subject} maxLength={200} onChange={(e) => set({ subject: e.target.value })} placeholder="What’s new, in a few words" className="mt-1.5" />
          </label>
          <label className="block">
            <span className="text-sm text-ink-2">Words</span>
            <textarea value={l.words} rows={16} maxLength={50000} onChange={(e) => set({ words: e.target.value })} placeholder={"Hi {name|there},\n\nWe just added 200 new questions.\n\n[Try them](/practice)"} className={`${area} mt-1.5`} />
          </label>
          <details className="group text-[0.8125rem] text-ink-3">
            <summary className="w-max cursor-pointer text-ink-2 underline decoration-rule-3 underline-offset-[3px] hover:decoration-ink">How to make a button, a heading or a list</summary>
            <dl className="mt-3 grid grid-cols-[max-content_minmax(0,1fr)] gap-x-5 gap-y-1.5">
              {[
                ["[Try it](/practice)", "A link. Alone on its line, a button"],
                ["# A heading", "A heading"],
                ["- One thing", "A list"],
                ["**bold**", "Bold"],
                ["> A note", "A boxed note"],
                ["{name|there}", "Their name, or “there” if they gave none"],
              ].map(([k, v]) => (
                <div key={k} className="col-span-2 grid grid-cols-subgrid">
                  <dt className="font-mono text-[0.78rem] text-ink-2">{k}</dt>
                  <dd>{v}</dd>
                </div>
              ))}
            </dl>
          </details>
          <label className="block">
            <span className="text-sm text-ink-2">Line beside the subject in the inbox (empty: how the email begins)</span>
            <Input value={l.preview ?? ""} maxLength={200} onChange={(e) => set({ preview: e.target.value })} className="mt-1.5" />
          </label>
          {editable && (
            <div className="flex min-h-8 items-center justify-between gap-4 text-[0.8125rem] text-ink-3">
              <span role="status">{save.isError ? "" : dirty ? "Saving…" : draft ? "Saved. Nothing goes out until you send it." : "Nothing goes out until you send it."}</span>
              {draft && (
                <Button size="sm" variant="danger-quiet" onClick={() => setAsk("discard")}>
                  Delete draft…
                </Button>
              )}
            </div>
          )}
          {save.isError && <ProblemNote error={save.error} />}
        </fieldset>
        <div className="min-w-0 lg:sticky lg:top-6 lg:self-start">
          {look.isError && !blank && <ProblemNote className="mb-4" error={look.error} />}
          {!blank && shown?.html ? (
            <Viewer mail={{ ...shown, subject: l.subject }} stale={look.isError} foot={people ? `Goes to ${count(people, "person", "people")}. It takes ${takes(shown.minutes)}.` : "Nobody is on this list yet."} />
          ) : (
            <div className="grid min-h-[24rem] place-items-center rounded-[12px] border border-dashed border-rule-3 px-8 text-center text-[0.875rem] text-ink-3">{blank ? "The email shows here as you write it." : look.isPending ? "One moment…" : look.isError ? "The email shows here once that is fixed." : (shown?.skipped ?? "")}</div>
          )}
        </div>
      </div>

      <TestDialog open={ask === "test"} onClose={() => setAsk(null)} leaves={s.leaves} send={async (to) => mailroomApi.tryOut(project, await flush(), to)} />
      <SendDialog
        open={ask === "send"}
        onClose={() => setAsk(null)}
        people={people}
        minutes={shown?.minutes}
        s={s}
        send={async (at) => mailroomApi.send(project, await flush(), { people, at, read: read.current })}
        refused={again}
        done={(a) => {
          setAsk(null);
          onChanged(a);
        }}
      />
      <Confirm
        open={ask === "discard"}
        onClose={() => setAsk(null)}
        title="Delete this draft?"
        body="Its words are gone for good."
        action="Delete draft"
        run={async () => {
          gone.current = true;
          try {
            await mailroomApi.discard(project, id.current!);
          } catch (e) {
            gone.current = false;
            throw e;
          }
        }}
        done={() => {
          void qc.invalidateQueries({ queryKey: mailroomQ.announcements(project).queryKey });
          void navigate({ to: "/projects/$project/mailroom/announcements", params: { project } });
        }}
      />
    </>
  );
}

const local = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);

function SendDialog({ open, onClose, people, minutes, s, send, refused, done }: { open: boolean; onClose: () => void; people: number; minutes?: number; s: MailroomStatus; send: (at?: string) => Promise<Announcement>; refused: () => Promise<void>; done: (a: Announcement) => void }) {
  const [when, setWhen] = useState<"now" | "later">("now");
  const [at, setAt] = useState("");
  const go = useMutation({ mutationFn: () => send(when === "later" ? new Date(at).toISOString() : undefined), onSuccess: done, onError: refused });
  const who = count(people, "person", "people");
  return (
    <Dialog open={open} onOpenChange={(x) => !x && !go.isPending && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Send it to {who}?</DialogTitle>
          <DialogDescription>{s.leaves ? `Everybody gets it once. It takes ${takes(minutes)}, and what is out can’t be taken back.` : "This project’s emails don’t leave the box yet. It goes to the dev inbox."}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <RadioGroup
            aria-label="When"
            value={when}
            onValueChange={(v) => {
              setWhen(v as "now" | "later");
              if (!at) {
                const t = new Date(Date.now() + 86_400_000);
                t.setHours(9, 0, 0, 0);
                setAt(local(t));
              }
            }}
            className="space-y-3 text-[0.9375rem] text-ink"
          >
            <label className="flex items-center gap-2.5">
              <Radio value="now" /> Now
            </label>
            <label className="flex items-center gap-2.5">
              <Radio value="later" /> At a time
            </label>
          </RadioGroup>
          {when === "later" && (
            <div className="mt-3 pl-[1.625rem]">
              <Input type="datetime-local" aria-label="When it goes, in your time" value={at} min={local(new Date())} onChange={(e) => setAt(e.target.value)} className="w-60 tnum" />
              <p className="mt-1.5 text-[0.8125rem] text-ink-3">Your time. Whoever is on the list then gets it.</p>
            </div>
          )}
          {s.paused && <p className="mt-4 text-[0.8125rem] text-warn-ink">All emails are paused, so it waits until you send again.</p>}
          {go.isError && <ProblemNote className="mt-4" error={go.error} />}
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" onClick={onClose} disabled={go.isPending}>
            Not yet
          </Button>
          <Button variant="primary" disabled={go.isPending || (when === "later" && !at)} onClick={() => go.mutate()}>
            {go.isPending ? "One moment…" : when === "later" ? "Schedule it" : `Send to ${who}`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function sentence(a: Announcement): string {
  const at = a.at ?? a.changedAt;
  const when = `${dayLabel(at)} at ${clock(at)}`;
  switch (a.state) {
    case "scheduled":
      return `It goes to ${count(a.people, "person", "people")}: ${when}.`;
    case "sending":
      return `On its way: ${int(a.sent)} of ${int(a.people)} have it.`;
    case "stopped":
      return `You stopped it. ${count(a.sent, "person", "people")} got it.`;
    default:
      return `${count(a.sent, "person", "people")} got it.${a.bought ? ` ${int(a.bought)} bought within a week.` : ""}`;
  }
}

function Sent({ project, s, a, onChanged }: { project: string; s: MailroomStatus; a: Announcement; onChanged: (a: Announcement) => void }) {
  useTitle(`${a.subject} · ${project}`);
  const { can } = useMe();
  const [asking, setAsking] = useState(false);
  const look = useQuery({ queryKey: ["mailroom", project, "look", letterOf(a)], queryFn: () => mailroomApi.look(project, letterOf(a)), retry: false, staleTime: Infinity });
  const halt = useMutation({
    mutationFn: () => mailroomApi.halt(project, a.id),
    onSuccess: (x) => {
      onChanged(x);
      toast({ title: "It’s a draft again. Nobody got it." });
    },
  });
  const topic = a.topic ? (s.topics?.find((t) => t.key === a.topic)?.name ?? a.topic) : "Everybody on your list";
  return (
    <>
      <PageHeader
        eyebrow={crumbs(project)}
        title={a.subject}
        actions={
          can("apply:reversible") &&
          (a.state === "scheduled" ? (
            <Button disabled={halt.isPending} onClick={() => halt.mutate()}>
              Back to draft
            </Button>
          ) : a.state === "sending" ? (
            <Button onClick={() => setAsking(true)}>
              Stop it…
            </Button>
          ) : undefined)
        }
      />
      <StateLine>{sentence(a)}</StateLine>
      {a.bought > 0 && <p className="mt-1.5 text-[0.8125rem] text-ink-3">Some would have bought anyway.</p>}
      {a.state === "sending" && a.people > 0 && (
        <div className="mt-5 h-1.5 max-w-[46rem] overflow-hidden rounded-full bg-paper-press" role="progressbar" aria-label="Sent so far" aria-valuemin={0} aria-valuemax={a.people} aria-valuenow={a.sent + a.skipped}>
          <div className="h-full rounded-full bg-brass transition-[width] duration-700" style={{ width: `${Math.min(100, ((a.sent + a.skipped) / a.people) * 100)}%` }} />
        </div>
      )}
      {halt.isError && <ProblemNote className="mt-5" error={halt.error} />}
      <div className="mt-8 grid gap-x-12 gap-y-10 lg:grid-cols-[minmax(0,1fr)_19rem]">
        <div className="min-w-0">
          {look.isPending && <Skeleton className="h-[30rem] rounded-[12px]" />}
          {look.isError && <pre className="rounded-[12px] border border-rule-2 px-5 py-4 font-sans text-[0.9375rem] leading-6 whitespace-pre-wrap text-ink-2">{a.words}</pre>}
          {look.data?.html && <Viewer mail={{ ...look.data, subject: a.subject }} />}
        </div>
        <Facts
          narrow
          className="self-start"
          items={[
            ["To", topic],
            [a.state === "scheduled" ? "Goes" : "Went", `${dayLabel(a.at ?? a.changedAt)}, ${clock(a.at ?? a.changedAt)}`],
            a.state !== "scheduled" && ["Sent", int(a.sent)],
            a.skipped > 0 && ["Left out", int(a.skipped)],
            a.state !== "scheduled" && ["Unsubscribed", int(a.left)],
            s.sells && a.state !== "scheduled" && ["Bought", int(a.bought)],
            !!a.by && ["Written by", a.by],
          ]}
        />
      </div>
      <Confirm
        open={asking}
        onClose={() => setAsking(false)}
        title="Stop sending it?"
        body={`${count(a.sent, "person has", "people have")} it already. Nobody else gets it, and it can’t be started again.`}
        action="Stop it"
        cancel="Keep sending"
        run={async () => onChanged(await mailroomApi.halt(project, a.id))}
        done={() => {
          setAsking(false);
          toast({ title: "Stopped." });
        }}
      />
    </>
  );
}
