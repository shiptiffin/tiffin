// Everyone a project knows: one table to search and filter, a page at a time
// from the box, with the open person beside it. The same table serves one
// project and the whole box.
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronDown, ChevronUp, Download, Search, Trash2, X } from "lucide-react";
import { useEffect, useEffectEvent, useRef, useState, type ReactNode } from "react";
import { mailroomApi, mailroomQ, type MailHappened, type MailPerson, type MailSend, type MailTopic } from "@/api/modules";
import { q as api } from "@/api/queries";
import { Confirm } from "@/components/confirm";
import { Facts, Group, Rows } from "@/components/health-kit";
import { DontSend } from "@/components/mail-parts";
import { ShowMore } from "@/components/more";
import { Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { ProjectIcon } from "@/components/project-icon";
import { Segmented } from "@/components/segmented";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/choice";
import { cn } from "@/lib/cn";
import { happened, peopleCSV, personStands, plain } from "@/lib/mailroom";
import { useMe } from "@/lib/me";
import { pagedQuery, pagedRows } from "@/lib/paged";
import { useShortcut } from "@/lib/shortcuts";
import { clock, dayKey, dayLabel, full, longDay, relative } from "@/lib/time";
import type { PeopleSearch, PeopleShow } from "@/routes/mailroom-search";

const nameOf = (topics: MailTopic[] | null | undefined) => (key: string) => topics?.find((t) => t.key === key)?.name ?? plain(key);

export function People({ project, topics, search, go }: { project?: string; topics?: MailTopic[]; search: PeopleSearch; go: (patch: Partial<PeopleSearch>, replace?: boolean) => void }) {
  const { q = "", show, topic, person } = search;
  const only = project ?? search.project;
  const boxWide = !project;
  const projects = useQuery({ ...api.projects, enabled: boxWide });
  const filter = { project: only, search: q, topic, show };
  const list = useInfiniteQuery({
    ...pagedQuery(["mailroom", only ?? "", "people", q, show ?? "", topic ?? ""], (cursor, signal) => mailroomApi.people({ ...filter, cursor }, signal), { refetchInterval: 60_000 }),
    placeholderData: keepPreviousData,
  });
  const rows = pagedRows(list.data, (p) => `${p.project}/${p.id}`);
  const at = rows.findIndex((p) => p.id === person);
  const topicName = nameOf(topics);

  const [typed, setTyped] = useState(q);
  const find = useEffectEvent((v: string) => v.trim() !== q && go({ q: v.trim() || undefined, person: undefined, of: undefined }, true));
  useEffect(() => {
    const t = setTimeout(() => find(typed), 250);
    return () => clearTimeout(t);
  }, [typed]);
  const [was, setWas] = useState(q);
  if (was !== q) {
    setWas(q);
    if (typed.trim() !== q) setTyped(q);
  }

  const open = (p?: MailPerson) => go({ person: p?.id, of: boxWide ? p?.project : undefined }, !!person);
  const step = (n: number) => (at >= 0 && rows[at + n] ? () => open(rows[at + n]) : undefined);
  const close = () => {
    const id = person;
    open(undefined);
    requestAnimationFrame(() => document.getElementById(`person-${id}`)?.focus());
  };
  useShortcut("/", "Search people", () => document.getElementById("people-search")?.focus());
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = list;
  const near = at >= 0 && at >= rows.length - 3;
  useEffect(() => {
    if (near && hasNextPage && !isFetchingNextPage) void fetchNextPage();
  }, [near, hasNextPage, isFetchingNextPage, fetchNextPage]);

  // The whole list as it is filtered, not only the pages on screen.
  const save = useMutation({
    mutationFn: async () => {
      const all: MailPerson[] = [];
      let cursor: string | undefined;
      do {
        const p = await mailroomApi.people({ ...filter, limit: 200, cursor });
        all.push(...p.items);
        cursor = p.nextCursor || undefined;
      } while (cursor);
      const url = URL.createObjectURL(new Blob([peopleCSV(all)], { type: "text/csv;charset=utf-8" }));
      const a = document.createElement("a");
      a.href = url;
      a.download = `${only ?? "all"}-people-${dayKey(new Date().toISOString())}.csv`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 10_000);
    },
    onError: () => toast({ tone: "danger", title: "The list couldn’t be saved. Try again." }),
  });

  const filtered = !!(q || show || topic || (boxWide && only));
  const shows: Array<{ value: PeopleShow | "all"; label: string }> = [
    { value: "all", label: "Everyone" },
    { value: "joined", label: "Signed up" },
    { value: "bought", label: "Bought" },
    { value: "left", label: "Left" },
  ];
  const drop = { person: undefined, of: undefined };
  return (
    <>
      <div className="@container mt-6">
        <div className="flex flex-wrap items-center gap-2.5">
          <label className="flex h-9 min-w-0 flex-[1_1_100%] items-center gap-2 rounded-[8px] border border-rule-2 bg-paper-raised px-3 transition-colors focus-within:border-brass @4xl:flex-[1_1_15rem]">
            <Search className="size-4 shrink-0 text-ink-3" aria-hidden />
            <input
              id="people-search"
              type="search"
              value={typed}
              maxLength={200}
              onChange={(e) => setTyped(e.target.value)}
              placeholder="Search by email address or name"
              aria-label="Search people"
              className="h-full min-w-0 flex-1 bg-transparent text-[0.875rem] text-ink outline-hidden placeholder:text-ink-3"
            />
          </label>
          <Segmented label="Which people" value={show ?? "all"} options={shows} onChange={(v) => go({ show: v === "all" ? undefined : v, ...drop })} className="max-w-full overflow-x-auto" />
          {(topics?.length ?? 0) > 1 && (
            <Select
              className="w-44"
              aria-label="Topic"
              value={topic ?? "*"}
              onValueChange={(v) => go({ topic: v === "*" ? undefined : v, ...drop })}
              options={[{ value: "*", label: "Every topic" }, ...topics!.map((t) => ({ value: t.key, label: t.name }))]}
            />
          )}
          {boxWide && (
            <Select
              className="w-44"
              aria-label="Site"
              value={only ?? "*"}
              onValueChange={(v) => go({ project: v === "*" ? undefined : v, ...drop })}
              options={[{ value: "*", label: "Every site" }, ...(projects.data ?? []).map((p) => ({ value: p.name, label: p.name }))]}
            />
          )}
          {rows.length > 0 && (
            <Button size="icon" variant="ghost" disabled={save.isPending} aria-label="Save this list as CSV" title="Save this list as CSV" onClick={() => save.mutate()}>
              <Download />
            </Button>
          )}
        </div>
      </div>

      {list.isError && <ProblemNote className="mt-4" error={list.error} />}
      <div className="@container mt-4">
        <table className={cn("w-full table-fixed border-b border-rule text-[0.875rem] transition-opacity", list.isPlaceholderData && "opacity-60")}>
          <caption className="sr-only">People, the newest first</caption>
          <thead>
            <tr className="border-b border-rule-2 text-left text-xs text-ink-3">
              <th scope="col" className="py-2 pr-4 pl-2 font-normal">Person</th>
              {boxWide && <th scope="col" className="hidden w-44 py-2 pr-4 font-normal @2xl:table-cell">Site</th>}
              <th scope="col" className="hidden w-60 py-2 pr-4 font-normal @md:table-cell">Signed up for</th>
              <th scope="col" className="hidden w-44 py-2 pr-4 font-normal @4xl:table-cell">Bought</th>
              <th scope="col" className="w-24 py-2 pr-2 text-right font-normal @md:w-28">Known since</th>
            </tr>
          </thead>
          <tbody>
            {list.isPending &&
              [0, 1, 2, 3, 4, 5].map((i) => (
                <tr key={i} className="border-b border-rule">
                  <td colSpan={5} className="py-3">
                    <Skeleton className="h-4 w-1/2" />
                  </td>
                </tr>
              ))}
            {rows.map((p) => (
              <Row key={`${p.project}/${p.id}`} p={p} boxWide={boxWide} on={p.id === person} topicName={topicName} onOpen={() => open(p)} />
            ))}
          </tbody>
        </table>
        {list.isSuccess && rows.length === 0 && (
          <div className="py-14 text-center">
            <p className="text-md text-ink">{filtered ? "Nobody matches." : "Nobody yet."}</p>
            <p className="mx-auto mt-1 max-w-[30rem] text-[0.875rem] text-ink-3">
              {show === "left" && !q ? "Nobody has left. Long may it last." : filtered ? "Search looks at email addresses and names." : "People show up here when they sign up, buy something, or leave their address at the front desk."}
            </p>
          </div>
        )}
      </div>
      <ShowMore query={list} auto label="Show more people" />
      {person && (project ?? search.of) && <PersonPanel key={person} project={(project ?? search.of)!} id={person} first={rows[at]} onClose={close} onStep={{ prev: step(-1), next: step(1) }} />}
    </>
  );
}

const DOT = { on: "bg-ok", wait: "border-[1.5px] border-warn", quiet: "bg-rule-3" };

function Row({ p, boxWide, on, topicName, onOpen }: { p: MailPerson; boxWide: boolean; on: boolean; topicName: (k: string) => string; onOpen: () => void }) {
  const s = personStands(p);
  const topics = (p.topics ?? []).map(topicName).join(", ");
  const bought = (p.bought ?? []).map(plain).join(", ");
  return (
    <tr
      onClick={(e) => !(e.target instanceof Element && e.target.closest("a, button")) && onOpen()}
      className={cn("cursor-pointer border-b border-rule align-top transition-colors duration-[var(--dur-state)]", on ? "bg-paper-select" : "hover:bg-paper-hover")}
    >
      <td className="py-3 pr-4 pl-2">
        <button type="button" id={`person-${p.id}`} onClick={onOpen} aria-current={on || undefined} className="block w-full truncate text-left text-ink">
          {p.email}
          {p.name && <span className="ml-2.5 text-[0.8125rem] text-ink-3 max-sm:hidden">{p.name}</span>}
        </button>
        <span className="mt-0.5 block truncate text-[0.8125rem] text-ink-3 @md:hidden">{[p.name, topics || s.word, boxWide && p.project].filter(Boolean).join(" · ")}</span>
      </td>
      {boxWide && (
        <td className="hidden py-3 pr-4 @2xl:table-cell">
          <span className="flex min-w-0 items-center gap-2 text-[0.8125rem] text-ink-2">
            <ProjectIcon project={p.project} size={18} />
            <span className="truncate">{p.project}</span>
          </span>
        </td>
      )}
      <td className="hidden py-3 pr-4 text-[0.8125rem] @md:table-cell" title={topics}>
        <span className={cn("flex min-w-0 items-center gap-2", s.tone === "wait" ? "text-warn-ink" : s.tone === "on" ? "text-ink-2" : "text-ink-3")}>
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full", DOT[s.tone])} />
          <span className="truncate">{topics || s.word}</span>
        </span>
      </td>
      <td className="hidden truncate py-3 pr-4 text-[0.8125rem] text-ink-2 @4xl:table-cell" title={bought}>{bought}</td>
      <td className="py-3 pr-2 text-right text-[0.8125rem] whitespace-nowrap text-ink-3 tnum" title={full(p.since)}>{relative(p.since)}</td>
    </tr>
  );
}

const icon = "grid size-8 shrink-0 place-items-center rounded-[7px] text-ink-3 transition-colors hover:bg-paper-hover hover:text-ink disabled:pointer-events-none disabled:opacity-35 [&_svg]:size-4";

/** One person: what is coming to them, and everything that happened, the newest first. */
function PersonPanel({ project, id, first, onClose, onStep }: { project: string; id: string; first?: MailPerson; onClose: () => void; onStep: { prev?: () => void; next?: () => void } }) {
  const qc = useQueryClient();
  const { can } = useMe();
  const heading = useRef<HTMLHeadingElement>(null);
  const [ask, setAsk] = useState<"stop" | "forget" | null>(null);
  const person = useQuery(mailroomQ.person(project, id));
  const status = useQuery(mailroomQ.status(project));
  const p = person.data;
  const told = useQuery({ ...mailroomQ.announcements(project), enabled: !!p?.emails?.some((s) => s.announcement), refetchInterval: false });
  // Every email that can be named by its subject: the automatic ones and the announcements.
  const emails: Known = [...(status.data?.emails ?? []), ...(told.data ?? []).map((a) => ({ name: a.id, subject: a.subject }))];
  const about: MailPerson | undefined = p ?? first;
  const topicName = nameOf(status.data?.topics);
  const refresh = () => void qc.invalidateQueries({ queryKey: ["mailroom"] });
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, [id]);
  useShortcut("Escape", "Close the person", onClose);
  useShortcut("j", "Next person", () => onStep.next?.());
  useShortcut("k", "Previous person", () => onStep.prev?.());

  const coming = (p?.emails ?? []).filter((s) => s.state === "planned" || s.state === "handed").reverse();
  const facts = Object.entries(p?.facts ?? {});
  const stands = about && personStands(about);
  return (
    <section
      aria-label="Person"
      className="fixed inset-0 z-40 flex flex-col border-rule-2 bg-paper-raised sm:left-auto sm:w-[30rem] sm:animate-[sheet-from-right_var(--dur-tray)_var(--ease-tray)_both] sm:border-l sm:shadow-overlay lg:inset-y-2 lg:right-2 lg:rounded-r-[12px] xl:shadow-none"
    >
      <header className="border-b border-rule px-5 pt-3 pb-4">
        <div className="-mr-2 flex items-center gap-0.5">
          <button type="button" className={cn(icon, "-ml-2")} onClick={onStep.prev} disabled={!onStep.prev} aria-label="Previous person" title="Previous (K)">
            <ChevronUp />
          </button>
          <button type="button" className={icon} onClick={onStep.next} disabled={!onStep.next} aria-label="Next person" title="Next (J)">
            <ChevronDown />
          </button>
          <span className="flex-1" />
          {p && !p.stopped && (!!p.topics?.length || p.asked || coming.length > 0) && can("apply:reversible") && (
            <Button size="sm" variant="ghost" onClick={() => setAsk("stop")}>
              Unsubscribe…
            </Button>
          )}
          {p && can("apply:irreversible") && (
            <button type="button" className={icon} onClick={() => setAsk("forget")} aria-label="Delete this person" title="Delete">
              <Trash2 />
            </button>
          )}
          <button type="button" className={icon} onClick={onClose} aria-label="Close" title="Close (Esc)">
            <X />
          </button>
        </div>
        <h2 ref={heading} tabIndex={-1} className="mt-1.5 truncate text-[1.0625rem] font-[600] tracking-[-0.01em] text-ink outline-hidden">
          {about ? about.name || about.email : " "}
        </h2>
        {about && stands && (
          <p className="mt-0.5 text-[0.8125rem] text-ink-3 [overflow-wrap:anywhere]">
            {[about.name && about.email, about.topics?.length ? `On ${about.topics.map(topicName).join(", ")}` : stands.word].filter(Boolean).join(" · ")}
          </p>
        )}
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pt-5 pb-10" tabIndex={0} aria-label="What happened">
        {person.isPending && <Skeleton className="h-48" />}
        {person.isError && <ProblemNote error={person.error} />}
        {coming.length > 0 && (
          <Group label="Coming up" flush className="mb-8">
            <Rows>
              {coming.map((s) => (
                <li key={s.id} className="flex items-center gap-3 py-2.5">
                  <div className="min-w-0 flex-1">
                    <EmailName project={project} s={s} emails={emails} />
                    <p className="mt-0.5 text-[0.8125rem] text-ink-3" title={full(s.at)}>
                      {s.state === "handed" ? "On its way" : `${dayLabel(s.at)}, ${clock(s.at)}`}
                      {s.trouble && `. Trying again: ${s.trouble}`}
                    </p>
                  </div>
                  {s.state === "planned" && <DontSend project={project} send={s} />}
                </li>
              ))}
            </Rows>
          </Group>
        )}
        {facts.length > 0 && (
          <Group label="What they gave" flush className="mb-8">
            <Facts narrow items={facts.map(([k, v]) => [plain(k), /^\d{4}-\d\d-\d\d$/.test(v) ? <time key={k} dateTime={v}>{longDay(`${v}T12:00:00`)}</time> : v])} />
          </Group>
        )}
        {p && <Story project={project} history={p.history ?? []} sends={(p.emails ?? []).filter((s) => s.state === "sent" || s.state === "skipped")} emails={emails} topicName={topicName} />}
      </div>

      <Confirm
        open={ask === "stop"}
        onClose={() => setAsk(null)}
        tone="normal"
        title="Unsubscribe this person?"
        body="They get none of these emails until they sign up again themselves. Receipts and sign-in links still arrive."
        action="Unsubscribe"
        cancel="Cancel"
        run={() => mailroomApi.stop(project, id)}
        done={() => {
          setAsk(null);
          refresh();
          toast({ title: "Unsubscribed." });
        }}
      />
      <Confirm
        open={ask === "forget"}
        onClose={() => setAsk(null)}
        title="Delete this person?"
        body="For somebody who asks for it. What they agreed to and what was sent to them is gone for good, and nothing is ever sent to their address again. Orders and front desk conversations stay where they are."
        action="Delete person"
        run={() => mailroomApi.forget(project, id)}
        done={() => {
          setAsk(null);
          onClose();
          refresh();
          toast({ title: "Deleted." });
        }}
      />
    </section>
  );
}

type Known = Array<{ name: string; subject?: string }>;
const subjectOf = (s: MailSend, emails: Known) => s.subject || emails.find((e) => e.name === (s.email || s.announcement))?.subject || (s.email ? plain(s.email) : "An announcement");

/** An email by its subject, linked to its page. */
function EmailName({ project, s, emails }: { project: string; s: MailSend; emails: Known }) {
  const words = subjectOf(s, emails);
  const cls = "text-[0.875rem] text-ink hover:underline hover:decoration-rule-3 hover:underline-offset-4";
  if (s.email && emails.some((e) => e.name === s.email))
    return (
      <Link to="/projects/$project/mailroom/emails/$email" params={{ project, email: s.email }} className={cls}>
        {words}
      </Link>
    );
  if (s.announcement?.startsWith("ann_"))
    return (
      <Link to="/projects/$project/mailroom/announcements/$announcement" params={{ project, announcement: s.announcement }} className={cls}>
        {words}
      </Link>
    );
  return <span className="text-[0.875rem] text-ink">{words}</span>;
}

/** What they did and what they were sent, on one line in time. */
function Story({ project, history, sends, emails, topicName }: { project: string; history: MailHappened[]; sends: MailSend[]; emails: Known; topicName: (k: string) => string }) {
  type Entry = { at: string; key: string; dot: string; body: ReactNode };
  const did: Entry[] = history.map((h, i) => {
    const w = happened(h, topicName);
    const bad = h.what === "complained";
    const gone = h.what === "left" || h.what === "stopped";
    return {
      at: h.at,
      key: `h${i}`,
      dot: bad ? "bg-danger" : h.what === "bought" ? "bg-brass" : gone ? "bg-ink-4" : h.what === "asked" || h.what === "changed" ? "border-[1.5px] border-ink-4 bg-paper-raised" : "bg-ok",
      body: (
        <>
          <p className={cn("text-[0.875rem]", bad ? "text-danger" : "text-ink")}>
            {w.text}
            {h.chat && (
              <>
                {". "}
                <Link to="/projects/$project/front-desk" params={{ project }} search={{ chat: h.chat }} className="text-ink-2 underline decoration-rule-3 underline-offset-[3px] hover:decoration-ink">
                  Read it
                </Link>
              </>
            )}
          </p>
          {w.quote && <p className="mt-1 border-l-2 border-rule-2 pl-2.5 text-[0.8125rem] text-ink-2 [overflow-wrap:anywhere]">{w.quote}</p>}
          {w.note && <p className="mt-0.5 text-[0.8125rem] text-ink-3 [overflow-wrap:anywhere]">{w.note.charAt(0).toUpperCase() + w.note.slice(1)}</p>}
        </>
      ),
    };
  });
  const got: Entry[] = sends.map((s) => ({
    at: s.doneAt ?? s.at,
    key: s.id,
    dot: "border-[1.5px] border-rule-3 bg-paper-raised",
    body:
      s.state === "sent" ? (
        <p className="text-[0.875rem] text-ink-2">
          Got “<EmailName project={project} s={s} emails={emails} />”
        </p>
      ) : (
        <>
          <p className="text-[0.875rem] text-ink-3">Didn’t get “{subjectOf(s, emails)}”</p>
          {s.why && <p className="mt-0.5 text-[0.8125rem] text-ink-3">{s.why}</p>}
        </>
      ),
  }));
  const all = [...did, ...got].sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
  if (!all.length) return null;
  return (
    <Group label="What happened" flush>
      <ol className="mt-1">
        {all.map((x, i) => {
          const day = dayKey(x.at);
          return (
            <li key={x.key} className="relative pb-5 pl-6 last:pb-0">
              {i < all.length - 1 && <span aria-hidden className="absolute top-3 bottom-[-0.375rem] left-[4px] w-px bg-rule-2" />}
              <span aria-hidden className={cn("absolute top-[6px] left-0 size-[9px] rounded-full ring-4 ring-paper-raised", x.dot)} />
              {(i === 0 || dayKey(all[i - 1].at) !== day) && <p className="mb-1 text-xs leading-5 text-ink-3">{dayLabel(x.at)}</p>}
              <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3">
                <div className="min-w-0">{x.body}</div>
                <time dateTime={x.at} title={full(x.at)} className="pt-px text-[0.75rem] text-ink-3 tnum">
                  {clock(x.at)}
                </time>
              </div>
            </li>
          );
        })}
      </ol>
    </Group>
  );
}
