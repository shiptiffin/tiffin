// The Front Desk's conversations: one table to search, filter and read, a
// page at a time from the box, with the open one beside it. The same table
// serves one project and the whole box.
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { useEffect, useEffectEvent, useState, type ReactNode } from "react";
import { mod2, mq, type DeskChat } from "@/api/modules";
import { ChatPanel } from "@/components/desk-chat";
import { ShowMore } from "@/components/more";
import { Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { ProjectIcon } from "@/components/project-icon";
import { Segmented } from "@/components/segmented";
import { Select } from "@/components/ui/choice";
import { cn } from "@/lib/cn";
import { int } from "@/lib/format";
import { pagedQuery, pagedRows } from "@/lib/paged";
import { useShortcut } from "@/lib/shortcuts";
import { full, relative } from "@/lib/time";
import type { DeskKind, DeskSearch, DeskShow } from "@/routes/front-desk-search";

const kinds: Record<DeskKind, string> = { question: "Questions", problem: "Problems", request: "Requests", feedback: "Feedback", other: "Other" };
const kindWord: Record<DeskKind, string> = { question: "Question", problem: "Problem", request: "Request", feedback: "Feedback", other: "" };

/** Where a conversation stands, the most pressing first. */
function standing(c: DeskChat): { word: string; tone: string; dot: string } {
  if (c.waiting) return { word: "Needs a reply", tone: "font-[550] text-warn-ink", dot: "bg-warn" };
  if (c.replies?.length) return { word: "You replied", tone: "text-ink-2", dot: "bg-ok" };
  if ((c.messages ?? []).some((m) => !m.answered)) return { word: "No answer", tone: "text-ink-2", dot: "border-[1.5px] border-warn" };
  return { word: "Answered", tone: "text-ink-3", dot: "bg-rule-3" };
}

export function Inbox({ project, waiting, search, go }: { project?: string; waiting?: number; search: DeskSearch; go: (patch: Partial<DeskSearch>, replace?: boolean) => void }) {
  const { q = "", show, kind, chat } = search;
  const only = project ?? search.project;
  const boxWide = !project;
  const status = useQuery({ ...mq.deskStatus, enabled: boxWide });
  const list = useInfiniteQuery({
    ...pagedQuery(["desk-chats", only ?? "", q, show ?? "", kind ?? ""], (cursor, signal) => mod2.deskChats({ project: only, search: q, show, kind, cursor }, signal), { refetchInterval: 30_000 }),
    placeholderData: keepPreviousData,
  });
  const rows = pagedRows(list.data, (c) => c.id);
  const at = rows.findIndex((c) => c.id === chat);

  const [typed, setTyped] = useState(q);
  const find = useEffectEvent((v: string) => v.trim() !== q && go({ q: v.trim() || undefined, chat: undefined }, true));
  useEffect(() => {
    const t = setTimeout(() => find(typed), 250);
    return () => clearTimeout(t);
  }, [typed]);
  // Back, Forward and a topic's link change the search from outside.
  const [was, setWas] = useState(q);
  if (was !== q) {
    setWas(q);
    if (typed.trim() !== q) setTyped(q);
  }

  const open = (id?: string) => go({ chat: id }, !!chat);
  const step = (n: number) => (at >= 0 && rows[at + n] ? () => open(rows[at + n].id) : undefined);
  const close = () => {
    const id = chat;
    open(undefined);
    requestAnimationFrame(() => document.getElementById(`chat-${id}`)?.focus());
  };
  useShortcut("/", "Search conversations", () => document.getElementById("desk-search")?.focus());
  // Reading near the end of what is loaded fetches the next page, so J never stops short.
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = list;
  const near = at >= 0 && at >= rows.length - 3;
  useEffect(() => {
    if (near && hasNextPage && !isFetchingNextPage) void fetchNextPage();
  }, [near, hasNextPage, isFetchingNextPage, fetchNextPage]);

  const filtered = !!(q || show || kind || (boxWide && only));
  const shows: Array<{ value: DeskShow | "all"; label: ReactNode; short?: ReactNode; name?: string }> = [
    { value: "all", label: "All" },
    {
      value: "waiting",
      label: (
        <>
          Needs a reply{!!waiting && <span className="ml-1.5 rounded-full bg-warn-wash px-1.5 py-px text-xs font-[550] text-warn-ink tnum">{int(waiting)}</span>}
        </>
      ),
      short: `Needs a reply${waiting ? ` ${int(waiting)}` : ""}`,
      name: "Needs a reply",
    },
    { value: "unanswered", label: "No answer" },
    { value: "replied", label: "Replied" },
  ];

  return (
    <>
      <div className="@container mt-6">
      <div className="flex flex-wrap items-center gap-2.5">
        <label className="flex h-9 min-w-0 flex-[1_1_100%] items-center @4xl:flex-[1_1_15rem] gap-2 rounded-[8px] border border-rule-2 bg-paper-raised px-3 transition-colors focus-within:border-brass">
          <Search className="size-4 shrink-0 text-ink-3" aria-hidden />
          <input
            id="desk-search"
            type="search"
            value={typed}
            maxLength={200}
            onChange={(e) => setTyped(e.target.value)}
            placeholder="Search what was said, pages, email addresses"
            aria-label="Search conversations"
            className="h-full min-w-0 flex-1 bg-transparent text-[0.875rem] text-ink outline-hidden placeholder:text-ink-3"
          />
        </label>
        <Segmented label="Which conversations" value={show ?? "all"} options={shows} onChange={(v) => go({ show: v === "all" ? undefined : v, chat: undefined })} className="max-w-full overflow-x-auto" />
        <Select
          className="w-36"
          aria-label="Kind"
          value={kind ?? "all"}
          onValueChange={(v) => go({ kind: v === "all" ? undefined : (v as DeskKind), chat: undefined })}
          options={[{ value: "all", label: "Every kind" }, ...Object.entries(kinds).map(([value, label]) => ({ value, label }))]}
        />
        {boxWide && (
          <Select
            className="w-44"
            aria-label="Site"
            value={only ?? "all"}
            onValueChange={(v) => go({ project: v === "all" ? undefined : v, chat: undefined })}
            options={[{ value: "all", label: "Every site" }, ...(status.data?.desks ?? []).map((d) => ({ value: d.project, label: d.project }))]}
          />
        )}
      </div>
      </div>

      {list.isError && <ProblemNote className="mt-4" error={list.error} />}
      <div className="@container mt-4">
        <table className={cn("w-full table-fixed border-b border-rule text-[0.875rem] transition-opacity", list.isPlaceholderData && "opacity-60")}>
          <caption className="sr-only">Conversations, the latest first</caption>
          <thead>
            <tr className="border-b border-rule-2 text-left text-xs text-ink-3">
              <th scope="col" className="py-2 pr-4 pl-2 font-normal">Conversation</th>
              {boxWide && <th scope="col" className="hidden w-44 py-2 pr-4 font-normal @2xl:table-cell">Site</th>}
              <th scope="col" className="hidden w-52 py-2 pr-4 font-normal @4xl:table-cell">Visitor</th>
              <th scope="col" className="hidden w-32 py-2 pr-4 font-normal @md:table-cell">Status</th>
              <th scope="col" className="w-24 py-2 pr-2 text-right font-normal @md:w-28">Last active</th>
            </tr>
          </thead>
          <tbody>
            {list.isPending &&
              [0, 1, 2, 3, 4, 5].map((i) => (
                <tr key={i} className="border-b border-rule">
                  <td colSpan={5} className="py-3">
                    <Skeleton className="h-4 w-2/3" />
                    <Skeleton className="mt-2 h-3 w-1/3" />
                  </td>
                </tr>
              ))}
            {rows.map((c) => (
              <Row key={c.id} c={c} boxWide={boxWide} on={c.id === chat} onOpen={() => open(c.id)} />
            ))}
          </tbody>
        </table>
        {list.isSuccess && rows.length === 0 && (
          <div className="py-14 text-center">
            <p className="text-md text-ink">{filtered ? "No conversation matches." : "No conversations yet."}</p>
            <p className="mx-auto mt-1 max-w-[30rem] text-[0.875rem] text-ink-3">
              {show === "waiting" && !q && !kind ? "Nobody is waiting for a reply." : filtered ? "Search looks through both sides of every conversation of the last year." : "When a visitor asks something, it shows up here within seconds."}
            </p>
          </div>
        )}
      </div>
      <ShowMore query={list} auto label="Show more conversations" />
      {chat && <ChatPanel id={chat} first={rows[at]} onClose={close} onStep={{ prev: step(-1), next: step(1) }} />}
    </>
  );
}

function Row({ c, boxWide, on, onOpen }: { c: DeskChat; boxWide: boolean; on: boolean; onOpen: () => void }) {
  const ms = c.messages ?? [];
  const asked = ms.find((m) => m.question)?.question || "Left an email address";
  const s = standing(c);
  // What it is about: the problem or request in it, else how it began.
  const about = ms.find((m) => m.kind === "problem") ?? ms.find((m) => m.kind === "request") ?? ms[0];
  const kind = about?.kind === "problem" || about?.kind === "request" ? about.kind : undefined;
  const topic = about?.topic;
  return (
    <tr
      // The button names the row for keyboards and screen readers; the whole row takes a click.
      onClick={(e) => !(e.target instanceof Element && e.target.closest("a, button")) && onOpen()}
      className={cn("cursor-pointer border-b border-rule align-top transition-colors duration-[var(--dur-state)]", on ? "bg-paper-select" : "hover:bg-paper-hover")}
    >
      <td className="py-3 pr-4 pl-2">
        <button
          type="button"
          id={`chat-${c.id}`}
          onClick={onOpen}
          aria-current={on || undefined}
          className={cn("block w-full truncate text-left text-ink", c.waiting && "font-[600]")}
        >
          {asked}
        </button>
        <span className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[0.8125rem] text-ink-3">
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full @md:hidden", s.dot)} />
          <span className="truncate">
            <span className="@md:hidden">{s.word} · </span>
            {boxWide && <span className="@2xl:hidden">{c.project} · </span>}
            {kind && <span className={cn(kind === "problem" && "text-danger")}>{kindWord[kind]} · </span>}
            {[topic && topic !== "not answered" && topic !== "left a message" && topic, c.page, ms.length > 1 && `${int(ms.length)} messages`].filter(Boolean).join(" · ")}
          </span>
        </span>
      </td>
      {boxWide && (
        <td className="hidden py-3 pr-4 @2xl:table-cell">
          <span className="flex min-w-0 items-center gap-2 text-[0.8125rem] text-ink-2">
            <ProjectIcon project={c.project} size={18} />
            <span className="truncate">{c.project}</span>
          </span>
        </td>
      )}
      <td className="hidden truncate py-3 pr-4 text-[0.8125rem] @4xl:table-cell">{c.email ? <span className="text-ink-2" title={c.email}>{c.email}</span> : <span className="text-ink-3">No address left</span>}</td>
      <td className="hidden py-3 pr-4 @md:table-cell">
        <span className={cn("flex items-center gap-2 text-[0.8125rem] whitespace-nowrap", s.tone)}>
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full", s.dot)} />
          {s.word}
        </span>
      </td>
      <td className="py-3 pr-2 text-right text-[0.8125rem] whitespace-nowrap text-ink-3 tnum" title={full(c.lastAt)}>{relative(c.lastAt)}</td>
    </tr>
  );
}
