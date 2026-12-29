import { useQueries, useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { jq } from "@/api/jobs";
import { hooksQ, mod, mq } from "@/api/modules";
import { q } from "@/api/queries";
import { projectHooks } from "./hooks";
import { PARTS } from "./names";
import { PART_PAGE, partsOf, type ProjectPage } from "./sections";

/**
 * A project's services, and which of them it uses. Every project has them
 * all (Auth is added), but the sidebar lists the ones with something in
 * them and keeps the rest behind Add, so a small project has a short menu.
 *
 * What was in use is remembered per browser, so the list is right on the
 * first paint and only changes when the project does. One that can't be
 * read counts as in use: a fault is never hidden.
 */
export type Service = "postgres" | "valkey" | "storage" | "email" | "auth" | "jobs" | "payments" | "webhooks";

export const SERVICES: ReadonlyArray<{ id: Service; to: ProjectPage; label: string; sub: string; /** Only useful with an app. */ app?: boolean }> = [
  { id: "postgres", to: PART_PAGE.postgres.to, label: PARTS.postgres.name, sub: "Postgres tables and SQL" },
  { id: "valkey", to: PART_PAGE.valkey.to, label: PARTS.valkey.name, sub: "Fast keys, counters and a cache" },
  { id: "storage", to: PART_PAGE.storage.to, label: PARTS.storage.name, sub: "Uploads, images and downloads" },
  { id: "email", to: PART_PAGE.email.to, label: PARTS.email.name, sub: "Send email from your app", app: true },
  { id: "auth", to: PART_PAGE.auth.to, label: PARTS.auth.name, sub: "Accounts and sign-in for your users", app: true },
  { id: "jobs", to: PART_PAGE.jobs.to, label: PARTS.jobs.name, sub: "Background work and schedules" },
  { id: "payments", to: "/projects/$project/payments", label: "Cash Register", sub: "Sell passes and memberships", app: true },
  { id: "webhooks", to: "/projects/$project/webhooks", label: "Webhooks", sub: "Events from Stripe, GitHub and others" },
];

const KEY = "tiffin.services";
type Seen = Record<string, Service[]>;

function readSeen(): Seen {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(KEY) ?? "{}");
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Seen) : {};
  } catch {
    return {};
  }
}

function remember(project: string, list: Service[]) {
  try {
    localStorage.setItem(KEY, JSON.stringify({ ...readSeen(), [project]: list }));
  } catch {
    /* storage blocked: it is asked again next time */
  }
}

/** One answer about a service: in use, not in use, or not known yet. */
type Answer = { isError: boolean; isPending: boolean };
const used = (a: Answer, some: boolean): boolean | undefined => (a.isError ? true : a.isPending ? undefined : some);

/**
 * The services in use. `ready` turns true once every one has answered;
 * until then the list is what this browser saw last time.
 */
export function useServices(project: string): { inUse: Set<Service>; ready: boolean } {
  const once = { retry: false, refetchOnWindowFocus: false, refetchInterval: false, staleTime: 60_000 } as const;
  const state = useQuery(q.project(project));
  const res = state.data?.resources ?? [];
  const [tables, kv, files, mail, stats, runs, hooks] = useQueries({
    queries: [
      { ...mq.tables(project), ...once },
      { ...mq.kvStats(project), ...once },
      { ...mq.storage(project), ...once },
      { queryKey: ["messages", project, ""], queryFn: () => mod.recentMail(project), ...once },
      { ...jq.stats(project), ...once },
      { ...jq.runs(project), ...once },
      { ...hooksQ.sources, ...once },
    ],
  });
  const has = (prefix: string) => res.some((r) => r.address.startsWith(prefix));
  const answers: Record<Service, boolean | undefined> = {
    postgres: used(tables, (tables.data?.length ?? 0) > 0),
    valkey: used(kv, (kv.data?.keys ?? 0) > 0),
    storage: has("bucket/") || used(files, (files.data?.buckets ?? []).some((b) => (b.objects ?? 0) > 0)),
    email: used(mail, (mail.data?.length ?? 0) > 0),
    auth: used(state, partsOf(state.data).has("auth")),
    jobs: has("cron/") || has("queue/") || (used(stats, (stats.data?.length ?? 0) > 0) || used(runs, (runs.data?.length ?? 0) > 0) || (stats.isPending || runs.isPending ? undefined : false)),
    payments: used(state, res.some((r) => r.address === "service/payments")),
    webhooks: used(hooks, projectHooks(hooks.data ?? [], project).length > 0),
  };
  const [seen] = useState(() => readSeen()[project]);
  const ready = Object.values(answers).every((a) => a !== undefined);
  const list = SERVICES.filter((s) => answers[s.id] ?? seen?.includes(s.id)).map((s) => s.id);
  const key = list.join(",");
  useEffect(() => {
    if (ready) remember(project, key ? (key.split(",") as Service[]) : []);
  }, [ready, project, key]);
  return { inUse: new Set(list), ready };
}
