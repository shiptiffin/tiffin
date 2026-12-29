// The Mailroom: the people who signed up, the emails that go to them by
// themselves, and announcements. The emails' words are the project's own,
// in tiffin.config.ts or its code; here you see them and what came of them.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Megaphone, Pause, Play } from "lucide-react";
import { useState, type ReactNode } from "react";
import { notOnBox } from "@/api/client";
import { mailroomApi, mailroomQ, type Announcement, type MailEmail, type MailroomStatus } from "@/api/modules";
import { CodeBox } from "@/components/analytics-kit";
import { useTitle } from "@/components/favicon";
import { Group, Rows, StateLine } from "@/components/health-kit";
import { LetterThumb } from "@/components/letter";
import { People } from "@/components/mail-people";
import { Crumbs, Empty, NotOnBox, Page, PageHeader, Skeleton, Step, Tabs } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { count, int } from "@/lib/format";
import { announcementStands, emailCame, flowsOf, flowTitle, mailroomWords, whenShort, type Flow } from "@/lib/mailroom";
import { useMe } from "@/lib/me";
import { clock, dayLabel, full, relative } from "@/lib/time";
import type { PeopleSearch } from "@/routes/mailroom-search";

type Tab = "emails" | "people" | "announcements";

const CONFIG = `services: {
  mailroom: {
    topics: {
      tips: { name: "Study tips", about: "Once a week" },
    },
    emails: {
      welcome: {
        joins: "tips",
        subject: "Your first tip",
        words: \`
          Hi {name|there},

          Do ten questions **before** you read.

          [Try ten now](/practice)
        \`,
      },
    },
  },
},`;

const form = (path: string) => `<form method="post" action="${path}">
  <input type="email" name="email" required placeholder="you@example.com">
  <button>Sign up</button>
</form>`;

/** Every project's people in one list, and what is set once for the whole box. */
export function BoxMailroomPage({ search }: { search: PeopleSearch }) {
  useTitle("Mailroom");
  const navigate = useNavigate();
  const box = useQuery(mailroomQ.box);
  const [editing, setEditing] = useState(false);
  const { can } = useMe();
  if (box.isError && notOnBox(box.error)) return <NotOnBox what="The Mailroom" />;
  return (
    <div className={cn(search.person && "xl:pr-[29rem]")}>
      <Page full>
        <PageHeader title="Mailroom" lede="Everyone who signed up, bought something or wrote to you, on every site." />
        {box.data?.held && <Held why={box.data.held} />}
        {box.data && !editing && (
          <p className="mt-4 max-w-[46rem] text-[0.8125rem] text-ink-3">
            {box.data.address ? `Every email ends with your postal address: ${box.data.address}. ` : "There is no postal address under your emails yet. US law asks for one; a PO box will do. "}
            {can("apply:reversible") && (
              <button type="button" onClick={() => setEditing(true)} className="text-ink-2 underline decoration-rule-3 underline-offset-[3px] hover:decoration-ink">
                {box.data.address ? "Change it" : "Add it"}
              </button>
            )}
          </p>
        )}
        {box.data && editing && <Address now={box.data.address} onDone={() => setEditing(false)} />}
        <People search={search} go={(patch, replace) => void navigate({ to: "/mailroom", search: { ...search, ...patch }, replace, resetScroll: false })} />
      </Page>
    </div>
  );
}

export function MailroomPage({ project, tab, search }: { project: string; tab: Tab; search: PeopleSearch }) {
  useTitle(`${project} · Mailroom`);
  const navigate = useNavigate();
  const status = useQuery(mailroomQ.status(project));
  if (status.isError && notOnBox(status.error)) return <NotOnBox what="The Mailroom" />;
  const s = status.data;
  const params = { project };
  return (
    <div className={cn(search.person && "xl:pr-[29rem]")}>
      <Page full={tab === "people"} wide>
        <PageHeader
          eyebrow={<Crumbs items={[{ label: project, to: "/projects/$project", params }, { label: "Mailroom" }]} />}
          title="Mailroom"
          actions={tab === "emails" && s?.on && s.emails?.length ? <PauseAll project={project} s={s} /> : undefined}
        >
          <Tabs
            items={[
              { to: "/projects/$project/mailroom", params, label: "Emails", exact: true },
              { to: "/projects/$project/mailroom/people", params, label: "People" },
              { to: "/projects/$project/mailroom/announcements", params, label: "Announcements" },
            ]}
          />
        </PageHeader>
        {status.isPending && <Skeleton className="mt-8 h-60" />}
        {status.isError && <ProblemNote className="mt-8" error={status.error} />}
        {s && tab === "emails" && (s.on ? <Emails project={project} s={s} /> : <Start />)}
        {tab === "people" && (
          <People
            project={project}
            topics={s?.topics ?? undefined}
            search={search}
            go={(patch, replace) => void navigate({ to: "/projects/$project/mailroom/people", params, search: { ...search, ...patch }, replace, resetScroll: false })}
          />
        )}
        {s && tab === "announcements" && (s.on ? <Announcements project={project} s={s} /> : <Start />)}
      </Page>
    </div>
  );
}

// ------------------------------------------------------------------ emails

function Emails({ project, s }: { project: string; s: MailroomStatus }) {
  const flows = flowsOf(s.emails ?? []);
  return (
    <>
      <StateLine className="mt-7">
        {mailroomWords(s)}
        {s.sells && s.bought > 0 && ` ${count(s.bought, "person", "people")} bought after an email.`}
      </StateLine>
      {s.sells && s.bought > 0 && <p className="mt-1.5 text-[0.8125rem] text-ink-3">Within a week of it. Some would have anyway.</p>}
      <Needs project={project} s={s} />

      {/* Short lines sit side by side, long ones take the width. */}
      <div className="flex flex-wrap gap-x-14">
        {flows.map((f) => (
          <FlowLine key={f.key} project={project} f={f} />
        ))}
      </div>
      {flows.length === 0 && (
        <Empty className="mt-9" title="No email goes out by itself yet.">
          A welcome is a good first one. Add it under <code className="font-mono text-[0.8125rem] text-ink-2">emails</code> in tiffin.config.ts.
          <div className="mt-4 text-left">
            <CodeBox name="tiffin.config.ts" code={CONFIG} />
          </div>
        </Empty>
      )}

      {!!s.topics?.length && <Topics project={project} s={s} />}
    </>
  );
}

/** One start and its emails on a line in time. */
function FlowLine({ project, f }: { project: string; f: Flow }) {
  const day = (f.emails[0].starts === "date" || f.emails[0].starts === "ends") && f.emails.some((e) => e.offset < 0) && !f.emails.some((e) => e.offset === 0);
  const after = f.emails.findIndex((e) => e.offset > 0);
  const at = after < 0 ? f.emails.length : after;
  const stops: Array<MailEmail | null> = day ? [...f.emails.slice(0, at), null, ...f.emails.slice(at)] : f.emails;
  return (
    <section className="mt-11 max-w-full min-w-0 max-sm:w-full" aria-label={flowTitle(f)}>
      <h2 className="text-[1rem] font-[550] tracking-[-0.005em] text-ink">{flowTitle(f)}</h2>
      <ol className="mt-4 flex max-sm:flex-col sm:-mx-2 sm:overflow-x-auto sm:px-2 sm:pb-3">
        {stops.map((e, i) => {
          const last = i === stops.length - 1;
          return (
            <li key={e?.name ?? "day"} className={cn("relative max-sm:pb-6 max-sm:pl-6 sm:shrink-0", e ? "sm:w-[13.25rem]" : "sm:w-28", last ? "max-sm:pb-0" : "")}>
              {/* The line to the next one, and this one's place on it. */}
              {!last && <span aria-hidden className="absolute bg-rule-2 max-sm:top-3 max-sm:bottom-[-0.375rem] max-sm:left-[4px] max-sm:w-px sm:hidden" />}
              <span aria-hidden className={cn("absolute top-[5px] left-0 size-[9px] rounded-full ring-4 ring-paper", e ? (e.paused ? "bg-rule-3" : "bg-brass") : "border-[1.5px] border-ink-4 bg-paper")} />
              <p className="flex items-center gap-2.5 text-[0.8125rem] leading-[1.125rem] whitespace-nowrap text-ink-3 sm:pl-[17px]">
                {e ? whenShort(e) : "The day"}
                {!last && <span aria-hidden className="mr-2 h-px flex-1 bg-rule-2 max-sm:hidden" />}
              </p>
              {e && <EmailCard project={project} e={e} />}
            </li>
          );
        })}
      </ol>
    </section>
  );
}

function EmailCard({ project, e }: { project: string; e: MailEmail }) {
  const look = useQuery(mailroomQ.preview(project, e.name));
  const subject = look.data?.subject || e.subject;
  return (
    <Link
      to="/projects/$project/mailroom/emails/$email"
      params={{ project, email: e.name }}
      className="group mt-3 grid grid-cols-[5.5rem_minmax(0,1fr)] gap-x-4 rounded-[8px] sm:mr-5 sm:block"
    >
      {look.data?.html ? (
        <LetterThumb html={look.data.html} className={cn("h-24 transition-[transform,box-shadow] duration-[var(--dur-state)] group-hover:-translate-y-0.5 group-hover:shadow-raised sm:h-52", e.paused && "opacity-55")} />
      ) : look.isPending ? (
        <Skeleton className="h-24 rounded-[8px] sm:h-52" />
      ) : (
        <span className="grid h-24 place-items-center rounded-[8px] border border-dashed border-rule-3 px-3 text-center text-[0.75rem] text-ink-3 sm:h-52">{look.data?.skipped ? "Not sent to the person made up for this picture" : "No picture: your site didn’t answer"}</span>
      )}
      <span className="block min-w-0 sm:mt-3">
        <span className="line-clamp-2 text-[0.875rem] leading-5 font-[550] text-ink group-hover:underline group-hover:decoration-rule-3 group-hover:underline-offset-4">{subject || e.name}</span>
        <span className="mt-1 block text-[0.8125rem] leading-[1.125rem] text-ink-3 tnum">{e.paused ? <span className="text-warn-ink">Paused</span> : emailCame(e)}</span>
      </span>
    </Link>
  );
}

function PauseAll({ project, s }: { project: string; s: MailroomStatus }) {
  const qc = useQueryClient();
  const { can } = useMe();
  const pause = useMutation({
    mutationFn: (on: boolean) => mailroomApi.pause(project, on),
    onSuccess: (n, on) => {
      qc.setQueryData(mailroomQ.status(project).queryKey, n);
      toast({ title: on ? "Nothing goes out until you send again." : "Emails go out again.", detail: on ? "People can still sign up." : undefined });
    },
    onError: () => toast({ tone: "danger", title: "That didn’t work. Try again." }),
  });
  if (!can("apply:reversible") || s.paused) return null;
  return (
    <Button variant="ghost" disabled={pause.isPending} onClick={() => pause.mutate(true)}>
      <Pause /> Pause all emails
    </Button>
  );
}

/** What keeps emails from going, each with its way out. */
function Needs({ project, s }: { project: string; s: MailroomStatus }) {
  const qc = useQueryClient();
  const { can } = useMe();
  const [address, setAddress] = useState(false);
  const resume = useMutation({ mutationFn: () => mailroomApi.pause(project, false), onSuccess: (n) => qc.setQueryData(mailroomQ.status(project).queryKey, n) });
  const others = (s.problems ?? []).filter((p) => !p.includes("postal address"));
  if (!s.paused && !s.held && !others.length && s.address) return null;
  return (
    <div className="mt-6 max-w-[46rem]">
      {s.held && <Held why={s.held} />}
      {(s.paused || others.length > 0 || !s.address) && (
        <Rows className={s.held ? "mt-4" : undefined}>
          {s.paused && (
            <Need
              title="All emails are paused."
              detail={s.why || "What comes due waits. People can still sign up."}
              action={
                can("apply:reversible") && (
                  <Button size="sm" disabled={resume.isPending} onClick={() => resume.mutate()}>
                    <Play /> Send again
                  </Button>
                )
              }
            />
          )}
          {others.map((p) => {
            const [title, ...rest] = p.split(/(?<=\.)\s/);
            return (
              <Need
                key={p}
                title={title}
                detail={rest.join(" ")}
                action={
                  s.from && (
                    <Button asChild size="sm">
                      <Link to="/projects/$project/email" params={{ project }}>
                        See them
                      </Link>
                    </Button>
                  )
                }
              />
            );
          })}
          {!s.address && (
            <Need
              title="Your emails have no postal address."
              detail="US law asks for one at the end; a PO box will do. It is for every project on this box."
              action={
                can("apply:reversible") &&
                !address && (
                  <Button size="sm" onClick={() => setAddress(true)}>
                    Add it
                  </Button>
                )
              }
            />
          )}
        </Rows>
      )}
      {resume.isError && <ProblemNote className="mt-3" error={resume.error} />}
      {address && !s.address && <Address now="" onDone={() => setAddress(false)} />}
    </div>
  );
}

function Need({ title, detail, action }: { title: ReactNode; detail?: ReactNode; action?: ReactNode }) {
  return (
    <li className="flex items-center gap-4 px-2 py-3">
      <span aria-hidden className="size-2 shrink-0 self-start rounded-full bg-warn mt-[7px]" />
      <span className="min-w-0 flex-1">
        <span className="block text-[0.9375rem] text-ink">{title}</span>
        {detail && <span className="mt-0.5 block text-[0.8125rem] text-ink-3">{detail}</span>}
      </span>
      {action}
    </li>
  );
}

/** A restored or copied box: two boxes must not both write to the same people. */
function Held({ why }: { why: string }) {
  const qc = useQueryClient();
  const { can } = useMe();
  const go = useMutation({
    mutationFn: mailroomApi.release,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["mailroom"] });
      void qc.invalidateQueries({ queryKey: ["mailroom-box"] });
      toast({ title: "This box sends again." });
    },
  });
  return (
    <div className="mt-5 max-w-[46rem] rounded-[10px] border border-rule-2 px-4 py-3.5">
      <p className="text-[0.9375rem] text-ink">This box sends no Mailroom emails yet.</p>
      <p className="mt-1 text-[0.8125rem] text-ink-3">{why}</p>
      {can("apply:outbound") && (
        <Button size="sm" className="mt-3" disabled={go.isPending} onClick={() => go.mutate()}>
          This is the one that should send
        </Button>
      )}
      {go.isError && <ProblemNote className="mt-3" error={go.error} />}
    </div>
  );
}

function Address({ now, onDone }: { now: string; onDone: () => void }) {
  const qc = useQueryClient();
  const [v, setV] = useState(now);
  const save = useMutation({
    mutationFn: () => mailroomApi.setAddress(v.trim()),
    onSuccess: (b) => {
      qc.setQueryData(mailroomQ.box.queryKey, b);
      void qc.invalidateQueries({ queryKey: ["mailroom"] });
      toast({ title: "Saved. It’s at the end of every email from now on." });
      onDone();
    },
  });
  return (
    <form
      className="mt-4 max-w-[40rem]"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <label htmlFor="postal" className="text-[0.875rem] text-ink-2">
        Postal address, as people should read it
      </label>
      <div className="mt-1.5 flex gap-2">
        <Input id="postal" autoFocus maxLength={200} value={v} onChange={(e) => setV(e.target.value)} placeholder="Your company, PO Box 123, Springfield, IL 62701" />
        <Button type="submit" variant="primary" disabled={save.isPending || v.trim() === now}>
          Save
        </Button>
        <Button type="button" variant="ghost" onClick={onDone}>
          Cancel
        </Button>
      </div>
      {save.isError && <ProblemNote className="mt-3" error={save.error} />}
    </form>
  );
}

function Topics({ project, s }: { project: string; s: MailroomStatus }) {
  const [open, setOpen] = useState<string>();
  return (
    <Group label="What people sign up for">
      <Rows>
        {(s.topics ?? []).map((t) => (
          <li key={t.key} className="px-2 py-3">
            <div className="flex items-start gap-4">
              <div className="min-w-0 flex-1">
                <p className="text-[0.9375rem] text-ink">{t.name}</p>
                {t.about && <p className="mt-0.5 text-[0.8125rem] text-ink-3">{t.about}</p>}
              </div>
              <Button size="sm" variant="ghost" aria-expanded={open === t.key} onClick={() => setOpen(open === t.key ? undefined : t.key)}>
                Get the form
              </Button>
              <Link
                to="/projects/$project/mailroom/people"
                params={{ project }}
                search={{ topic: t.key }}
                className="w-24 pt-1 text-right text-[0.875rem] text-ink tnum hover:underline hover:underline-offset-4"
              >
                {count(t.people, "person", "people")}
              </Link>
            </div>
            {open === t.key && (
              <div className="mt-3 max-w-[40rem]">
                <CodeBox name="any page" code={form(t.form)} />
                <p className="mt-2 text-[0.8125rem] text-ink-3">
                  Style it as you like. Or link to the signup page the box makes for you:{" "}
                  {s.host ? (
                    <a href={`https://${s.host}${t.form}`} target="_blank" rel="noreferrer" className="text-ink-2 underline decoration-rule-3 underline-offset-[3px] hover:decoration-ink">
                      {s.host}
                      {t.form}
                    </a>
                  ) : (
                    <code className="font-mono text-ink-2">{t.form}</code>
                  )}
                </p>
              </div>
            )}
          </li>
        ))}
      </Rows>
    </Group>
  );
}

/** No mailroom in the config yet: three steps. */
function Start() {
  return (
    <section aria-labelledby="start" className="mt-8 max-w-[46rem]">
      <h2 id="start" className="state-sentence text-ink">
        Let people sign up, and write to them.
      </h2>
      <p className="mt-2 text-[0.9375rem] text-ink-2">
        A welcome, a tip a week, a reminder before their date, a nudge about a checkout they left. You write the words. We lay them out in your project’s look, ask people to confirm, send at the right time and put a way out in every email.
      </p>
      <ol className="mt-8">
        <Step n={1} title="Say what people sign up for, and what they get">
          <CodeBox name="tiffin.config.ts" code={CONFIG} />
          <p className="mt-3">
            Then <span className="font-mono text-[0.8125rem] text-ink">tiffin apply</span>.
          </p>
        </Step>
        <Step n={2} title="Put the form on a page">
          <CodeBox name="any page" code={form("/_tiffin/mail/tips")} />
          <p className="mt-3">It works on finished pages too, without JavaScript.</p>
        </Step>
        <Step n={3} title="Watch it here" last>
          <p>Each email shows here as people get it, with who is next, who got it, and what they did.</p>
        </Step>
      </ol>
    </section>
  );
}

// ------------------------------------------------------------------ announcements

function Announcements({ project, s }: { project: string; s: MailroomStatus }) {
  const { can } = useMe();
  const list = useQuery(mailroomQ.announcements(project));
  const write = can("apply:reversible") && (
    <Button asChild variant="primary">
      <Link to="/projects/$project/mailroom/announcements/$announcement" params={{ project, announcement: "new" }}>
        Write one
      </Link>
    </Button>
  );
  return (
    <>
      <div className="mt-7 flex flex-wrap items-center justify-between gap-4">
        <StateLine className="m-0">{s.people ? `Something to tell ${count(s.people, "person", "people")}?` : "Nobody has signed up yet, so there is nobody to write to."}</StateLine>
        {!!list.data?.length && write}
      </div>
      {list.isPending && <Skeleton className="mt-6 h-40" />}
      {list.isError && <ProblemNote className="mt-6" error={list.error} />}
      {list.data?.length === 0 && (
        <Empty className="mt-7" icon={<Megaphone />} title="Nothing announced yet.">
          One email to everybody on your list, once: something new, a sale, a date that moved.
          {write && <div className="mt-4">{write}</div>}
        </Empty>
      )}
      {!!list.data?.length && (
        <Rows className="mt-6">
          {list.data.map((a) => (
            <AnnouncementRow key={a.id} project={project} a={a} topic={s.topics?.find((t) => t.key === a.topic)?.name} />
          ))}
        </Rows>
      )}
    </>
  );
}

function AnnouncementRow({ project, a, topic }: { project: string; a: Announcement; topic?: string }) {
  const st = announcementStands(a);
  const at = a.state === "draft" ? a.changedAt : (a.at ?? a.changedAt);
  const came = a.state === "draft" || a.state === "scheduled" ? [] : [`${int(a.sent)} sent`, a.left ? `${int(a.left)} left` : "", a.bought ? `${int(a.bought)} bought afterwards` : ""].filter(Boolean);
  return (
    <li>
      <Link
        to="/projects/$project/mailroom/announcements/$announcement"
        params={{ project, announcement: a.id }}
        className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-0.5 px-2 py-3 transition-colors hover:bg-paper-hover"
      >
        <span className="truncate text-[0.9375rem] text-ink">{a.subject || "No subject yet"}</span>
        <span className={cn("flex items-center gap-2 justify-self-end text-[0.8125rem] whitespace-nowrap", st.tone)}>
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full", st.dot)} />
          {st.word}
        </span>
        <span className="truncate text-[0.8125rem] text-ink-3 tnum">
          {[a.topic ? (topic ?? a.topic) : "Everybody", ...came].join(" · ")}
        </span>
        <time dateTime={at} title={full(at)} className="justify-self-end text-[0.8125rem] whitespace-nowrap text-ink-3 tnum">
          {a.state === "scheduled" ? `${dayLabel(at)}, ${clock(at)}` : relative(at)}
        </time>
      </Link>
    </li>
  );
}
