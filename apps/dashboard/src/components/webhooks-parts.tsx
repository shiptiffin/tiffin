// Pieces of the Webhooks pages (a project's, and the box's): a status as a
// mark and a word, the event drawer with its Replay, and the dialog that
// stores a source's signing secret.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { hooksApi, hooksQ, type HookEvent, type HookSource, type HookStatus } from "@/api/modules";
import { Facts } from "@/components/health-kit";
import { JsonView } from "@/components/jobs-json";
import { Skeleton } from "@/components/page";
import { ProblemNote, sentence } from "@/components/problem";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input, Label } from "@/components/ui/input";
import { cn } from "@/lib/cn";
import { HOOK_STATUS, SECRET_HINT, firstLine, type HookTone } from "@/lib/hooks";
import { full, relative } from "@/lib/time";

const DOT: Record<HookTone, string> = {
  ok: "bg-ok",
  sent: "shadow-[inset_0_0_0_1.5px_var(--ok)]",
  warn: "bg-warn",
  bad: "bg-danger",
  quiet: "shadow-[inset_0_0_0_1.5px_var(--ink-4)]",
};
const TEXT: Record<HookTone, string> = { ok: "text-ink-2", sent: "text-ink-2", warn: "text-warn-ink", bad: "text-danger", quiet: "text-ink-3" };

/** A status as a small mark and its word (delivered, queued, failed, unrouted, pending, routed). */
export function HookStatusMark({ status, className }: { status: HookStatus; className?: string }) {
  const s = HOOK_STATUS[status];
  return (
    <span title={s.about} className={cn("inline-flex items-center gap-1.5 text-xs whitespace-nowrap", TEXT[s.tone], className)}>
      <span aria-hidden className={cn("inline-block size-[7px] shrink-0 rounded-full", DOT[s.tone])} />
      {s.word}
    </span>
  );
}

/** A source's secret, as a word: set (with when) or not yet (senders get 503 until it is). */
export function SecretWord({ s }: { s: HookSource }) {
  return s.secretSet ? (
    <span className="text-ink">Secret set{s.secretSetAt ? ` ${relative(s.secretSetAt)}` : ""}</span>
  ) : (
    <span className="text-warn-ink">No secret yet: senders get 503 until it is set</span>
  );
}

/** The signing secret dialog. The value is sent once and never shown again. */
export function SetSecretDialog({ source, open, onOpenChange }: { source: HookSource; open: boolean; onOpenChange: (o: boolean) => void }) {
  const qc = useQueryClient();
  const [value, setValue] = useState("");
  const save = useMutation({
    mutationFn: () => hooksApi.setSecret(source.name, value.trim()),
    onSuccess: () => {
      setValue("");
      void qc.invalidateQueries({ queryKey: ["hooks-sources"] });
      toast({ title: `Secret saved for ${source.name}.`, detail: "It is sealed with the box’s key and never shown again. Senders can post now." });
      onOpenChange(false);
    },
  });
  return (
    <Dialog open={open} onOpenChange={(o) => !save.isPending && onOpenChange(o)}>
      <DialogContent className="sm:max-w-lg" aria-describedby={undefined}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (value.trim() && !save.isPending) save.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>Set the signing secret</DialogTitle>
            <DialogDescription>{SECRET_HINT[source.verify] ?? "The secret your sender signs events with."}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3">
            <Label htmlFor="hook-secret">Secret for {source.name}</Label>
            <Input
              id="hook-secret"
              autoFocus
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              placeholder={source.verify === "stripe" || source.verify === "standard" ? "whsec_…" : ""}
              className="ident"
            />
            <p className="text-[0.8125rem] text-ink-3">Stored encrypted with the box’s key. Replacing it doesn’t touch events already kept.</p>
            {save.isError && <ProblemNote error={save.error} />}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)} disabled={save.isPending}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={!value.trim() || save.isPending}>
              {save.isPending ? "Saving…" : "Save the secret"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/**
 * An event's drawer: where it came from, where it went and how its delivery
 * went, the headers kept and the body as sent (text, never HTML), with Replay.
 */
export function EventDialog({
  id,
  editable,
  onClose,
  onChanged,
}: {
  id: string | null;
  editable: boolean;
  onClose: () => void;
  /** After a replay: the pages refresh their lists. */
  onChanged?: () => void;
}) {
  const qc = useQueryClient();
  const ev = useQuery({ ...hooksQ.event(id ?? ""), enabled: !!id });
  const d = ev.data;
  const replay = useMutation({
    mutationFn: () => hooksApi.replay(id!),
    onSuccess: (r: HookEvent) => {
      void qc.invalidateQueries({ queryKey: ["hook-event", id] });
      void qc.invalidateQueries({ queryKey: ["hooks-sources"] });
      void qc.invalidateQueries({ queryKey: ["hook-events"] });
      onChanged?.();
      toast({
        title: r.status === "unrouted" ? `${id} is still unrouted.` : `Replayed ${id}.`,
        detail: r.status === "unrouted" ? sentence(r.error ?? "No project takes it.") : "Your app gets it again as a new job, with the same id.",
        tone: r.status === "unrouted" ? "danger" : undefined,
      });
    },
  });
  return (
    <Dialog open={!!id} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="sm:max-w-2xl" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle className="ident">{id}</DialogTitle>
          <DialogDescription>{d ? <HookStatusMark status={d.status} /> : "Loading the event…"}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-5">
          {ev.isError && <ProblemNote error={ev.error} />}
          {!d && ev.isPending && <Skeleton className="h-40" />}
          {d && (
            <>
              <Facts
                narrow
                items={[
                  ["Source", <span className="ident">{d.source}</span>],
                  ["Type", d.type ? <span className="ident">{d.type}</span> : <span className="text-ink-3">None sent</span>],
                  ["Event id", <span className="ident break-all">{d.eventId}</span>],
                  ["Received", <time dateTime={d.receivedAt} title={full(d.receivedAt)}>{relative(d.receivedAt)}</time>],
                  ["Came", d.origin === "reconcile" ? "Found by the Stripe check (missed by the endpoint)" : "Posted by the sender"],
                  ["Routed to", d.project ? `${d.project}${d.hook ? ` · hook ${d.hook}` : ""}${d.routeKey ? ` · key “${d.routeKey}”` : ""}` : "Nothing yet"],
                  ["Delivery", d.job ? <span className="ident">{d.job}</span> : undefined],
                  ["Tries", d.attempts ? String(d.attempts) : "0"],
                  ["Error", d.error ? <span className="text-danger break-words">{firstLine(d.error)}</span> : undefined],
                ]}
              />
              <div className="grid gap-3">
                <JsonView title="Headers" value={d.headers} empty="None kept." />
                <JsonView title="Body" value={d.body} note="the sender’s, as text" empty="Empty." />
              </div>
            </>
          )}
          {replay.isError && <ProblemNote error={replay.error} />}
        </DialogBody>
        <DialogFooter>
          {editable && d && (
            <Button variant="secondary" onClick={() => replay.mutate()} disabled={replay.isPending}>
              {replay.isPending ? "Replaying…" : "Replay"}
            </Button>
          )}
          <Button variant="ghost" onClick={onClose}>
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
