// One conversation of the Front Desk, beside the list: what the visitor
// asked, what the assistant said, and an email back from you.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check, ChevronDown, ChevronUp, Trash2, Undo2, X } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { mailroomApi, mailroomQ, mod2, type DeskChat } from "@/api/modules";
import { Confirm } from "@/components/confirm";
import { MAIL_STATUS, MailStatus } from "@/components/email-parts";
import { Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { useMe } from "@/lib/me";
import { useShortcut } from "@/lib/shortcuts";
import { clock, dayKey, dayLabel, full } from "@/lib/time";

/** Unsent replies, so looking at another conversation doesn't lose one. */
const drafts = new Map<string, string>();

const icon = "grid size-8 shrink-0 place-items-center rounded-[7px] text-ink-3 transition-colors hover:bg-paper-hover hover:text-ink disabled:pointer-events-none disabled:opacity-35 [&_svg]:size-4";

export function ChatPanel({ id, first, onClose, onStep }: { id: string; first?: DeskChat; onClose: () => void; onStep: { prev?: () => void; next?: () => void } }) {
  const qc = useQueryClient();
  const { can } = useMe();
  const heading = useRef<HTMLHeadingElement>(null);
  const end = useRef<HTMLDivElement>(null);
  const [deleting, setDeleting] = useState(false);
  const chat = useQuery({ queryKey: ["desk-chat", id], queryFn: () => mod2.deskChat(id), placeholderData: first, refetchInterval: 15_000 });
  const c = chat.data;
  const changed = (n?: DeskChat) => {
    if (n) qc.setQueryData(["desk-chat", id], n);
    void qc.invalidateQueries({ queryKey: ["desk-chats"] });
    void qc.invalidateQueries({ queryKey: ["desk"] });
  };
  const wait = useMutation({ mutationFn: (waiting: boolean) => mod2.setDeskChat(id, waiting), onSuccess: changed });

  // Braces matter: an effect that returns what these return (a promise, in newer browsers) crashes the page.
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, [id]);
  const said = (c?.messages?.length ?? 0) + (c?.replies?.length ?? 0);
  useEffect(() => {
    void end.current?.scrollIntoView({ block: "nearest" });
  }, [id, said]);
  useShortcut("Escape", "Close the conversation", onClose);
  useShortcut("j", "Next conversation", () => onStep.next?.());
  useShortcut("k", "Previous conversation", () => onStep.prev?.());
  useShortcut("r", "Write a reply", () => document.getElementById("desk-reply")?.focus());

  return (
    <section
      aria-label="Conversation"
      onKeyDown={(e) => {
        // Shortcuts stay quiet in a field; Escape there leaves the field first.
        if (e.key === "Escape" && e.target instanceof HTMLElement && e.target.closest("input, textarea")) {
          e.stopPropagation();
          heading.current?.focus();
        }
      }}
      className="fixed inset-0 z-40 flex flex-col border-rule-2 bg-paper-raised sm:left-auto sm:w-[30rem] sm:border-l sm:shadow-overlay sm:animate-[sheet-from-right_var(--dur-tray)_var(--ease-tray)_both] lg:inset-y-2 lg:right-2 lg:rounded-r-[12px] xl:shadow-none"
    >
      <header className="border-b border-rule px-5 pt-3 pb-3.5">
        <div className="-mr-2 flex items-center gap-0.5">
          <button type="button" className={cn(icon, "-ml-2")} onClick={onStep.prev} disabled={!onStep.prev} aria-label="Previous conversation" title="Previous (K)">
            <ChevronUp />
          </button>
          <button type="button" className={icon} onClick={onStep.next} disabled={!onStep.next} aria-label="Next conversation" title="Next (J)">
            <ChevronDown />
          </button>
          <span className="flex-1" />
          {c?.email && can("apply:reversible") && (
            <Button size="sm" variant={c.waiting ? "secondary" : "ghost"} disabled={wait.isPending} onClick={() => wait.mutate(!c.waiting)}>
              {c.waiting ? <Check /> : <Undo2 />}
              {c.waiting ? "Mark as done" : "Mark as waiting"}
            </Button>
          )}
          {can("apply:irreversible") && (
            <button type="button" className={icon} onClick={() => setDeleting(true)} aria-label="Delete the conversation" title="Delete">
              <Trash2 />
            </button>
          )}
          <button type="button" className={icon} onClick={onClose} aria-label="Close" title="Close (Esc)">
            <X />
          </button>
        </div>
        <h2 ref={heading} tabIndex={-1} className="mt-1.5 truncate text-[1.0625rem] font-[600] tracking-[-0.01em] text-ink outline-hidden">
          {c ? c.email || "A visitor" : " "}
        </h2>
        {c && (
          <p className="mt-0.5 text-[0.8125rem] text-ink-3 [overflow-wrap:anywhere]">
            {c.email ? "Asked on " : "Left no address. Asked on "}
            <a href={`https://${c.host}${c.page}`} target="_blank" rel="noreferrer" className="text-ink-2 underline decoration-rule-3 underline-offset-[3px] hover:decoration-ink">
              {c.host}
              {c.page === "/" ? "" : c.page}
            </a>
            {c.visit && (
              <>
                {" · "}
                <Link to="/projects/$project/analytics/journeys" params={{ project: c.project }} search={{ visit: c.visit }} className="text-ink-2 underline decoration-rule-3 underline-offset-[3px] hover:decoration-ink">
                  See their visit
                </Link>
              </>
            )}
          </p>
        )}
        {c?.email && <Known project={c.project} email={c.email} />}
        {wait.isError && <ProblemNote className="mt-3" error={wait.error} />}
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 py-5" role="log" aria-label="Messages" tabIndex={0}>
        {chat.isPending && <Skeleton className="h-40" />}
        {chat.isError && <ProblemNote error={chat.error} />}
        {c && <Thread c={c} />}
        <div ref={end} />
      </div>

      {c && <Composer key={id} c={c} ready={!chat.isPlaceholderData} onSent={changed} />}

      <Confirm
        open={deleting}
        onClose={() => setDeleting(false)}
        title="Delete this conversation?"
        body="For a visitor who asks for it. What they wrote and what they were told are gone for good. Emails already sent stay sent."
        action="Delete conversation"
        run={() => mod2.deleteDeskChat(id)}
        done={() => {
          setDeleting(false);
          onClose();
          changed();
        }}
      />
    </section>
  );
}

/** What else the project knows about somebody who writes: what they bought and signed up for. */
function Known({ project, email }: { project: string; email: string }) {
  const found = useQuery({ queryKey: ["mailroom", project, "known", email], queryFn: () => mailroomApi.people({ project, search: email, limit: 5 }), staleTime: 60_000, retry: false });
  const status = useQuery({ ...mailroomQ.status(project), retry: false });
  const p = found.data?.items.find((x) => x.email === email.toLowerCase());
  if (!p) return null;
  const on = (p.topics ?? []).map((k) => status.data?.topics?.find((t) => t.key === k)?.name ?? k);
  const about = [p.bought?.length ? `Bought ${p.bought.join(", ")}` : "", on.length ? `Signed up for ${on.join(", ")}` : "", p.stopped ? "Unsubscribed" : ""].filter(Boolean).join(" · ");
  return (
    <p className="mt-1 text-[0.8125rem] text-ink-3">
      {about && `${about}. `}
      <Link to="/projects/$project/mailroom/people" params={{ project }} search={{ person: p.id }} className="text-ink-2 underline decoration-rule-3 underline-offset-[3px] hover:decoration-ink">
        See this person
      </Link>
    </p>
  );
}

type Line = { at: string; who: "visitor" | "assistant" | "team"; text: string; page?: string; unsure?: boolean; by?: string; subject?: string; status?: string; mail?: string; newDay?: boolean; moved?: string };

/** Everything said, in order: questions and answers come in pairs, emails between them by time. */
function linesOf(c: DeskChat): Line[] {
  const out: Line[] = [];
  for (const m of c.messages ?? []) {
    if (m.question) out.push({ at: m.at, who: "visitor", text: m.question, page: m.page });
    if (m.reply) out.push({ at: m.at, who: "assistant", text: m.reply, unsure: !m.answered });
  }
  for (const r of c.replies ?? []) out.push({ at: r.at, who: "team", text: r.text, by: r.by, subject: r.subject, status: r.status, mail: r.message });
  const sorted = out.map((l, i) => ({ l, i })).sort((a, b) => Date.parse(a.l.at) - Date.parse(b.l.at) || a.i - b.i).map((x) => x.l);
  let day = "";
  let page = c.page;
  return sorted.map((l) => {
    const newDay = dayKey(l.at) !== day;
    const moved = l.page && l.page !== page ? l.page : undefined;
    day = dayKey(l.at);
    page = l.page ?? page;
    return { ...l, newDay, moved };
  });
}

function Thread({ c }: { c: DeskChat }) {
  const { me } = useMe();
  const lines = linesOf(c);
  return (
    <ol className="flex flex-col gap-4">
      {lines.map((l, i) => {
        const mine = l.who !== "visitor";
        return (
          <li key={i} className="flex flex-col gap-4">
            {l.newDay && <p className="text-center text-xs text-ink-3">{dayLabel(l.at)}</p>}
            {l.moved && <p className="text-center text-xs text-ink-3 [overflow-wrap:anywhere]">Moved to {l.moved}</p>}
            <div className={cn("flex max-w-[88%] flex-col gap-1", mine ? "items-end self-end" : "items-start self-start")}>
              <div
                className={cn(
                  "rounded-[12px] px-3.5 py-2.5 text-[0.875rem] leading-[1.375rem] whitespace-pre-wrap text-ink [overflow-wrap:anywhere]",
                  l.who === "visitor" && "rounded-bl-[4px] bg-paper-press",
                  l.who === "assistant" && "rounded-br-[4px] border border-rule-2 bg-paper-raised text-ink-2",
                  l.who === "team" && "rounded-br-[4px] bg-brass-wash",
                )}
              >
                {l.text}
              </div>
              <p className="flex flex-wrap items-center gap-x-1.5 px-1 text-xs text-ink-3" title={full(l.at)}>
                {l.who === "visitor" ? "Visitor" : l.who === "assistant" ? "Assistant" : `${l.by === me?.personName ? "You" : l.by}, by email`}
                <span aria-hidden>·</span>
                <time dateTime={l.at}>{clock(l.at)}</time>
                {l.unsure && <span className="text-warn-ink">· had no answer</span>}
                {l.mail && l.status && l.status in MAIL_STATUS && (
                  <Link to="/projects/$project/email" params={{ project: c.project }} search={{ m: l.mail }} className="hover:text-ink">
                    <MailStatus status={l.status as keyof typeof MAIL_STATUS} className="text-xs" />
                  </Link>
                )}
              </p>
            </div>
          </li>
        );
      })}
      {c.email && (
        <li className="text-center text-xs text-ink-3 [overflow-wrap:anywhere]">
          {c.waiting ? `${c.email} is waiting for a reply` : c.replies?.length ? "Nobody is waiting" : "Marked as done"}
        </li>
      )}
    </ol>
  );
}

const Foot = ({ children }: { children: ReactNode }) => <footer className="border-t border-rule bg-paper-sunk/50 px-5 py-4 text-[0.8125rem] text-ink-3">{children}</footer>;

function Composer({ c, ready, onSent }: { c: DeskChat; ready: boolean; onSent: (c: DeskChat) => void }) {
  const { can } = useMe();
  const [text, setText] = useState(drafts.get(c.id) ?? "");
  const [subject, setSubject] = useState("");
  const write = (v: string) => {
    setText(v);
    if (v) drafts.set(c.id, v);
    else drafts.delete(c.id);
  };
  const send = useMutation({
    mutationFn: () => mod2.deskReply(c.id, text.trim(), subject.trim()),
    onSuccess: (n) => {
      write("");
      setSubject("");
      onSent(n);
    },
  });
  if (!c.email) return <Foot>This visitor left no email address, so there is nobody to write to.</Foot>;
  if (!can("apply:outbound")) return <Foot>You can read this, but your access doesn’t cover sending email.</Foot>;
  if (!ready) return <Foot> </Foot>;
  if (!c.answersTo) return <Mailbox c={c} onDone={onSent} />;
  const go = () => text.trim() && !send.isPending && send.mutate();
  return (
    <form
      className="border-t border-rule px-5 pt-3 pb-4"
      onSubmit={(e) => {
        e.preventDefault();
        go();
      }}
    >
      <div className="rounded-[10px] border border-rule-2 bg-paper transition-[border-color,box-shadow] focus-within:border-brass focus-within:shadow-[0_0_0_3px_var(--brass-wash)]">
        <label className="flex items-center gap-2 border-b border-rule px-3 text-[0.8125rem]">
          <span className="text-ink-3">Subject</span>
          <input value={subject} maxLength={200} onChange={(e) => setSubject(e.target.value)} placeholder="Re: your question" className="h-8 min-w-0 flex-1 bg-transparent text-ink outline-hidden placeholder:text-ink-3" />
        </label>
        <textarea
          id="desk-reply"
          aria-label={`Reply to ${c.email}`}
          value={text}
          rows={4}
          maxLength={10000}
          onChange={(e) => write(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !e.nativeEvent.isComposing) {
              e.preventDefault();
              go();
            }
          }}
          placeholder={`Write to ${c.email}`}
          className="block field-sizing-content max-h-64 min-h-24 w-full resize-none bg-transparent px-3 py-2.5 text-[0.875rem] leading-[1.375rem] text-ink outline-hidden placeholder:text-ink-3"
        />
      </div>
      {send.isError && <ProblemNote className="mt-3" error={send.error} />}
      <div className="mt-3 flex items-center justify-between gap-4">
        <p className="min-w-0 text-xs text-ink-3 [overflow-wrap:anywhere]">Sent from {c.from}. {c.answersTo === c.from ? "Their answer goes there too." : `Their answer goes to ${c.answersTo}.`}</p>
        <Button type="submit" variant="primary" disabled={!text.trim() || send.isPending} title="⌘↵ or Ctrl ↵">
          {send.isPending ? "Sending…" : "Send email"}
        </Button>
      </div>
    </form>
  );
}

/** A project whose email comes from the box's own domain: an answer there would reach nobody. */
function Mailbox({ c, onDone }: { c: DeskChat; onDone: (c: DeskChat) => void }) {
  const [to, setTo] = useState("");
  const save = useMutation({
    mutationFn: async () => {
      await mod2.setDesk(c.project, { replyTo: to.trim() });
      return mod2.deskChat(c.id);
    },
    onSuccess: onDone,
  });
  return (
    <Foot>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate();
        }}
      >
        <label htmlFor="desk-mailbox" className="text-[0.875rem] text-ink-2">
          Which mailbox should visitors’ answers go to? You say it once for {c.project}.
        </label>
        <div className="mt-2 flex gap-2">
          <Input id="desk-mailbox" type="email" required value={to} onChange={(e) => setTo(e.target.value)} placeholder={`hello@${c.host.replace(/^www\./, "")}`} />
          <Button type="submit" variant="primary" disabled={!to.trim() || save.isPending}>
            Save
          </Button>
        </div>
        {save.isError && <ProblemNote className="mt-3" error={save.error} />}
      </form>
    </Foot>
  );
}
