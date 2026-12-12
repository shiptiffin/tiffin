import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, TriangleAlert } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { notOnBox } from "@/api/client";
import { mod, mq, type Backup, type BackupDrill, type BackupOffsite, type BackupOffsiteTest, type BackupRestored, type OffsiteInput } from "@/api/modules";
import { Throttle } from "@/components/throttle";
import { cn } from "@/lib/cn";
import { q } from "@/api/queries";
import { Breaker } from "@/components/breaker";
import { useTitle } from "@/components/favicon";
import { HazardDialog } from "@/components/hazard";
import { Calm, Group, healthCrumbs, Rows, Segmented, StateLine } from "@/components/health-kit";
import { NotOnBox, Page, PageHeader, Skeleton } from "@/components/page";
import { PilotLight } from "@/components/pilot";
import { ProblemNote } from "@/components/problem";
import { SegMeter } from "@/components/seg-meter";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/choice";
import { Input, Label } from "@/components/ui/input";
import { Confirm } from "@/components/confirm";
import { RestoreChooser, type RestorePick } from "@/components/backup-restore";
import { groupByDay, shortDate, stored, total, type BackupDay } from "@/lib/backup-days";
import { CopyValue } from "@/components/copy";
import { bytes, count, countWords, dec, duration, int, ms, pct, words } from "@/lib/format";
import { useMe } from "@/lib/me";
import { clock, dayLabel, full, relative } from "@/lib/time";

type Preview = {
  backup: string;
  takenAt: string;
  time?: string;
  targets: string[];
  overwrites: Array<{ target: string; what: string; items?: string[] }>;
  safety: string;
  downtime: string;
};
type Schedule = { enabled: boolean; fullEveryHours: number; incrementalEveryHours: number; retainFull: number; drillEnabled: boolean; drillEveryDays: number };

const targetCopy: Record<string, string> = { postgres: "Postgres", valkey: "Valkey", files: "Files, mail and app disks", platform: "Platform state" };
const H = 3600_000;

const every = (h: number) => (h === 1 ? "every hour" : h === 24 ? "every day" : h === 168 ? "every week" : h % 24 === 0 ? `every ${h / 24} days` : `every ${h} hours`);
/** Seconds in words, to a tenth under ten: "0.3 s", "14 s", "2 min". */
const secs = (n: number) => (n < 0.1 ? "under 0.1\u202Fs" : n < 10 ? `${dec(n, 1)}\u202Fs` : duration(n));
const cap = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s).replace(/\d{4}-\d\d-\d\dT[\d:.]+Z/g, (t) => full(t));

/**
 * Backups: when the box was last backed up and when it will be next, then
 * the history with its restores (through the guard that makes you read what
 * is overwritten), copies off the box, and, one step away, the schedule, the
 * space it takes and the restore drill.
 */
export function BackupsPage() {
  useTitle("Backups");
  const qc = useQueryClient();
  const o = useQuery(mq.backups);
  const res = useQuery(q.resources);
  const { me } = useMe();
  const owner = me?.role === "owner" || me?.kind === "owner";
  const run = useMutation({
    mutationFn: (kind: "full" | "incremental") => mod.backupNow(kind),
    onSuccess: () => toast({ title: "Local backup complete. Check the off-box copy below." }),
    onSettled: () => qc.invalidateQueries({ queryKey: ["backups"] }),
  });
  const [choosing, setChoosing] = useState(false);
  const [restoring, setRestoring] = useState<RestorePick | null>(null);
  const [targets, setTargets] = useState<string[]>(["postgres", "valkey"]);
  const [done, setDone] = useState<BackupRestored | null>(null);

  if (o.isError && notOnBox(o.error)) return <NotOnBox what="Backups" />;
  if (o.isPending)
    return (
      <Page wide>
        <Skeleton className="h-4 w-20" />
        <Skeleton className="mt-3 h-8 w-44" />
        <Skeleton className="mt-6 h-7 w-[32rem] max-w-full" />
      </Page>
    );
  if (o.isError)
    return (
      <Page wide>
        <PageHeader eyebrow={healthCrumbs} title="Backups" />
        <ProblemNote className="mt-8" error={o.error} />
        <Button className="mt-4" disabled={o.isFetching} onClick={() => void o.refetch()}>{o.isFetching ? "Checking…" : "Try again"}</Button>
      </Page>
    );
  const d = o.data;
  const list = d.backups ?? [];
  const sch = d.schedule as Schedule;
  const now = o.dataUpdatedAt;
  const last = d.lastOkAt;
  const limit = Math.min(sch.fullEveryHours, sch.incrementalEveryHours || Infinity) + 1;
  const stale = !!last && now - new Date(last).getTime() > limit * H;
  const failed = list[0]?.status === "failed";
  const running = list.find((b) => b.status === "running");
  const ok = list.filter((b) => b.status === "ok");
  const lastFull = ok.find((b) => b.kind === "full");
  const nextFull = lastFull ? new Date(lastFull.startedAt).getTime() + sch.fullEveryHours * H : now;
  const nextInc = sch.incrementalEveryHours > 0 && ok[0] ? new Date(ok[0].startedAt).getTime() + sch.incrementalEveryHours * H : Infinity;
  const next = Math.min(nextFull, nextInc);
  const nextKind = next === nextFull ? "a full one" : "changes only";
  const nextWords = next <= now + 60_000 ? `The next one, ${nextKind}, is due now.` : `The next one, ${nextKind}, runs at about ${clock(new Date(next).toISOString())}${dayLabel(new Date(next).toISOString()) === "Today" ? "" : ` ${dayLabel(new Date(next).toISOString()).toLowerCase()}`}.`;
  const range = d.restorable;
  const days = groupByDay(list);
  const disk = res.data?.disks.data;

  let line: string;
  if (running) line = `Backing up now, started ${relative(running.startedAt, now)}.`;
  else if (!last) line = d.offsite?.lastOk ? "No local restore point yet." : "No restore point yet.";
  else line = `Last local backup ${relative(last, now)}.`;
  if (failed) line = `The latest backup failed. ${line} Check the error below, then run a backup.`;
  if (stale) line += ` The latest local recovery point is over ${limit} hours old.`;
  if (!running) line += sch.enabled ? (failed ? " Automatic backups are on." : ` ${nextWords}`) : " Automatic backups are off.";
  if (range && !running) line += ` Postgres recovery starts on ${shortDate(range.earliest)} at ${clock(range.earliest)}. The box checks the selected time before restore.`;
  const ld = d.lastDrill as BackupDrill | null | undefined;
  const drillLine = !ld
    ? " No restore drill yet."
    : ld.status === "running"
      ? " A restore drill is running."
      : ld.status === "passed"
        ? ` Last ${ld.source === "offsite" ? "off-box" : "local"} drill passed ${relative(ld.finishedAt ?? ld.startedAt, now)}. Test restore took ${secs(ld.seconds.restore)}.`
        : ` The last restore drill failed ${relative(ld.finishedAt ?? ld.startedAt, now)}.`;

  return (
    <Page wide>
      <PageHeader
        eyebrow={healthCrumbs}
        title="Backups"
        actions={
          owner && (
            <>
              {ok[0] && (
                <Button size="lg" onClick={() => setChoosing(true)}>
                  Restore…
                </Button>
              )}
              <Button variant="primary" size="lg" onClick={() => run.mutate("full")} disabled={run.isPending || !!running}>
                {running ? <PilotLight state="busy" /> : null}
                {running || run.isPending ? "Backing up…" : "Back up now"}
              </Button>
            </>
          )
        }
      />
      <StateLine danger={stale || failed || !sch.enabled || ld?.status === "failed"}>
        {line}
        {drillLine}
      </StateLine>
      {run.isError && <ProblemNote className="mt-6" error={run.error} />}
      {done && (
        <p className="mt-6 max-w-[48rem] text-[0.875rem] text-ink">
          {done.restarting ? "The box is restarting to finish restoring" : "Restored"}{" "}
          {done.targets?.map((t) => targetCopy[t] ?? t).join(" and ")} from {done.backup}.
          {done.time && ` Postgres was restored to ${full(done.time)}.`}
          {done.safetyBackup && <> The previous state is in safety backup <code className="ident">{done.safetyBackup}</code>.</>}
          {done.notes?.map((note) => <span className="block" key={note}>{cap(note)}</span>)}
        </p>
      )}

      <Group label="History" id="history" aside={list.length ? `keeps ${words(sch.retainFull)} full backups and what they need` : undefined}>
        {list.length === 0 ? (
          <Calm art="backups" title="Nothing backed up yet." className="border-y border-rule">
              {owner ? "Choose Back up now to create your first recovery point." : "The owner can create the first backup."}
          </Calm>
        ) : (
          <Rows>
            {days.map((day, i) => (
              <DayRow key={day.key} day={day} open={i === 0 && (day.running || day.failed > 0)}>
                {day.sets.map((b) => (
                  <SetRow key={b.id} b={b} owner={owner} onRestore={() => { setTargets(["postgres", "valkey"]); setRestoring({ id: b.id }); }} />
                ))}
              </DayRow>
            ))}
          </Rows>
        )}
      </Group>

      <OffsiteBlock o={d.offsite} owner={owner} now={now} limit={limit} backups={ok} />

      {/* The settings, one step away. Open from the start when something there needs a look: a drill running or failed, a nearly full disk. */}
      <SettingsFold open={ld?.status === "running" || ld?.status === "failed" || (!!disk && disk.usedPercent >= 80)}>
        <ScheduleLevers sch={sch} owner={owner} className="mt-6" />

        <Group label="Space" id="space">
          <Rows>
            <li className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-4 gap-y-2 py-3 sm:grid-cols-[14rem_minmax(0,1fr)_9rem]">
              <div>
                <p className="text-[0.875rem] text-ink">Data disk</p>
                <p className="ident text-[0.71875rem] text-ink-3">{(d.destinations ?? [])[0]?.replace(/^local: /, "")}</p>
              </div>
              {disk ? (
                <div className="col-span-2 row-start-2 max-w-[26rem] sm:col-span-1 sm:row-start-auto">
                  <SegMeter value={disk.usedPercent} warnAt={0.8} fullAt={0.95} scale label="Data disk in use" valueText={`${dec(disk.usedPercent, 0)} percent`} />
                  <p className="mt-1.5 text-[0.8125rem] text-ink-3">
                    The disk is {dec(disk.usedPercent, 0)}&#8239;% full with {bytes(disk.freeBytes)} free; backups are {pct(d.repoBytes / disk.totalBytes, d.repoBytes / disk.totalBytes < 0.01 ? 1 : 0)} of
                    it, with the log Postgres needs to replay between them.
                  </p>
                </div>
              ) : (
                <p className="col-span-2 row-start-2 text-[0.8125rem] text-ink-3 sm:col-span-1 sm:row-start-auto">Compressed and deduplicated: each backup stores only what changed.</p>
              )}
              <p className="col-start-2 row-start-1 text-right text-[0.875rem] text-ink tnum sm:col-start-auto sm:row-start-auto">
                {bytes(d.repoBytes)}
                <span className="block text-xs text-ink-3">for {countWords(ok.length, "backup")}</span>
              </p>
            </li>
          </Rows>
        </Group>

        <Group label="Restore drill" id="drill">
          <DrillBlock last={ld} owner={owner} hasBackup={!!ok[0]} />
        </Group>
      </SettingsFold>

      <RestoreChooser
        open={choosing}
        onOpenChange={setChoosing}
        sets={ok}
        range={range}
        onPick={(pick) => {
          setChoosing(false);
          setTargets(["postgres", "valkey"]);
          setRestoring(pick);
        }}
      />
      <HazardDialog<Preview, BackupRestored>
        key={`${restoring?.id}${restoring?.time ?? ""}${targets.join()}`}
        open={!!restoring}
        onOpenChange={(open) => !open && setRestoring(null)}
        title={restoreTitle(restoring, list)}
        word="restore"
        action={restoring?.time ? "Go back to that moment" : "Overwrite with the backup"}
        run={(confirm) => mod.restore(restoring!.id, targets, confirm, restoring?.time)}
        renderPreview={(p) => (
          <div className="flex flex-col gap-4">
            <fieldset>
              <legend className="mb-2 text-[0.8125rem] text-ink-3">Put back</legend>
              <div className="flex flex-wrap gap-x-5 gap-y-2">
                {["postgres", "valkey", "files"].map((t) => (
                  <label key={t} className="flex items-center gap-2 text-[0.875rem] text-ink">
                    <Checkbox checked={targets.includes(t)} disabled={targets.includes(t) && (targets.length === 1 || (!!p.time && t === "postgres"))} onCheckedChange={(v) => setTargets((x) => (v === true ? [...x, t] : x.filter((y) => y !== t)))} />
                    {targetCopy[t]}
                  </label>
                ))}
              </div>
            </fieldset>
            {p.time && (
              <p className="text-[0.84375rem] text-ink-2">
                The database goes back to {full(p.time)}, from the backup of {full(p.takenAt)} and the log of every change after it. KV and files keep no such log, so
                they go back to that backup, the newest before the moment, not to the second.
              </p>
            )}
            <div className="border-y border-danger-rule py-3">
              <p className="text-[0.875rem] font-[550] text-danger">Later changes to the selected data will be lost across all projects.</p>
              <ul className="mt-2 flex flex-col gap-2 text-[0.84375rem]">
                {p.overwrites.map((x) => (
                  <li key={x.target} className="text-ink-2">
                    <span className="font-[550] text-ink">{targetCopy[x.target] ?? x.target}:</span> {cap(x.what)}
                    {x.items && x.items.length > 0 && <span className="ident mt-1 block text-ink-3">{x.items.join(" · ")}</span>}
                  </li>
                ))}
              </ul>
            </div>
            <p className="text-[0.84375rem] text-ink-2">
              {cap(p.safety)}. {cap(p.downtime)}.
            </p>
          </div>
        )}
        onDone={(r) => {
          setDone(r);
          setRestoring(null);
          qc.invalidateQueries();
        }}
      />
    </Page>
  );
}

function restoreTitle(r: RestorePick | null, list: Backup[]): string {
  if (!r) return "Restore this backup?";
  if (r.time) return `Restore to ${full(r.time)}?`;
  const b = r.id === "latest" ? list.find((x) => x.status === "ok") : list.find((x) => x.id === r.id);
  return b ? `Restore the backup from ${relative(b.startedAt)}?` : "Restore this backup?";
}

/** One day of the history: how many restore points it holds and their size, opening to that day's backups. */
function DayRow({ day, open: initial, children }: { day: BackupDay; open: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(initial);
  return (
    <li>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((x) => !x)}
        className="grid w-full grid-cols-[1rem_minmax(0,1fr)_auto] items-center gap-x-3 py-2.5 text-left hover:bg-paper-hover/50"
      >
        <ChevronRight className={cn("size-4 text-ink-3 transition-transform duration-[var(--dur-state)]", open && "rotate-90")} />
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 text-[0.875rem] text-ink">
          {day.running && <PilotLight state="busy" label="Running" />}
          {day.label}
          <span className="text-[0.8125rem] text-ink-3">· {count(day.points, "restore point")}</span>
          {day.failed > 0 && <span className="text-[0.8125rem] text-danger">· {day.failed} failed</span>}
        </span>
        <span className="text-[0.8125rem] text-ink-3 tnum">{bytes(day.bytes)}</span>
      </button>
      {open && <ul className="mb-2 ml-7 divide-y divide-rule border-t border-rule">{children}</ul>}
    </li>
  );
}

/** One backup set: when, what kind, what it stored, and Restore. */
function SetRow({ b, owner, onRestore }: { b: Backup; owner: boolean; onRestore: () => void }) {
  return (
    <li className="grid grid-cols-[3rem_minmax(0,1fr)_auto] items-center gap-x-4 py-2">
      <span className="text-[0.78125rem] text-ink-3 tnum" title={full(b.startedAt)}>
        {clock(b.startedAt)}
      </span>
      <span className="min-w-0">
        <span className="flex flex-wrap items-center gap-x-2 text-[0.875rem] text-ink">
          {b.status === "running" && <PilotLight state="busy" label="Running" />}
          {b.kind === "full" ? "Full backup" : "Changes since the last one"}
          <span className="text-[0.8125rem] text-ink-3">
            {b.trigger === "pre-restore" ? "safety copy before a restore" : b.trigger === "manual" ? "taken by hand" : "on schedule"}
            {b.offsite?.status === "ok" ? " · copied off the box" : b.offsite?.status === "failed" ? " · not copied off the box" : ""}
          </span>
        </span>
          <span className="mt-0.5 block break-words text-[0.8125rem] text-ink-3">
          {b.status === "running" ? (
            "Running…"
          ) : b.status === "failed" ? (
            <span className="text-danger">Failed: {b.error}</span>
          ) : b.postgres?.repoBytes !== undefined ? (
            <>
              Stored {bytes(stored(b))}
              {b.kind !== "full" ? " of changes" : ""}, restores {bytes(total(b))} · took {ms(b.durationMs)}
            </>
          ) : (
            <>
              {bytes(total(b))} · took {ms(b.durationMs)}
            </>
          )}
        </span>
      </span>
      {owner && b.status === "ok" ? (
        <Button variant="ghost" size="sm" onClick={onRestore}>
          Restore…
        </Button>
      ) : (
        <span />
      )}
      {Object.entries(b.files ?? {}).map(([name, part]) => part.warning && (
        <span key={name} className="col-span-full break-words text-xs text-warn-ink">{name} · {part.warning}</span>
      ))}
    </li>
  );
}

/**
 * Schedule, space and the restore drill, behind one closed disclosure. `open`
 * is read once, when the page mounts, so a drill finishing doesn't fold it
 * away under you.
 */
function SettingsFold({ open, children }: { open: boolean; children: ReactNode }) {
  const [initial] = useState(open);
  return (
    <details className="group mt-11" open={initial}>
      <summary className="cursor-pointer list-none text-[0.8125rem] text-ink-3 select-none hover:text-ink [&::-webkit-details-marker]:hidden">
        <span className="inline-block transition-transform group-open:rotate-90">›</span> Schedule, space and restore drills
      </summary>
      {children}
    </details>
  );
}

/** The schedule as levers: a breaker for automatic backups, detents for how often and how many. Applies straight away, with Undo. */
function ScheduleLevers({ sch, owner, className }: { sch: Schedule; owner: boolean; className?: string }) {
  const qc = useQueryClient();
  const set = useMutation({
    mutationFn: (next: Partial<Schedule>) => mod.setSchedule({ ...sch, ...next }),
    onSuccess: (_r, next) => {
      qc.invalidateQueries({ queryKey: ["backups"] });
      const before = sch;
      const what =
        next.enabled !== undefined
          ? next.enabled
            ? "Automatic backups are on."
            : "Automatic backups are off. Only backups you take by hand from now on."
          : next.fullEveryHours !== undefined
            ? `A full backup ${every(next.fullEveryHours)} from now on.`
            : next.incrementalEveryHours !== undefined
              ? next.incrementalEveryHours
                ? `The changes are saved ${every(next.incrementalEveryHours)}.`
                : "No backups of changes between full ones."
              : next.drillEnabled !== undefined
                ? next.drillEnabled
                  ? `A restore drill runs ${everyDays(sch.drillEveryDays)} from now on.`
                  : "No automatic restore drills. Run one by hand below."
                : next.drillEveryDays !== undefined
                  ? `A restore drill runs ${everyDays(next.drillEveryDays)} from now on.`
                  : `Keeping the last ${words(next.retainFull ?? sch.retainFull)} full backups.`;
      toast({ title: what, action: { label: "Undo", run: () => mod.setSchedule(before).then(() => qc.invalidateQueries({ queryKey: ["backups"] })) } });
    },
  });
  const dis = !owner || set.isPending;
  return (
    <Group label="Schedule" id="schedule" className={className} aside={owner ? undefined : "The owner sets the schedule"}>
      <Rows>
        <Lever
          lever={<Breaker label="Automatic backups" state={sch.enabled ? "on" : "off"} disabled={dis} onFlip={(v) => set.mutate({ enabled: v === "on" })} />}
          name="Automatic backups"
          status={
            sch.enabled ? (
              `On: a full backup ${every(sch.fullEveryHours)}${sch.incrementalEveryHours ? `, and the changes ${every(sch.incrementalEveryHours)}` : ""}.`
            ) : (
              <span className="text-warn-ink">Off: only backups you take by hand.</span>
            )
          }
        />
        <Lever
          name="Full backup"
          status="The whole box, from scratch."
          control={
            <Segmented
              label="Full backup every"
              disabled={dis || !sch.enabled}
              value={String(sch.fullEveryHours)}
              onChange={(v) => set.mutate({ fullEveryHours: Number(v) })}
              options={[12, 24, 48, 168].map((h) => ({ v: String(h), label: h === 12 ? "12 h" : h === 24 ? "Daily" : h === 48 ? "2 days" : "Weekly" }))}
            />
          }
        />
        <Lever
          name="Changes in between"
          status="Small and quick: only what changed since the last one. The database can go back to any moment in between either way."
          control={
            <Segmented
              label="Save changes every"
              disabled={dis || !sch.enabled}
              value={String(sch.incrementalEveryHours)}
              onChange={(v) => set.mutate({ incrementalEveryHours: Number(v) })}
              options={[0, 1, 6, 12].map((h) => ({ v: String(h), label: h === 0 ? "Off" : `${h} h` }))}
            />
          }
        />
        <Lever
          name="Keep"
          status="Older full backups, and the changes that hang off them, are pruned."
          control={
            <Segmented
              label="Full backups to keep"
              disabled={dis}
              value={String(sch.retainFull)}
              onChange={(v) => set.mutate({ retainFull: Number(v) })}
              options={[3, 7, 14, 30].map((n) => ({ v: String(n), label: String(n) }))}
            />
          }
        />
        <Lever
          lever={<Breaker label="Automatic restore drills" state={sch.drillEnabled ? "on" : "off"} disabled={dis} onFlip={(v) => set.mutate({ drillEnabled: v === "on" })} />}
          name="Restore drills"
          status={
            sch.drillEnabled ? (
              `Proves the newest backup restores, ${everyDays(sch.drillEveryDays)}, without touching anything live; every other drill replays the log to a moment between backups.`
            ) : (
              <span className="text-warn-ink">Off: backups are only checked when you run a drill.</span>
            )
          }
          control={
            <span className="flex items-center gap-2.5">
              <Throttle
                size="mini"
                label="Restore drill every so many days"
                unit="days"
                stops={DRILL_STOPS}
                value={sch.drillEveryDays}
                applied={sch.drillEveryDays}
                onCommit={(v) => !dis && sch.drillEnabled && set.mutate({ drillEveryDays: v })}
              />
              <span className="w-16 text-[0.8125rem] text-ink-2 tnum">{everyDays(sch.drillEveryDays).replace("every ", "")}</span>
            </span>
          }
        />
      </Rows>
      {set.isError && <ProblemNote className="mt-3" error={set.error} />}
    </Group>
  );
}

function Lever({ lever, name, status, control }: { lever?: ReactNode; name: string; status: ReactNode; control?: ReactNode }) {
  return (
    <li className="grid grid-cols-[2rem_minmax(0,1fr)] items-center gap-x-3 gap-y-2 py-2.5 sm:grid-cols-[2rem_11rem_minmax(0,1fr)_auto] sm:gap-x-4">
      <span className="flex">{lever}</span>
      <span className="text-[0.875rem] text-ink">{name}</span>
      <span className="col-start-2 text-[0.84375rem] text-ink-2 sm:col-start-auto">{status}</span>
      {control && <span className="col-start-2 sm:col-start-auto">{control}</span>}
    </li>
  );
}

const DRILL_STOPS = [1, 3, 7, 14, 30];
const everyDays = (n: number) => (n === 1 ? "every day" : n === 7 ? "every week" : `every ${n} days`);

/**
 * The restore drill: proves a backup restores, into a scratch copy, without
 * touching anything live. Shows the phases while it runs, then a receipt:
 * how long each step took and every database's tables and rows.
 */
function DrillBlock({ last, owner, hasBackup }: { last?: BackupDrill | null; owner: boolean; hasBackup: boolean }) {
  const qc = useQueryClient();
  const [id, setId] = useState<string | undefined>(undefined);
  const watching = id ?? (last?.status === "running" ? last.id : undefined);
  const live = useQuery({
    queryKey: ["drill", watching ?? ""],
    queryFn: () => mod.drillGet(watching!),
    enabled: !!watching,
    refetchInterval: (qq) => (qq.state.data?.status === "running" || !qq.state.data ? 1500 : false),
    refetchIntervalInBackground: true,
  });
  const start = useMutation({
    mutationFn: () => mod.drill(),
    onSuccess: (d) => {
      setId(d.id);
      qc.setQueryData(["drill", d.id], d);
    },
  });
  const cancel = useMutation({
    mutationFn: (x: string) => mod.drillCancel(x),
    onSuccess: (d) => qc.setQueryData(["drill", d.id], d),
  });
  const drill = (watching ? live.data : undefined) ?? last ?? undefined;
  const runningNow = drill?.status === "running";
  // When a drill we watched finishes, the overview's lastDrill and the page's sentence catch up.
  const finished = !!id && !!live.data && live.data.status !== "running";
  useEffect(() => {
    if (finished) void qc.invalidateQueries({ queryKey: ["backups"] });
  }, [finished, qc]);

  return (
    <div className="border-y border-rule py-3.5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-[44rem] text-[0.84375rem] text-ink-2">Restores the newest backup into a scratch copy and counts every table. Nothing live is touched.</p>
        {owner && hasBackup && !runningNow && (
          <Button size="md" onClick={() => start.mutate()} disabled={start.isPending}>
            {start.isPending ? "Starting…" : "Run a restore drill"}
          </Button>
        )}
        {owner && runningNow && (
          <Button size="md" variant="ghost" onClick={() => cancel.mutate(drill.id)} disabled={cancel.isPending}>
            Cancel the drill
          </Button>
        )}
      </div>
      {start.isError && <ProblemNote className="mt-3" error={start.error} />}
      {runningNow && drill && <DrillProgress d={drill} />}
      {drill && !runningNow && <DrillReceipt d={drill} />}
    </div>
  );
}

const steps: Array<{ key: string; words: string; phases: string[] }> = [
  { key: "restore", words: "Restore the backup into a scratch copy", phases: ["", "queued", "restore", "restoring"] },
  { key: "start", words: "Start a private Postgres on it", phases: ["start", "starting"] },
  { key: "verify", words: "Count every table of every database", phases: ["verify", "verifying", "counting"] },
  { key: "cleanup", words: "Throw the copy away", phases: ["cleanup", "cleaning"] },
];

/** The drill's steps as a checklist: done ✓, the current one with the pilot light, the rest waiting. */
function DrillProgress({ d }: { d: BackupDrill }) {
  const at = Math.max(0, steps.findIndex((x) => x.phases.includes(d.phase)));
  return (
    <ol className="mt-4 max-w-[36rem]" role="status" aria-live="polite" aria-label="Restore drill progress">
      {steps.map((x, i) => (
        <li key={x.key} className={cn("grid grid-cols-[1.25rem_minmax(0,1fr)_auto] items-center gap-x-2 py-1.5 text-[0.875rem]", i > at ? "text-ink-3" : "text-ink")}>
          <span className="grid place-items-center">{i < at ? <span className="text-ok">✓</span> : i === at ? <PilotLight state="busy" label="Running" /> : <span className="pilot" data-state="off" />}</span>
          <span>{x.words}</span>
          <span className="text-xs text-ink-3 tnum">
            {i === 0 && i === at && d.backupBytes > 0 ? `${int(d.percent)} % · ${bytes(d.restoredBytes)} of ${bytes(d.backupBytes)}` : ""}
          </span>
        </li>
      ))}
    </ol>
  );
}

/** The result as a receipt: an object, so it gets a box. */
function DrillReceipt({ d }: { d: BackupDrill }) {
  const passed = d.status === "passed";
  const dbs = d.databases ?? [];
  return (
    <article className={cn("mt-4 max-w-[46rem] rounded-[10px] border bg-paper-raised px-4 py-3.5", passed ? "border-rule-2" : "border-danger")}>
      <header className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <p className={cn("text-[0.9375rem] font-[550]", passed ? "text-ink" : "text-danger")}>
          {passed ? (d.targetTime ? "✓ The backup restores to a moment after it." : "✓ The backup restores.") : "× The drill failed."}{" "}
          <span className="font-[400] text-ink-3">
            {d.trigger === "schedule" ? "On schedule" : "Run by hand"}{d.source === "offsite" ? ", from the off-box copy" : ""}, {relative(d.finishedAt ?? d.startedAt)}
          </span>
        </p>
        <span className="ident text-[0.71875rem] text-ink-3">{d.backupLabel || d.backup}</span>
      </header>
      {passed ? (
        <p className="mt-1.5 text-[0.84375rem] text-ink-2">
          Restored in <b className="font-[550] text-ink">{secs(d.seconds.restore)}</b> · started in <b className="font-[550] text-ink">{secs(d.seconds.start)}</b> ·
          verified in <b className="font-[550] text-ink">{secs(d.seconds.verify)}</b>. The backup was taken {duration(d.backupAgeSeconds)} before the drill (
          {bytes(d.backupBytes)}){d.targetTime ? `; the log after it was replayed up to ${full(d.targetTime)}` : ""}.
        </p>
      ) : (
        <p className="mt-1.5 text-[0.84375rem] text-danger">
          {cap(d.message)}
          {d.hint && <span className="mt-1 block text-ink-2">{cap(d.hint)}</span>}
        </p>
      )}
      {dbs.length > 0 && (
        <ul className="mt-3 divide-y divide-rule border-t border-rule">
          {dbs.map((db) => (
            <li key={db.name} className="grid grid-cols-[1.25rem_minmax(0,1fr)_auto] items-baseline gap-x-2 py-2 text-[0.84375rem]">
              <span className={db.ok ? "text-ok" : "text-danger"} aria-label={db.ok ? "complete" : "incomplete"}>
                {db.ok ? "✓" : "×"}
              </span>
              <span className="min-w-0">
                <span className="ident text-ink">{db.name.replace(/^p_/, "")}</span>
                {(db.missing?.length ?? 0) > 0 && <span className="block text-danger">Missing: {db.missing!.join(", ")}</span>}
                {(db.problems?.length ?? 0) > 0 && <span className="block text-danger">Couldn’t read: {db.problems!.join(", ")}</span>}
              </span>
              <span className="text-ink-2 tnum">
                {count(db.tables, "table")}, {count(db.rows, "row")}
              </span>
            </li>
          ))}
        </ul>
      )}
    </article>
  );
}

/**
 * Copies off the box: whether every backup also goes, encrypted, to a
 * bucket elsewhere. Off, it says so plainly (the backups live and die with
 * this server) and offers the form; on, the newest copy, Test, Copy now and
 * Turn off. A new destination's passphrase is shown once, to keep. A
 * managed box copies to ShipTiffin's storage by itself: its passphrase,
 * made on the box, waits here until the owner says it's saved.
 */
function OffsiteBlock({ o, owner, now, limit, backups }: { o?: BackupOffsite | null; owner: boolean; now: number; limit: number; backups: Backup[] }) {
  const qc = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const [pass, setPass] = useState<string | null>(null);
  const [tested, setTested] = useState<BackupOffsiteTest | null>(null);
  const refresh = () => qc.invalidateQueries({ queryKey: ["backups"] });
  const test = useMutation({ mutationFn: mod.offsiteTest, onSuccess: setTested });
  const copy = useMutation({
    mutationFn: mod.offsiteCopy,
    onSuccess: (c) => toast({ title: c.status === "failed" ? "Copy failed. Check the destination below." : c.status === "ok" ? `Copied off the box. ${bytes(c.sentBytes)} sent.` : "Copying off the box now. It shows here when it’s done." }),
    onSettled: refresh,
  });
  const on = !!o?.enabled;
  const managed = on && !!o?.managed;
  const last = o?.lastOk;
  const failing = o?.lastCopy?.status === "failed" ? o.lastCopy : null;
  const expired = managed && !!o?.credentialsExpire && new Date(o.credentialsExpire).getTime() <= now;
  const recovery = last?.takenAt ?? backups.find((b) => b.id === last?.backup)?.startedAt;
  const since = recovery ?? o?.lastOkAt ?? o?.setAt;
  const stale = on && !!since && now - new Date(since).getTime() > limit * H;
  const paused = o?.state === "foreign" || expired;
  const status = !on ? (o?.managedMissing ? "setup incomplete" : "off") : paused ? "paused" : stale ? "overdue" : failing ? "copy failed" : last ? "on" : "waiting for first copy";
  if (!o) return <Group label="Copies off the box" id="offsite"><p className="text-warn-ink">Off-box backup status is unavailable. Check the box connection.</p></Group>;

  return (
    <Group label="Copies off the box" id="offsite" aside={status}>
      {pass && (
        <div className="mb-4 max-w-[46rem] rounded-[10px] border border-brass bg-paper-raised px-4 py-3.5" role="alert">
          <p className="text-[0.9375rem] font-[550] text-ink">Keep this passphrase somewhere safe, off this server.</p>
          <p className="mt-1 text-[0.84375rem] text-ink-2">
            The copies are encrypted with it. If this server is lost, a new box needs it to restore them. It’s shown only now.
          </p>
          <div className="mt-2.5 flex flex-wrap items-center gap-3">
            <CopyValue value={pass} className="text-[0.9375rem]" />
            <Button size="sm" variant="ghost" onClick={() => setPass(null)}>
              I’ve saved it
            </Button>
          </div>
        </div>
      )}
      {owner && on && o?.passphraseUnsaved && <SavePassphrase onSaved={refresh} />}
      {!on ? (
        <div className="border-y border-rule py-3.5">
          <p className="flex items-start gap-2 text-[0.9375rem] font-[550] text-warn-ink">
            <TriangleAlert className="mt-0.5 size-4 shrink-0" />
            {backups.length ? "Backups only on this server." : "No off-box destination configured."}
          </p>
          {o?.managedAvailable || o?.managedMissing ? (
            <p className="mt-1 max-w-[44rem] text-[0.84375rem] text-ink-2">{o.message}</p>
          ) : (
            <p className="mt-1 max-w-[44rem] text-[0.84375rem] text-ink-2">
              Losing this server also loses its local backups. Save encrypted copies in a bucket you own to recover your data on a replacement box.
            </p>
          )}
          {owner && !editing && (
            <div className="mt-3 flex flex-wrap items-center gap-2">
              {o?.managedAvailable && (
                <UseManaged
                  onDone={(r) => {
                    if (r.passphrase && !r.passphraseUnsaved) setPass(r.passphrase);
                    void refresh();
                  }}
                />
              )}
              <Button size="md" variant={o?.managedAvailable ? "ghost" : "primary"} onClick={() => setEditing(true)}>
                {o?.managedAvailable ? "Use my own bucket…" : "Set a destination…"}
              </Button>
            </div>
          )}
        </div>
      ) : (
        <div className="border-y border-rule py-3.5">
          <p className={cn("text-[0.875rem]", stale || expired || o?.state === "foreign" ? "text-danger" : "text-ink")}>
            {o?.state === "foreign"
              ? "This folder holds another box’s backups. Restore them on an empty box, or choose a different folder for this box."
              : expired
                ? "ShipTiffin’s backup storage comes with the subscription, and its access ran out. Copies resume when the box next checks in with an active subscription; or use a bucket of your own."
                : last
                  ? `Last copied ${relative(last.finishedAt ?? last.startedAt, now)}. ${bytes(last.sentBytes)} sent.`
                  : "No copy has succeeded yet. Losing this server could mean losing its data."}
          </p>
          {recovery && !paused && <p className="mt-1 text-[0.84375rem] text-ink-2">
            Backup started {full(recovery)}.{last?.postgresAt && ` The separate Postgres backup finished ${full(last.postgresAt)}.`}
          </p>}
          {stale && !paused && <p role="alert" className="mt-1 text-[0.84375rem] text-danger">No fresh off-box backup in the last {limit} hours. Test the destination and retry the copy.</p>}
          {managed && <p className="mt-1 max-w-[46rem] text-[0.84375rem] text-ink-2">If this server is lost, contact hello@shiptiffin.com to move the copies to a replacement box. Keep the passphrase private. You’ll need it to restore data and your source code to redeploy apps.</p>}
          <p className="ident mt-0.5 text-[0.71875rem] text-ink-3">
            {managed
              ? `ShipTiffin backup storage · encrypted with your passphrase · kept ${o?.retentionDays} days`
              : `s3://${o?.bucket}/${o?.prefix} · ${o?.endpoint?.replace(/^https:\/\//, "")} · kept ${o?.retentionDays} days`}
          </p>
          {failing && !expired && <p className="mt-1.5 text-[0.8125rem] text-danger">The latest copy failed: {failing.error}</p>}
          {o?.copying && <p className="mt-1.5 text-[0.8125rem] text-ink-2">Copying {o.copying} now…</p>}
          {owner && (
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Button size="sm" onClick={() => copy.mutate()} disabled={!backups.length || copy.isPending || !!o?.copying || o?.state !== "active" || expired}>
                {copy.isPending ? "Copying…" : "Copy now"}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => test.mutate()} disabled={test.isPending}>
                {test.isPending ? "Testing…" : "Test"}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setEditing((x) => !x)}>
                {managed ? "Use my own bucket…" : "Change…"}
              </Button>
              <Button size="sm" variant="danger-quiet" onClick={() => setLeaving(true)}>
                Turn off…
              </Button>
            </div>
          )}
          {(test.isError || copy.isError) && <ProblemNote className="mt-3" error={test.error ?? copy.error} />}
          {tested && (
            <ul className="mt-3 max-w-[40rem] text-[0.8125rem]" aria-label="Destination test">
              {(tested.steps ?? []).map((s) => (
                <li key={s.name} className="grid grid-cols-[1.25rem_minmax(0,1fr)_auto] gap-x-2 py-0.5">
                  <span className={s.ok ? "text-ok" : "text-danger"}>{s.ok ? "✓" : "×"}</span>
                  <span className={cn("min-w-0 break-words", s.ok ? "text-ink-2" : "text-danger")}>
                    {s.name}
                    {s.detail ? `: ${s.detail}` : ""}
                  </span>
                  <span className="text-ink-3 tnum">{ms(s.ms)}</span>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {owner && editing && (
        <OffsiteForm
          o={on && !managed ? o : null}
          onDone={(r) => {
            setEditing(false);
            if (r.passphrase) setPass(r.passphrase);
            toast({ title: r.state === "foreign" ? "Connected. The folder holds another box’s backups: restore them, or choose another folder." : "Copies off the box are on." });
            void refresh();
          }}
          onCancel={() => setEditing(false)}
        />
      )}
      <Confirm
        open={leaving}
        onClose={() => setLeaving(false)}
        title="Stop copying backups off the box?"
        body={
          managed
            ? "Backups stay on this server only. The copies already in ShipTiffin’s storage stay there; keep the passphrase to use them again."
            : "The box forgets the bucket and its keys; backups stay on this server only. The copies already in the bucket stay there; keep the passphrase to restore them."
        }
        action="Turn off"
        run={mod.offsiteOff}
        done={() => {
          void refresh();
          toast({ title: "Copies off the box are off. Backups are only on this server." });
        }}
      />
    </Group>
  );
}

/**
 * The passphrase a managed box made when it set up ShipTiffin's storage by
 * itself: hidden until asked for, then shown until the owner says it's
 * saved. Without it nobody, us included, can read the copies.
 */
function SavePassphrase({ onSaved }: { onSaved: () => void }) {
  const show = useMutation({ mutationFn: mod.offsitePassphrase });
  const saved = useMutation({ mutationFn: mod.offsitePassphraseSaved, onSuccess: onSaved });
  return (
    <div className="mb-4 max-w-[46rem] rounded-[10px] border border-brass bg-paper-raised px-4 py-3.5" role="alert">
      <p className="text-[0.9375rem] font-[550] text-ink">Save your backup passphrase.</p>
      <p className="mt-1 text-[0.84375rem] text-ink-2">
        The box encrypts off-server copies with this passphrase. We can’t read them or recover the passphrase for you. Keep it in a password manager on another device.
      </p>
      <div className="mt-2.5 flex flex-wrap items-center gap-3">
        {show.data ? (
          <CopyValue value={show.data.passphrase} className="text-[0.9375rem]" />
        ) : (
          <Button size="sm" onClick={() => show.mutate()} disabled={show.isPending}>
            {show.isPending ? "Showing…" : "Show passphrase"}
          </Button>
        )}
        <Button size="sm" variant="ghost" onClick={() => saved.mutate()} disabled={!show.data || saved.isPending}>
          I’ve saved it
        </Button>
      </div>
      {(show.isError || saved.isError) && <ProblemNote className="mt-3" error={show.error ?? saved.error} />}
    </div>
  );
}

/** Turns on the storage that comes with a managed box; a folder that holds an earlier server's copies needs their passphrase. */
function UseManaged({ onDone }: { onDone: (r: BackupOffsite) => void }) {
  const [asking, setAsking] = useState(false);
  const [pass, setPass] = useState("");
  const use = useMutation({
    mutationFn: () => mod.offsiteManaged(pass.trim() || undefined),
    onSuccess: (r) => {
      toast({ title: "Copies off the box are on: ShipTiffin backup storage." });
      onDone(r);
    },
  });
  return (
    <>
      <Button size="md" variant="primary" onClick={() => use.mutate()} disabled={use.isPending}>
        {use.isPending ? "Checking the storage…" : "Use ShipTiffin backup storage"}
      </Button>
      <Button size="sm" variant="ghost" onClick={() => setAsking((x) => !x)}>
        Copies from an earlier server…
      </Button>
      {asking && (
        <div className="flex w-full max-w-[28rem] flex-col gap-1">
          <Label htmlFor="off-managed-pass">Their passphrase</Label>
          <Input
            id="off-managed-pass"
            type="password"
            value={pass}
            onChange={(e) => setPass(e.target.value)}
            autoComplete="off"
            spellCheck={false}
            className="ident text-[0.875rem]"
          />
        </div>
      )}
      {use.isError && <ProblemNote className="mt-1 w-full" error={use.error} />}
    </>
  );
}

const offsiteFields: Array<{ k: keyof OffsiteInput; label: string; hint: string; type?: string }> = [
  { k: "endpoint", label: "Endpoint", hint: "https://<account>.r2.cloudflarestorage.com" },
  { k: "region", label: "Region", hint: "auto for R2, us-east-1, fsn1…" },
  { k: "bucket", label: "Bucket", hint: "tiffin-backups (it must exist)" },
  { k: "prefix", label: "Folder", hint: "tiffin (one per box)" },
  { k: "accessKeyId", label: "Access key ID", hint: "" },
  { k: "secretAccessKey", label: "Secret access key", hint: "", type: "password" },
  { k: "passphrase", label: "Passphrase", hint: "only to use copies another box made", type: "password" },
];

function OffsiteForm({ o, onDone, onCancel }: { o: BackupOffsite | null; onDone: (r: BackupOffsite) => void; onCancel: () => void }) {
  const [v, setV] = useState<Record<string, string>>({
    endpoint: o?.endpoint ?? "",
    region: o?.region ?? "",
    bucket: o?.bucket ?? "",
    prefix: o?.prefix ?? "",
    accessKeyId: o?.accessKeyId ?? "",
    secretAccessKey: "",
    passphrase: "",
  });
  const save = useMutation({
    mutationFn: () => {
      const body: Record<string, string> = {};
      for (const [k, x] of Object.entries(v)) if (x.trim()) body[k] = x.trim();
      return mod.offsiteSet(body as unknown as OffsiteInput);
    },
    onSuccess: onDone,
  });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
      className="mt-4 max-w-[46rem]"
    >
      <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
        {offsiteFields.map((f) => (
          <div key={f.k} className="flex min-w-0 flex-col gap-1">
            <Label htmlFor={`off-${f.k}`}>{f.label}</Label>
            <Input
              id={`off-${f.k}`}
              type={f.type ?? "text"}
              value={v[f.k] ?? ""}
              onChange={(e) => setV((x) => ({ ...x, [f.k]: e.target.value }))}
              placeholder={f.k === "secretAccessKey" && o ? "unchanged" : f.hint}
              autoComplete="off"
              spellCheck={false}
              className="ident text-[0.875rem]"
            />
          </div>
        ))}
      </div>
      <p className="mt-3 text-xs text-ink-3">
        The box writes, reads and deletes a test object first, then keeps the keys encrypted. A new destination gets a passphrase, shown once.
      </p>
      {save.isError && <ProblemNote className="mt-3" error={save.error} />}
      <div className="mt-3 flex gap-2">
        <Button type="submit" variant="primary" size="md" disabled={save.isPending || !v.endpoint.trim() || !v.bucket.trim() || !v.accessKeyId.trim()}>
          {save.isPending ? "Checking the bucket…" : o ? "Save" : "Check and turn on"}
        </Button>
        <Button type="button" variant="ghost" size="md" onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
