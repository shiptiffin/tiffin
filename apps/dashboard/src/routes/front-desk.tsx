// Front desk: the support assistant on a project's pages. What visitors ask
// (most asked first, and word for word), then how it looks and what it knows.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { notOnBox } from "@/api/client";
import { mod2, type Desk, type DeskChange, type DeskChat, type DeskModel } from "@/api/modules";
import { useTitle } from "@/components/favicon";
import { Facts, Group, Segmented, StateLine } from "@/components/health-kit";
import { Crumbs, NotOnBox, Page, PageHeader, Skeleton, Untrusted } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/choice";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { countWords, int } from "@/lib/format";
import { useMe } from "@/lib/me";
import { full, relative } from "@/lib/time";

type Show = "all" | "unanswered" | "contacts";

export function FrontDeskPage({ project }: { project: string }) {
  useTitle(`${project} · Front desk`);
  const { can } = useMe();
  const qc = useQueryClient();
  const [show, setShow] = useState<Show>("all");
  const desk = useQuery({ queryKey: ["desk", project], queryFn: () => mod2.desk(project) });
  const topics = useQuery({ queryKey: ["desk", project, "topics"], queryFn: () => mod2.deskTopics(project) });
  const chats = useQuery({ queryKey: ["desk", project, "chats", show], queryFn: () => mod2.deskChats(project, { unanswered: show === "unanswered", contacts: show === "contacts" }) });
  const models = useQuery({ queryKey: ["desk", project, "models"], queryFn: () => mod2.deskModels(project) });
  const save = useMutation({
    mutationFn: (c: DeskChange) => mod2.setDesk(project, c),
    onSuccess: (d) => {
      qc.setQueryData(["desk", project], d);
      toast({ title: "Saved. Visitors see it within five minutes." });
    },
  });
  const learn = useMutation({ mutationFn: () => mod2.deskLearn(project), onSuccess: () => qc.invalidateQueries({ queryKey: ["desk", project] }) });
  if (desk.isError && notOnBox(desk.error)) return <NotOnBox what="The front desk" />;
  const d = desk.data;
  const editable = can("apply:reversible");

  return (
    <Page wide>
      <PageHeader
        eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params: { project } }, { label: "Front desk" }]} />}
        title="Front desk"
        lede="A support assistant on your pages. It answers visitors from what your site says, and keeps what they ask."
        actions={
          d && editable && (
            <Button variant={d.settings.enabled ? "ghost" : "primary"} disabled={save.isPending} onClick={() => save.mutate({ enabled: !d.settings.enabled })}>
              {d.settings.enabled ? "Turn off" : "Turn on"}
            </Button>
          )
        }
      />
      {desk.isPending && <Skeleton className="mt-8 h-40" />}
      {desk.isError && <ProblemNote className="mt-8" error={desk.error} />}
      {save.isError && <ProblemNote className="mt-4" error={save.error} />}
      {d && (
        <>
          <StateLine danger={d.settings.enabled && !d.live}>{sentence(d)}</StateLine>
          {d.settings.enabled && !d.live && (
            <KeyForm m={chosen(models.data, d.settings.model)} onDone={() => qc.invalidateQueries({ queryKey: ["desk"] })} />
          )}

          <Group label="What visitors ask" aside="30 days">
            {topics.isPending && <Skeleton className="h-24" />}
            {topics.isError && <ProblemNote error={topics.error} />}
            {topics.isSuccess && topics.data.length === 0 && <p className="border-t border-rule py-4 text-[0.875rem] text-ink-3">Nobody has asked anything yet.</p>}
            {!!topics.data?.length && (
              <ul className="divide-y divide-rule border-y border-rule">
                {topics.data.map((t) => (
                  <li key={t.kind + t.topic} className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-6 py-3 text-[0.875rem]">
                    <span className="min-w-0">
                      <span className="text-ink">{t.topic}</span>
                      {t.kind !== "question" && <span className={cn("text-ink-3", t.kind === "problem" && "text-danger")}> · {t.kind}</span>}
                      <span className="mt-0.5 block text-[0.8125rem] text-ink-3 [overflow-wrap:anywhere]">“{t.example}”</span>
                    </span>
                    <span className="text-right">
                      <span className="block text-ink tnum">{int(t.messages)}</span>
                      {t.unanswered > 0 && <span className="block text-xs text-ink-3">{int(t.unanswered)} unanswered</span>}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </Group>

          <Group
            label="Conversations"
            aside={
              <Segmented
                label="Which conversations"
                value={show}
                onChange={setShow}
                options={[
                  { v: "all", label: "All" },
                  { v: "unanswered", label: "Unanswered" },
                  { v: "contacts", label: "Want a reply" },
                ]}
              />
            }
          >
            {chats.isPending && <Skeleton className="h-24" />}
            {chats.isError && <ProblemNote error={chats.error} />}
            {chats.isSuccess && chats.data.length === 0 && <p className="border-t border-rule py-4 text-[0.875rem] text-ink-3">None in the last 30 days.</p>}
            {!!chats.data?.length && (
              <ul className="divide-y divide-rule border-y border-rule">
                {chats.data.map((c) => (
                  <ChatRow key={c.id} c={c} />
                ))}
              </ul>
            )}
          </Group>

          <div className="grid gap-x-12 lg:grid-cols-2">
            <Group label="How it answers">
              {models.isError && <ProblemNote className="mb-3" error={models.error} />}
              {models.data && (
                <ModelChoice key={d.settings.model} current={d.settings.model} models={models.data} editable={editable} busy={save.isPending} onSave={(model) => save.mutate({ model })} onKey={() => qc.invalidateQueries({ queryKey: ["desk"] })} />
              )}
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
      )}
    </Page>
  );
}

function sentence(d: Desk) {
  if (!d.settings.enabled) return "The front desk is off.";
  if (!d.live) return "It’s on, but the box has no API key for its model, so visitors don’t see it.";
  const w = d.week;
  if (!w.chats) return "It’s on. No conversations in the last seven days.";
  return `${countWords(w.chats, "conversation", "conversations", true)} in the last seven days${w.unanswered ? `, ${countWords(w.unanswered, "question")} without an answer` : ""}${w.contacts ? `, ${countWords(w.contacts, "visitor")} waiting for a reply` : ""}.`;
}

function ChatRow({ c }: { c: DeskChat }) {
  const ms = c.messages ?? [];
  return (
    <li>
      <details>
        <summary className="grid cursor-pointer list-none grid-cols-[minmax(0,1fr)_auto] gap-x-6 py-3 text-[0.875rem] hover:bg-paper-hover [&::-webkit-details-marker]:hidden">
          <span className="min-w-0">
            <span className="block truncate text-ink">{ms.find((m) => m.question)?.question || "Left an email address"}</span>
            <span className="mt-0.5 block text-[0.8125rem] text-ink-3 [overflow-wrap:anywhere]">
              {[c.page, countWords(ms.length, "message"), c.test && "a test", c.email && `reply to ${c.email}`].filter(Boolean).join(" · ")}
            </span>
          </span>
          <span className="text-right text-xs text-ink-3" title={full(c.lastAt)}>{relative(c.lastAt)}</span>
        </summary>
        <Untrusted className="mb-4" label="Written by a visitor and the assistant. Shown as plain text.">
          <div className="space-y-3 px-3 py-3 text-[0.84375rem] whitespace-pre-wrap [overflow-wrap:anywhere]">
            {ms.map((m, i) => (
              <div key={i}>
                {m.question && <p className="font-[550] text-ink">{m.question}</p>}
                {m.reply && <p className="mt-0.5 text-ink-2">{m.reply}</p>}
              </div>
            ))}
          </div>
        </Untrusted>
      </details>
    </li>
  );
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

function SettingsForm({ d, editable, busy, onSave }: { d: Desk; editable: boolean; busy: boolean; onSave: (c: DeskChange) => void }) {
  const s = d.settings;
  const [name, setName] = useState(s.name ?? "");
  const [greeting, setGreeting] = useState(s.greeting ?? "");
  const [suggestions, setSuggestions] = useState((s.suggestions ?? []).join("\n"));
  const [notes, setNotes] = useState(s.notes ?? "");
  const [hide, setHide] = useState((s.hide ?? []).join("\n"));
  const [only, setOnly] = useState((s.only ?? []).join("\n"));
  return (
    <form
      className="space-y-4 border-t border-rule pt-4"
      onSubmit={(e) => {
        e.preventDefault();
        onSave({ name, greeting, notes, suggestions: lines(suggestions).slice(0, 4), hide: lines(hide), only: lines(only) });
      }}
    >
      <fieldset disabled={!editable} className="space-y-4">
        <label className="block">
          <span className="text-sm text-ink-2">Name</span>
          <Input value={name} maxLength={60} onChange={(e) => setName(e.target.value)} placeholder="The site’s name and “help”" className="mt-1" />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">First message</span>
          <Input value={greeting} maxLength={300} onChange={(e) => setGreeting(e.target.value)} placeholder="Hi! Ask me anything about…" className="mt-1" />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">Questions to offer, one a line (up to four)</span>
          <textarea value={suggestions} rows={3} onChange={(e) => setSuggestions(e.target.value)} className={area} />
        </label>
        <label className="block">
          <span className="text-sm text-ink-2">What it should know beyond your pages. Visitors can read it, so no secrets.</span>
          <textarea value={notes} rows={7} maxLength={20000} onChange={(e) => setNotes(e.target.value)} className={area} />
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
