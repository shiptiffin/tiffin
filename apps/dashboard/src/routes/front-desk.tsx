// Front Desk: the support assistant on a project's pages. Conversations to
// read and answer, what people ask most, and how it looks and what it knows.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { notOnBox } from "@/api/client";
import { mod2, mq, type Desk, type DeskChange, type DeskModel } from "@/api/modules";
import { Inbox } from "@/components/desk-inbox";
import { useTitle } from "@/components/favicon";
import { Facts, Group, StateLine } from "@/components/health-kit";
import { Crumbs, NotOnBox, Page, PageHeader, Skeleton, Tabs } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/choice";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { smallPicture } from "@/lib/picture";
import man from "../../../../internal/mod/desk/man.webp";
import woman from "../../../../internal/mod/desk/woman.webp";
import { countWords, int } from "@/lib/format";
import { useMe } from "@/lib/me";
import { full, relative } from "@/lib/time";
import type { DeskSearch } from "@/routes/front-desk-search";

type Tab = "conversations" | "topics" | "settings";

/** Every site's conversations in one list: where to answer people without opening each project. */
export function BoxFrontDeskPage({ search }: { search: DeskSearch }) {
  useTitle("Front Desk");
  const navigate = useNavigate();
  const status = useQuery(mq.deskStatus);
  if (status.isError && notOnBox(status.error)) return <NotOnBox what="The Front Desk" />;
  const waiting = (status.data?.desks ?? []).reduce((n, d) => n + d.waiting, 0);
  return (
    <div className={cn(search.chat && "xl:pr-[29rem]")}>
      <Page full>
        <PageHeader title="Front Desk" lede={status.data ? (waiting ? `${countWords(waiting, "visitor is", "visitors are", true)} waiting for a reply.` : "What visitors ask on every site. Nobody is waiting for a reply.") : undefined} />
        <Inbox waiting={waiting} search={search} go={(patch, replace) => void navigate({ to: "/front-desk", search: { ...search, ...patch }, replace, resetScroll: false })} />
      </Page>
    </div>
  );
}

export function FrontDeskPage({ project, tab, search }: { project: string; tab: Tab; search: DeskSearch }) {
  useTitle(`${project} · Front Desk`);
  const navigate = useNavigate();
  const desk = useQuery({ queryKey: ["desk", project], queryFn: () => mod2.desk(project) });
  if (desk.isError && notOnBox(desk.error)) return <NotOnBox what="The Front Desk" />;
  const d = desk.data;
  const params = { project };
  return (
    <div className={cn(search.chat && "xl:pr-[29rem]")}>
      <Page full={tab === "conversations"} wide>
        <PageHeader eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params }, { label: "Front Desk" }]} />} title="Front Desk">
          <Tabs
            items={[
              { to: "/projects/$project/front-desk", params, label: "Conversations", exact: true },
              { to: "/projects/$project/front-desk/topics", params, label: "What people ask" },
              { to: "/projects/$project/front-desk/settings", params, label: "Settings" },
            ]}
          />
        </PageHeader>
        {desk.isError && <ProblemNote className="mt-8" error={desk.error} />}
        {d && !d.live && tab === "conversations" && (
          <p className="mt-6 text-[0.875rem] text-ink-2">
            {sentence(d)}{" "}
            <Link to="/projects/$project/front-desk/settings" params={params} className="text-brass-ink underline decoration-brass/40 underline-offset-[3px] hover:decoration-brass">
              {d.settings.enabled ? "Add the key" : "Turn it on"}
            </Link>
          </p>
        )}
        {tab === "conversations" && (
          <Inbox project={project} waiting={d?.waiting} search={search} go={(patch, replace) => void navigate({ to: "/projects/$project/front-desk", params, search: { ...search, ...patch }, replace, resetScroll: false })} />
        )}
        {tab === "topics" && <Topics project={project} />}
        {tab === "settings" && (d ? <Setup project={project} d={d} /> : desk.isPending && <Skeleton className="mt-8 h-60" />)}
      </Page>
    </div>
  );
}

function Topics({ project }: { project: string }) {
  const topics = useQuery({ queryKey: ["desk", project, "topics"], queryFn: () => mod2.deskTopics(project) });
  const list = topics.data ?? [];
  const most = Math.max(1, ...list.map((t) => t.messages));
  return (
    <Group label="The last 30 days, most asked first" className="mt-8">
      {list.length > 0 && <p className="mb-3 text-[0.875rem] text-ink-3">Every question by subject. One conversation can hold several.</p>}
      {topics.isPending && <Skeleton className="h-40" />}
      {topics.isError && <ProblemNote error={topics.error} />}
      {topics.isSuccess && list.length === 0 && <p className="border-t border-rule py-4 text-[0.875rem] text-ink-3">Nobody has asked anything yet.</p>}
      {list.length > 0 && (
        <ul className="divide-y divide-rule border-y border-rule">
          {list.map((t) => (
            <li key={t.kind + t.topic}>
              <Link
                to="/projects/$project/front-desk"
                params={{ project }}
                search={{ q: t.topic }}
                className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-6 px-2 py-3 text-[0.875rem] transition-colors hover:bg-paper-hover sm:grid-cols-[minmax(0,1fr)_10rem_7rem]"
              >
                <span className="min-w-0">
                  <span className="text-ink">{t.topic}</span>
                  {t.kind !== "question" && t.kind !== "other" && <span className={cn("text-ink-3", t.kind === "problem" && "text-danger")}> · {t.kind}</span>}
                  <span className="mt-0.5 block truncate text-[0.8125rem] text-ink-3">“{t.example}”</span>
                </span>
                <span aria-hidden className="h-1.5 rounded-full bg-paper-sunk max-sm:hidden">
                  <span className="block h-full rounded-full bg-data" style={{ width: `${(100 * t.messages) / most}%` }} />
                </span>
                <span className="text-right">
                  <span className="block text-ink tnum">{int(t.messages)} {t.messages === 1 ? "question" : "questions"}</span>
                  {t.unanswered > 0 && <span className="block text-xs text-warn-ink">{int(t.unanswered)} without an answer</span>}
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </Group>
  );
}

function Setup({ project, d }: { project: string; d: Desk }) {
  const { can } = useMe();
  const qc = useQueryClient();
  const editable = can("apply:reversible");
  const models = useQuery({ queryKey: ["desk", project, "models"], queryFn: () => mod2.deskModels(project) });
  const save = useMutation({
    mutationFn: (c: DeskChange) => mod2.setDesk(project, c),
    onSuccess: (n) => {
      qc.setQueryData(["desk", project], n);
      toast({ title: "Saved. Visitors see it within five minutes." });
    },
  });
  const learn = useMutation({ mutationFn: () => mod2.deskLearn(project), onSuccess: () => qc.invalidateQueries({ queryKey: ["desk", project] }) });
  return (
    <>
      <div className="mt-7 flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <StateLine className="mt-0" danger={d.settings.enabled && !d.live}>{sentence(d)}</StateLine>
        {editable && (
          <Button variant={d.settings.enabled ? "secondary" : "primary"} disabled={save.isPending} onClick={() => save.mutate({ enabled: !d.settings.enabled })}>
            {d.settings.enabled ? "Turn off" : "Turn on"}
          </Button>
        )}
      </div>
      {save.isError && <ProblemNote className="mt-4" error={save.error} />}
      {d.settings.enabled && !d.live && <KeyForm m={chosen(models.data, d.settings.model)} onDone={() => qc.invalidateQueries({ queryKey: ["desk"] })} />}
      <div className="grid gap-x-12 lg:grid-cols-2">
        <Group label="How it answers">
          {models.isError && <ProblemNote className="mb-3" error={models.error} />}
          {models.data && (
            <ModelChoice key={d.settings.model} current={d.settings.model} models={models.data} editable={editable} busy={save.isPending} onSave={(model) => save.mutate({ model })} onKey={() => qc.invalidateQueries({ queryKey: ["desk"] })} />
          )}
          <FaceChoice d={d} editable={editable} busy={save.isPending} onSave={(c) => save.mutateAsync(c)} />
          <SettingsForm key={JSON.stringify(d.settings)} d={d} editable={editable} busy={save.isPending} onSave={(c) => save.mutate(c)} />
        </Group>
        <Group
          label="What it read"
          aside={
            editable && (
              <Button size="sm" variant="ghost" disabled={learn.isPending} onClick={() => learn.mutate()}>
                {learn.isPending ? "Reading…" : "Read it again"}
              </Button>
            )
          }
        >
          {learn.isError && <ProblemNote className="mb-3" error={learn.error} />}
          {d.knowledge.pages?.length ? (
            <Facts
              items={[
                ["Last read", <span title={full(d.knowledge.at)}>{relative(d.knowledge.at)}</span>],
                ["Pages", <span className="[overflow-wrap:anywhere]">{d.knowledge.pages.join(", ")}</span>],
              ]}
            />
          ) : (
            <p className="border-t border-rule py-4 text-[0.875rem] text-ink-3">Nothing yet. It reads the site when you turn it on.</p>
          )}
        </Group>
      </div>
    </>
  );
}

function sentence(d: Desk) {
  if (!d.settings.enabled) return "The front desk is off.";
  if (!d.live) return "It’s on, but the box has no API key for its model, so visitors don’t see it.";
  const w = d.week;
  if (!w.chats) return "It’s on. No conversations in the last seven days.";
  return `${countWords(w.chats, "conversation", "conversations", true)} in the last seven days${w.unanswered ? `, ${countWords(w.unanswered, "question")} without an answer` : ""}${d.waiting ? `, ${countWords(d.waiting, "visitor")} waiting for a reply` : ""}.`;
}

const area =
  "mt-1 block w-full resize-y rounded-md border border-rule bg-paper px-3 py-2 text-base text-ink transition-[border-color,box-shadow] outline-hidden placeholder:text-ink-4 hover:border-rule-2 focus-visible:border-brass focus-visible:shadow-[0_0_0_3px_var(--brass-wash)]";
const lines = (s: string) => s.split("\n").map((x) => x.trim()).filter(Boolean);

const chosen = (ms: DeskModel[] | undefined, id?: string) => ms?.find((m) => m.id === id) ?? ms?.find((m) => m.default);

/** "about 0.3¢ an answer" */
function price(dollars: number) {
  const c = dollars * 100;
  return `about ${c < 1 ? c.toPrecision(1) : Math.round(c)}¢ an answer`;
}

/** Which model answers. One whose maker the box has no key for asks for the key first. */
function ModelChoice({ current, models, editable, busy, onSave, onKey }: { current?: string; models: DeskModel[]; editable: boolean; busy: boolean; onSave: (id: string) => void; onKey: () => void }) {
  const now = chosen(models, current);
  const [id, setId] = useState(now?.id ?? "");
  const m = models.find((x) => x.id === id);
  if (!m) return null;
  return (
    <div className="border-t border-rule py-4">
      <span id="desk-model" className="text-sm text-ink-2">Model</span>
      <div className="mt-1 flex gap-2">
        <Select value={id} onValueChange={setId} disabled={!editable} aria-labelledby="desk-model" options={models.map((x) => ({ value: x.id, label: x.name }))} />
        {editable && id !== now?.id && m.keySet && (
          <Button variant="primary" disabled={busy} onClick={() => onSave(id)}>
            Use it
          </Button>
        )}
      </div>
      <p className="mt-1.5 text-[0.8125rem] text-ink-3">
        {m.good}, {price(m.estimate)}. Made by {m.company}{m.default ? ". The default" : ""}.
      </p>
      {!m.keySet && id !== now?.id && <KeyForm m={m} onDone={onKey} />}
    </div>
  );
}

/** One API key of each maker serves every front desk on the box; only its owner can set it. */
function KeyForm({ m, onDone }: { m?: DeskModel; onDone: () => void }) {
  const [key, setKey] = useState("");
  const save = useMutation({
    mutationFn: () => mod2.setDeskKey(key.trim()),
    onSuccess: () => {
      setKey("");
      toast({ title: "Key saved for every front desk on this box." });
      onDone();
    },
  });
  return (
    <form
      className="mt-3 max-w-[40rem]"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <label htmlFor={`desk-key-${m?.provider}`} className="text-[0.875rem] text-ink-2">
        {m?.company ?? "Anthropic"} API key, once for every front desk on this box. It is stored encrypted and never shown again.{" "}
        {m && <a href={m.keysUrl} target="_blank" rel="noreferrer" className="underline underline-offset-2">Get one</a>}
      </label>
      <div className="mt-2 flex gap-2">
        <Input id={`desk-key-${m?.provider}`} type="password" autoComplete="off" value={key} onChange={(e) => setKey(e.target.value)} placeholder={m?.provider === "openai" ? "sk-…" : "sk-ant-…"} />
        <Button type="submit" variant="primary" disabled={!key.trim() || save.isPending}>
          Save key
        </Button>
      </div>
      {save.isError && <ProblemNote className="mt-3" error={save.error} />}
    </form>
  );
}

const faces = [
  { value: "man", label: "Man" },
  { value: "woman", label: "Woman" },
  { value: "own", label: "Your own" },
  { value: "none", label: "None" },
] as const;

/** The face at the top of the chat and beside its messages. Every pick is saved at once. */
function FaceChoice({ d, editable, busy, onSave }: { d: Desk; editable: boolean; busy: boolean; onSave: (c: DeskChange) => Promise<unknown> }) {
  const file = useRef<HTMLInputElement>(null);
  const now = d.settings.avatar || "man";
  const own = d.picture ? `data:image/jpeg;base64,${d.picture}` : undefined;
  const upload = useMutation({ mutationFn: async (f: File) => onSave({ picture: await smallPicture(f) }) });
  const off = !editable || busy || upload.isPending;
  return (
    <fieldset className="border-t border-rule py-4" disabled={off}>
      <legend className="float-left text-sm text-ink-2">Picture</legend>
      <div className="clear-both grid grid-cols-4 gap-2 pt-2">
        {faces.map((f) => {
          const src = { man, woman, own, none: undefined }[f.value];
          return (
            <button
              key={f.value}
              type="button"
              aria-pressed={now === f.value}
              onClick={() => (f.value === "own" && !own ? file.current?.click() : now !== f.value && void onSave({ avatar: f.value }).catch(() => {}))}
              className={cn(
                "flex min-w-0 flex-col items-center gap-2 rounded-md border px-2 py-3 text-[0.8125rem] text-ink transition-colors focus-visible:shadow-[0_0_0_3px_var(--brass-wash)] outline-hidden",
                now === f.value ? "border-brass bg-paper-hover" : "border-rule hover:border-rule-2",
              )}
            >
              {src ? <img src={src} alt="" className="size-12 rounded-full object-cover" /> : <span aria-hidden className="grid size-12 place-items-center rounded-full border border-dashed border-rule-2 text-lg text-ink-3">{f.value === "own" ? "+" : "–"}</span>}
              {f.value === "own" && !own ? "Upload" : f.label}
            </button>
          );
        })}
      </div>
      <input ref={file} type="file" accept="image/png,image/jpeg,image/webp" className="sr-only" tabIndex={-1} aria-hidden onChange={(e) => {
        const f = e.target.files?.[0];
        e.target.value = "";
        if (f) upload.mutate(f);
      }} />
      <p className="mt-2 text-[0.8125rem] text-ink-3">
        At the top of the chat and beside every answer.{" "}
        {editable && own && (
          <button type="button" className="underline underline-offset-2" onClick={() => file.current?.click()}>
            Upload another picture
          </button>
        )}
      </p>
      {upload.isError && <ProblemNote className="mt-3" error={upload.error} />}
    </fieldset>
  );
}

function SettingsForm({ d, editable, busy, onSave }: { d: Desk; editable: boolean; busy: boolean; onSave: (c: DeskChange) => void }) {
  const s = d.settings;
  const [name, setName] = useState(s.name ?? "");
  const [tagline, setTagline] = useState(s.tagline ?? "");
  const [greeting, setGreeting] = useState(s.greeting ?? "");
  const [suggestions, setSuggestions] = useState((s.suggestions ?? []).join("\n"));
  const [bubble, setBubble] = useState(s.bubble ?? "");
  const [bubbleTest, setBubbleTest] = useState(s.bubbleTest ?? false);
  const [replyTo, setReplyTo] = useState(s.replyTo ?? "");
  const [notes, setNotes] = useState(s.notes ?? "");
  const [hide, setHide] = useState((s.hide ?? []).join("\n"));
  const [only, setOnly] = useState((s.only ?? []).join("\n"));
  return (
    <form
      className="space-y-4 border-t border-rule pt-4"
      onSubmit={(e) => {
        e.preventDefault();
        onSave({ name, tagline, greeting, bubble, bubbleTest, notes, replyTo, suggestions: lines(suggestions).slice(0, 4), hide: lines(hide), only: lines(only) });
      }}
    >
      <fieldset disabled={!editable} className="space-y-4">
        <label className="block">
          <span className="text-sm text-ink-2">Name</span>
          <Input value={name} maxLength={60} onChange={(e) => setName(e.target.value)} placeholder="The site’s name and “help”, or a person’s: Sam" className="mt-1" />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">Line under the name</span>
          <Input value={tagline} maxLength={60} onChange={(e) => setTagline(e.target.value)} placeholder="Your AI concierge" className="mt-1" />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">First message</span>
          <Input value={greeting} maxLength={300} onChange={(e) => setGreeting(e.target.value)} placeholder="Hi, I’m so glad you’re checking out…" className="mt-1" />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">Questions to offer, one a line (up to four)</span>
          <textarea value={suggestions} rows={3} onChange={(e) => setSuggestions(e.target.value)} className={area} />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">Question in a bubble by the button, once per visitor (empty: no bubble)</span>
          <Input value={bubble} maxLength={90} onChange={(e) => setBubble(e.target.value)} placeholder="Do you ship abroad?" className="mt-1" />
        </label>
        <label className="flex items-center gap-2 text-sm text-ink-2">
          <input type="checkbox" checked={bubbleTest} onChange={(e) => setBubbleTest(e.target.checked)} />
          Show the bubble to half of visitors, to see whether it helps
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">What it should know beyond your pages. Visitors can read it, so no secrets.</span>
          <textarea value={notes} rows={7} maxLength={20000} onChange={(e) => setNotes(e.target.value)} className={area} />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">Mailbox for visitors’ answers to your emails</span>
          <Input type="email" value={replyTo} maxLength={254} onChange={(e) => setReplyTo(e.target.value)} placeholder="The address the project’s email comes from" className="mt-1" />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">Pages with the button, one a line (empty: every page)</span>
          <textarea value={only} rows={2} onChange={(e) => setOnly(e.target.value)} placeholder="/guides/*" className={area} />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">Pages without the button, one a line</span>
          <textarea value={hide} rows={2} onChange={(e) => setHide(e.target.value)} placeholder="/app/*" className={area} />
        </label>
      </fieldset>
      {editable && (
        <Button type="submit" variant="primary" disabled={busy}>
          {busy ? "Saving…" : "Save"}
        </Button>
      )}
    </form>
  );
}
