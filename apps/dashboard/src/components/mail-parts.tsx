// What the Mailroom's pages share: an email to look at, a test to yourself,
// and who gets one, got one, or didn't.
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Moon, Sun } from "lucide-react";
import { useState, type ReactNode } from "react";
import { mailroomApi, type MailPreview, type MailSend } from "@/api/modules";
import { farPictures, Letter } from "@/components/letter";
import { Rows } from "@/components/health-kit";
import { ProblemNote } from "@/components/problem";
import { Segmented } from "@/components/segmented";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input, Label } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { int } from "@/lib/format";
import { useMe } from "@/lib/me";
import { full, relative } from "@/lib/time";

/** An email the way a mail program shows it: on a computer or a phone, light or dark. */
export function Viewer({ mail, stale, foot }: { mail: MailPreview; stale?: boolean; foot?: ReactNode }) {
  const [on, setOn] = useState<"computer" | "phone" | "text">("computer");
  const [dark, setDark] = useState(false);
  return (
    <div className="min-w-0">
      <div className="mb-3 flex items-center justify-between gap-3">
        <Segmented
          label="Show it as"
          value={on}
          onChange={setOn}
          options={[
            { value: "computer", label: "Computer" },
            { value: "phone", label: "Phone" },
            { value: "text", label: "Text only", short: "Text" },
          ]}
        />
        {on !== "text" && (
          <Button size="icon" variant="ghost" aria-pressed={dark} aria-label="Dark mail program" title={dark ? "Show it in the light" : "Show it in the dark"} onClick={() => setDark(!dark)}>
            {dark ? <Sun /> : <Moon />}
          </Button>
        )}
      </div>
      <div
        className={cn(
          "overflow-hidden border border-rule-2 bg-paper-raised shadow-raised transition-opacity",
          on === "phone" ? "mx-auto max-w-[24.5rem] rounded-[28px]" : "rounded-[12px]",
          stale && "opacity-60",
        )}
      >
        <div className={cn("border-b border-rule px-5 py-3.5", on === "phone" && "pt-5")}>
          <p className="text-[1rem] leading-6 font-[600] text-ink [overflow-wrap:anywhere]">{mail.subject || <span className="font-[400] text-ink-3">No subject yet</span>}</p>
          <p className="mt-0.5 truncate text-[0.8125rem] text-ink-3">
            {mail.from ? `From ${mail.from}` : "From your project’s address"} · to {mail.to}
          </p>
        </div>
        {on === "text" ? (
          <pre className="max-h-[70vh] overflow-auto px-5 py-5 font-mono text-[0.8125rem] leading-6 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{mail.text}</pre>
        ) : (
          <Letter html={mail.html} dark={dark} title={`Email: ${mail.subject}`} />
        )}
      </div>
      {(foot || farPictures(mail.html)) && (
        <p className="mt-3 text-[0.8125rem] text-ink-3">
          {foot}
          {farPictures(mail.html) && " Pictures from outside don’t load here. Send yourself a test to see them."}
        </p>
      )}
    </div>
  );
}

const LAST = "tiffin.test-to";
const last = () => {
  try {
    return localStorage.getItem(LAST) ?? "";
  } catch {
    return "";
  }
};

/** Sends the email to yourself, or whoever should look at it. */
export function TestDialog({ open, onClose, send, leaves }: { open: boolean; onClose: () => void; send: (to: string) => Promise<unknown>; leaves: boolean }) {
  const [to, setTo] = useState(last);
  const go = useMutation({
    mutationFn: () => send(to.trim()),
    onSuccess: () => {
      try {
        localStorage.setItem(LAST, to.trim());
      } catch {
        /* storage blocked: typed again next time */
      }
      toast(leaves ? { title: `Sent to ${to.trim()}.` } : { title: "It’s in the dev inbox.", detail: "This project’s emails don’t leave the box yet." });
      onClose();
    },
  });
  return (
    <Dialog open={open} onOpenChange={(x) => !x && !go.isPending && onClose()}>
      <DialogContent className="sm:max-w-md" aria-describedby={undefined}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (to.trim() && !go.isPending) go.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>Send a test</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <Label htmlFor="test-to">To</Label>
            <Input id="test-to" type="email" required autoFocus value={to} onChange={(e) => setTo(e.target.value)} placeholder="you@example.com" className="mt-1.5" />
            <p className="mt-2 text-[0.8125rem] text-ink-3">It looks as it does here, with somebody made up in it, and counts nowhere.</p>
            {go.isError && <ProblemNote className="mt-3" error={go.error} />}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={!to.trim() || go.isPending}>
              {go.isPending ? "Sending…" : "Send test"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Keeps one planned email to one person from going. */
export function DontSend({ project, send }: { project: string; send: MailSend }) {
  const qc = useQueryClient();
  const { can } = useMe();
  const cancel = useMutation({
    mutationFn: () => mailroomApi.cancel(project, send.id),
    onSuccess: () => toast({ title: `${send.to} won’t get it.` }),
    onError: () => toast({ tone: "danger", title: "It couldn’t be stopped.", detail: "It may be on its way already." }),
    onSettled: () => void qc.invalidateQueries({ queryKey: ["mailroom", project] }),
  });
  if (!can("apply:reversible")) return null;
  return (
    <Button size="sm" variant="ghost" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
      Don’t send
    </Button>
  );
}

/** One line for each person an email goes to, went to, or was kept from. */
export function SendRows({ project, sends, total, planned }: { project: string; sends: MailSend[]; total: number; planned?: boolean }) {
  const [all, setAll] = useState(false);
  const shown = all ? sends : sends.slice(0, 5);
  const more = total - shown.length;
  return (
    <>
    <Rows>
      {shown.map((s) => {
        const at = s.doneAt ?? s.at;
        return (
          <li key={s.id} className="flex items-center gap-3 px-2 py-2.5">
            <div className="min-w-0 flex-1">
              <Link
                to="/projects/$project/mailroom/people"
                params={{ project }}
                search={{ person: s.person }}
                title={s.to}
                className="block truncate text-[0.875rem] text-ink hover:underline hover:underline-offset-4"
              >
                {s.name || s.to}
              </Link>
              {(s.why || s.trouble) && <p className="mt-0.5 text-[0.8125rem] text-ink-3">{s.why || `Trying again: ${s.trouble}`}</p>}
            </div>
            <time dateTime={at} title={full(at)} className="shrink-0 text-[0.8125rem] text-ink-3 tnum">
              {s.state === "handed" ? "On its way" : relative(at)}
            </time>
            {planned && <DontSend project={project} send={s} />}
          </li>
        );
      })}
    </Rows>
      {more > 0 &&
        (all || sends.length <= 5 ? (
          <p className="mt-2 px-2 text-[0.8125rem] text-ink-3">and {int(more)} more</p>
        ) : (
          <Button size="sm" variant="ghost" className="mt-1.5" onClick={() => setAll(true)}>
            Show more
          </Button>
        ))}
    </>
  );
}
