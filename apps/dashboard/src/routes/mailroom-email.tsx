// One email that goes by itself: what people get, who is next, who got it,
// and who didn't and why.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Pause, Play } from "lucide-react";
import { useState } from "react";
import { notOnBox } from "@/api/client";
import { mailroomApi, mailroomQ } from "@/api/modules";
import { useTitle } from "@/components/favicon";
import { Facts, Group, StateLine } from "@/components/health-kit";
import { SendRows, TestDialog, Viewer } from "@/components/mail-parts";
import { Crumbs, NotOnBox, Page, PageHeader, Skeleton } from "@/components/page";
import { ProblemNote } from "@/components/problem";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { count, int } from "@/lib/format";
import { useMe } from "@/lib/me";
import { full, longDay } from "@/lib/time";

export function MailroomEmailPage({ project, name }: { project: string; name: string }) {
  const qc = useQueryClient();
  const { can } = useMe();
  const [testing, setTesting] = useState(false);
  const email = useQuery(mailroomQ.email(project, name));
  const status = useQuery(mailroomQ.status(project));
  const look = useQuery(mailroomQ.preview(project, name));
  const e = email.data;
  const subject = look.data?.subject || e?.subject || name;
  useTitle(`${subject} · ${project}`);
  const pause = useMutation({
    mutationFn: (on: boolean) => mailroomApi.pause(project, on, name),
    onSuccess: (_, on) => {
      void qc.invalidateQueries({ queryKey: ["mailroom", project] });
      toast({ title: on ? "Paused. Nobody gets it until you send again." : "It goes out again." });
    },
  });
  if (email.isError && notOnBox(email.error)) return <NotOnBox what="The Mailroom" />;
  const next = e?.next ?? [];
  const went = e?.went ?? [];
  const out = e?.out ?? [];
  const topic = status.data?.topics?.find((t) => t.key === e?.topic)?.name ?? e?.topic;
  return (
    <Page wide>
      <PageHeader
        eyebrow={
          <Crumbs
            items={[
              { label: project, to: "/projects/$project", params: { project } },
              { label: "Mailroom", to: "/projects/$project/mailroom", params: { project } },
            ]}
          />
        }
        title={subject}
        actions={
          e &&
          can("apply:reversible") && (
            <div className="flex gap-2">
              <Button variant="ghost" disabled={pause.isPending} onClick={() => pause.mutate(!e.paused)}>
                {e.paused ? <Play /> : <Pause />}
                {e.paused ? "Send again" : "Pause"}
              </Button>
              <Button onClick={() => setTesting(true)} disabled={!look.data?.html}>
                Send me a test…
              </Button>
            </div>
          )
        }
      />
      {email.isError && <ProblemNote className="mt-8" error={email.error} />}
      {pause.isError && <ProblemNote className="mt-6" error={pause.error} />}
      {e && (
        <StateLine>
          {e.paused
            ? "Paused. Nobody gets it."
            : e.sent
              ? `${count(e.sent, "person has", "people have")} got it${e.bought ? `, and ${int(e.bought)} bought within a week` : ""}.`
              : e.waiting
                ? `Nobody has got it yet. ${count(e.waiting, "person is", "people are")} waiting for it.`
                : "Nobody has got it yet."}
        </StateLine>
      )}
      {e && e.bought > 0 && !e.paused && <p className="mt-1.5 text-[0.8125rem] text-ink-3">Some would have bought anyway.</p>}

      <div className="mt-8 grid gap-x-12 gap-y-10 lg:grid-cols-[minmax(0,1fr)_21rem]">
        <div className="min-w-0">
          {look.isPending && <Skeleton className="h-[32rem] rounded-[12px]" />}
          {look.isError && <ProblemNote error={look.error} />}
          {look.data?.skipped && <p className="rounded-[10px] border border-rule-2 px-4 py-3.5 text-[0.875rem] text-ink-2">Your site wouldn’t send it to the person made up for this preview: {look.data.skipped}</p>}
          {look.data?.html && (
            <Viewer mail={look.data} foot={e?.site ? "Your site’s own code writes this one." : "To change the words, edit them in tiffin.config.ts and apply."} />
          )}
        </div>
        <div className="min-w-0">
          {e && (
            <Facts
              narrow
              items={[
                ["Starts", e.start],
                ["Goes", e.when],
                !!e.unless && ["Unless", `They already have ${e.unless}`],
                !!topic && ["For", `People on ${topic}`],
                e.waiting > 0 && ["Waiting", int(e.waiting)],
                e.skipped > 0 && ["Left out", int(e.skipped)],
              ]}
            />
          )}
          {next.length > 0 && (
            <Group label="Next" className="mt-9">
              <SendRows project={project} sends={next} total={e!.waiting} planned />
            </Group>
          )}
          {went.length > 0 && (
            <Group label="Got it last" className="mt-9">
              <SendRows project={project} sends={went} total={e!.sent} />
            </Group>
          )}
          {out.length > 0 && (
            <Group label="Left out, and why" className="mt-9">
              <SendRows project={project} sends={out} total={e!.skipped} />
            </Group>
          )}
          {e?.since && (
            <p className="mt-6 text-[0.8125rem] text-ink-3" title={full(e.since)}>
              On since {longDay(e.since)}. What happened before that sets nothing off.
            </p>
          )}
        </div>
      </div>
      <TestDialog open={testing} onClose={() => setTesting(false)} leaves={!!status.data?.leaves} send={(to) => mailroomApi.test(project, name, to)} />
    </Page>
  );
}
