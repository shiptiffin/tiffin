// The box modules' API: storage, email, Postgres, Valkey, backups, observe.
// Types come from the generated OpenAPI schema; hidden operations (browser
// upload, mail stream, attachments) are typed by hand.
import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";
import { pagedQuery } from "@/lib/paged";
import { ApiError, request } from "./client";
import type { components, operations } from "./schema";

type S = components["schemas"];
type O = operations;
export type StorageInfo = S["StorageInfo"];
export type StorageBucket = S["StorageBucketInfo"];
export type StorageObject = S["StorageObject"];
export type StorageList = S["StorageObjectList"];
export type StorageContent = S["StorageObjectContent"];
export type Presigned = S["StoragePresigned"];
export type TrashEntry = S["StorageTrashEntry"];
export type Uploaded = S["StorageUploaded"];
export type FileLink = S["StorageFileLink"];
export type FilesResult = S["StorageFilesResult"];
export type UploadSession = S["StorageUploadSession"];
/** The Files console's changes to files, by path under the bucket, with their bodies. */
export type FilesWrites = {
  move: S["Storage-objects-moveRequest"];
  delete: S["Storage-objects-deleteRequest"];
};
export type EmailSummary = S["EmailSummary"];
export type EmailDetail = S["EmailDetail"];
export type EmailStatus = S["EmailStatus"];
export type Suppression = S["EmailSuppression"];
export type PgInfo = S["PostgresPGInfo"];
export type PgTable = S["PostgresPGTable"];
export type PgResult = S["PostgresPGSQLResult"];
export type PgStatement = S["PostgresPGStatementResult"];
export type PgBranch = S["PostgresPGBranch"];
export type PgBranchCreated = S["PostgresPGBranchCreated"];
export type PgSnapshot = S["PostgresPGSnapshot"];
export type KVStats = S["ValkeyKVStats"];
export type KVPage = S["ValkeyKVKeyPage"];
export type KVValue = S["ValkeyKVKeyValue"];
export type KVConnection = S["ValkeyKVConnection"];
export type KVTree = S["ValkeyKVTree"];
export type KVKeyInfo = S["ValkeyKVKeyInfo"];
export type KVWrite = S["ValkeyKVWriteResult"];
export type KVCommandResult = S["ValkeyKVCommandResult"];
/** The KV write operations, by path under /kv/, with their bodies. */
export type KVWrites = {
  set: S["ValkeySetBody"];
  "hash/set": S["ValkeyHashSetBody"];
  "hash/delete": S["ValkeyHashDelBody"];
  "list/push": S["ValkeyListPushBody"];
  "list/set": S["ValkeyListSetBody"];
  "list/remove": S["ValkeyListRemoveBody"];
  "set/add": S["ValkeySetAddBody"];
  "set/remove": S["ValkeySetRemoveBody"];
  "zset/add": S["ValkeyZsetAddBody"];
  "zset/remove": S["ValkeyZsetRemoveBody"];
  "zset/incr": S["ValkeyZsetIncrBody"];
  "stream/add": S["ValkeyStreamAddBody"];
  "stream/trim": S["ValkeyStreamTrimBody"];
  "stream/delete": S["ValkeyStreamDelBody"];
  expire: S["ValkeyExpireBody"];
  rename: S["ValkeyRenameBody"];
  delete: S["ValkeyDelBody"];
  "delete-prefix": S["ValkeyDeletePrefixBody"];
  undo: S["ValkeyUndoBody"];
};
export type BackupOverview = S["BackupOverview"];
export type Backup = S["Backup"];
export type BackupRestored = S["BackupRestored"];
export type BackupDrill = S["BackupDrill"];
export type BackupOffsite = S["BackupOffsite"];
export type BackupOffsiteTest = S["BackupOffsiteTest"];
export type OffsiteInput = S["BackupOffsiteInput"];
export type Overview = S["ObserveOverview"];
export type Issue = S["ObserveIssue"];
export type IssueDetail = S["ObserveIssueDetail"];
export type AlertsView = S["ObserveAlertsView"];
export type AlertRule = S["ObserveRule"];
export type AppMetrics = S["ObserveAppMetrics"];
export type LogsResult = S["ObserveLogsResult"];
export type ObserveSettings = S["ObserveSettings"];
export type OutsideCheck = S["Monitor"];
export type TraceSummary = S["ObserveTraceSummary"];
export type TraceDetail = S["ObserveTraceDetail"];
export type TraceSpan = S["ObserveSpan"];
export type QueueStats = S["QueueStats"];
export type QueueJob = S["QueueJob"];
export type QueueAttempt = S["QueueAttempt"];
export type QueueTopic = S["QueueTopic"];
export type QueueCron = S["QueueCronInfo"];
export type QueueReplay = S["QueueReplayResult"];
export type QueuePurge = S["QueuePurgeResult"];
export type WorkflowRun = S["QueueRun"];
export type WorkflowStep = S["QueueStep"];
export type WorkflowApproval = S["QueueApproval"];
export type AnalyticsOverview = S["AnalyticsOverview"];
export type AnalyticsBox = S["AnalyticsBoxOverview"];
export type AnalyticsRealtime = S["AnalyticsRealtimeView"];
export type AnalyticsFunnel = S["AnalyticsFunnelView"];
export type AnalyticsNext = S["AnalyticsNextView"];
export type AnalyticsEvents = S["AnalyticsEventsView"];
export type AnalyticsSetup = S["AnalyticsSetup"];
export type AnalyticsCount = S["AnalyticsCount"];
export type AnalyticsEvent = S["AnalyticsEventSummary"];
export type AnalyticsVitals = S["AnalyticsVitalsView"];
export type AnalyticsPrivacy = S["AnalyticsPrivacyView"];
export type StripeStatus = S["AnalyticsStripeStatus"];
export type StripeProducts = S["AnalyticsStripeProducts"];
export type AnalyticsPaths = S["AnalyticsPaths"];
export type Visit = S["AnalyticsVisit"];
export type VisitStep = S["AnalyticsStep"];
export type BoxJourneys = S["AnalyticsRollup"];
export type JourneysQuery = { period?: Period; outcome?: string; who?: string; source?: string; utmCampaign?: string; entry?: string; exit?: string; page?: string; version?: string };
export type Desk = S["Desk"];
export type Experiment = S["ExperimentsExperiment"];
export type ExperimentRound = S["ExperimentsRound"];
export type DeskChange = S["DeskChange"];
export type DeskChat = S["DeskChat"];
export type DeskTopic = S["DeskTopic"];
export type DeskModel = S["DeskModelChoice"];
export type RevenueReport = S["AnalyticsRevenueReport"];
export type RevenueTotals = S["AnalyticsRevenueTotals"];
export type RevenueCount = S["AnalyticsRevenueCount"];
export type UnmatchedPayment = S["AnalyticsUnmatchedPayment"];
/** A revenue read: a period or days, and the attribution model. */
export type RevenueQuery = Omit<NonNullable<import("./schema").operations["analytics-revenue"]["parameters"]["query"]>, "project">;
export type Period = NonNullable<NonNullable<import("./schema").operations["analytics-overview"]["parameters"]["query"]>["period"]>;
/** What an analytics read can ask for: a period or days, one app, the step and filters. */
export type AnalyticsQuery = Omit<NonNullable<import("./schema").operations["analytics-overview"]["parameters"]["query"]>, "project" | "limit">;
export type AnalyticsFilters = S["AnalyticsFilters"];
export type UsageHistory = S["ObserveUsageHistory"];
export type ProtectStatus = S["ProtectStatus"];
export type ProtectDecision = S["ProtectDecision"];
export type ProtectAlert = S["ProtectAlert"];
export type ProtectPatch = S["ProtectSettingsPatch"];
export type Limit = S["ProtectLimit"];
export type AppRuntime = S["RuntimeAppRuntime"];
export type EnvStatus = S["RuntimeEnvStatus"];
export type Deploy = S["RuntimeDeploy"];

// Link preview: what a shared link to a deploy's home page shows (internal/linkpreview).
export type LinkPreviewStatus = S["LinkSummary"]["status"];
export type LinkPreviewSummary = S["LinkSummary"];
export type LinkPreviewCheck = S["LinkCheck"];
export type LinkPreviewImage = S["ShareImage"];
export type LinkPreviewChange = S["LinkChange"];
export type LinkPreview = S["RuntimeLinkPreview"];
export type LogLine = S["RuntimeLogLine"];
export type AuthOverview = S["AuthOverview"];
export type AuthUser = S["AuthUser"];
export type AuthUserDetail = S["AuthUserDetail"];
export type AuthOrg = S["AuthOrg"];
export type AuthOrgDetail = S["AuthOrgDetail"];

const e = encodeURIComponent;
const P = (project: string) => `/v1/projects/${e(project)}`;
const qs = (o: Record<string, string | number | boolean | undefined>) => {
  const s = Object.entries(o)
    .filter(([, v]) => v !== undefined && v !== "" && v !== false)
    .map(([k, v]) => `${k}=${e(String(v))}`)
    .join("&");
  return s ? `?${s}` : "";
};
const arr = <T>(p: Promise<T[] | null>) => p.then((x) => x ?? []);

export const mod = {
  // storage
  storage: (p: string) => request<StorageInfo>("GET", `${P(p)}/storage`),
  objects: (p: string, bucket: string, prefix: string, cursor?: string, o: { flat?: boolean; limit?: number } = {}) =>
    request<StorageList>("GET", `${P(p)}/storage/buckets/${e(bucket)}/objects${qs({ prefix, delimiter: o.flat ? undefined : "/", cursor, limit: o.limit ?? 200 })}`),
  /** A file's bytes on the dashboard's own origin (thumbnails, previews, downloads). */
  fileUrl: (p: string, bucket: string, key: string, o: { w?: number; q?: number; f?: string; download?: boolean } = {}) =>
    `${P(p)}/storage/buckets/${e(bucket)}/file${qs({ key, w: o.w, q: o.q, f: o.f, download: o.download })}`,
  fileLink: (p: string, bucket: string, body: S["Storage-linkRequest"]) => request<FileLink>("POST", `${P(p)}/storage/buckets/${e(bucket)}/link`, body),
  filesWrite: <K extends keyof FilesWrites>(p: string, bucket: string, op: K, body: FilesWrites[K]) =>
    request<FilesResult>("POST", `${P(p)}/storage/buckets/${e(bucket)}/${op}`, body),
  filesUndo: (p: string, id: string) => request<FilesResult>("POST", `${P(p)}/storage/undo`, { id }),
  uploadStart: (p: string, bucket: string, body: S["Storage-upload-startRequest"]) =>
    request<UploadSession>("POST", `${P(p)}/storage/buckets/${e(bucket)}/uploads`, body),
  uploadPartUrl: (p: string, bucket: string, uploadId: string, n: number, key: string) =>
    `${P(p)}/storage/buckets/${e(bucket)}/uploads/${e(uploadId)}/parts/${n}${qs({ key })}`,
  uploadComplete: (p: string, bucket: string, uploadId: string, key: string) =>
    request<Uploaded>("POST", `${P(p)}/storage/buckets/${e(bucket)}/uploads/${e(uploadId)}/complete`, { key }),
  uploadAbort: (p: string, bucket: string, uploadId: string, key: string) =>
    request<void>("DELETE", `${P(p)}/storage/buckets/${e(bucket)}/uploads/${e(uploadId)}${qs({ key })}`),
  object: (p: string, bucket: string, key: string) => request<StorageContent>("GET", `${P(p)}/storage/buckets/${e(bucket)}/object${qs({ key })}`),
  presign: (p: string, bucket: string, key: string, expiresIn = 3600) =>
    request<Presigned>("POST", `${P(p)}/storage/buckets/${e(bucket)}/presign`, { key, method: "GET", expiresIn }),
  deleteObject: (p: string, bucket: string, key: string) => request<void>("DELETE", `${P(p)}/storage/buckets/${e(bucket)}/objects${qs({ key })}`),
  upload: async (p: string, bucket: string, key: string, file: File): Promise<Uploaded> => {
    const fd = new FormData();
    fd.set("key", key);
    fd.set("file", file);
    const res = await fetch(`${P(p)}/storage/buckets/${e(bucket)}/objects`, {
      method: "POST",
      body: fd,
      credentials: "same-origin",
      headers: { Accept: "application/json" },
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok)
      throw new ApiError({
        status: res.status,
        code: data.code ?? "internal",
        title: data.title ?? res.statusText,
        detail: data.detail,
        hint: data.hint,
        errors: data.errors,
      });
    return data as Uploaded;
  },
  credentials: (p: string) => request<Record<string, string>>("GET", `${P(p)}/storage/credentials`),
  trash: (p?: string) => arr(request<TrashEntry[] | null>("GET", `/v1/storage/trash${qs({ project: p })}`)),
  purge: (id: string) => request<void>("DELETE", `/v1/storage/trash/${e(id)}`),

  // email
  emailStatus: () => request<EmailStatus>("GET", "/v1/email"),
  /** One page of mail, newest first, searched and narrowed on the box. */
  messages: (p: string, o: { q?: string; all?: boolean; status?: EmailSummary["status"]; cursor?: string; limit?: number } = {}, signal?: AbortSignal) =>
    request<S["PageEmailSummary"]>("GET", `${P(p)}/email/messages${qs({ ...o, limit: o.limit ?? 50 })}`, undefined, signal),
  /** The latest mail (one page of up to 200), for summaries. */
  recentMail: async (p: string) => (await mod.messages(p, { all: true, limit: 200 })).items,
  message: (p: string, id: string) => request<EmailDetail>("GET", `${P(p)}/email/messages/${e(id)}`),
  deleteMessage: (p: string, id: string) => request<void>("DELETE", `${P(p)}/email/messages/${e(id)}`),
  clearInbox: (p: string) => request<{ deleted: number }>("DELETE", `${P(p)}/email/messages`),
  smtp: (p: string) => request<Record<string, string>>("GET", `${P(p)}/email/smtp`),
  suppressions: (p: string) => arr(request<Suppression[] | null>("GET", `${P(p)}/email/suppressions`)),
  suppress: (p: string, address: string, reason: Suppression["reason"]) =>
    request<Suppression>("POST", `${P(p)}/email/suppressions`, { address, reason }),
  unsuppress: (p: string, address: string) => request<void>("DELETE", `${P(p)}/email/suppressions/${e(address)}`),
  setRelay: (body: S["Email-relay-setRequest"]) => request<S["EmailRelay"]>("PUT", "/v1/email/relay", body),
  testRelay: (to: string) => request<S["EmailRelayTestResult"]>("POST", "/v1/email/relay/test", { to }),
  removeRelay: () => request<void>("DELETE", "/v1/email/relay"),
  attachmentUrl: (p: string, id: string, index: number) => `${P(p)}/email/messages/${e(id)}/attachments/${index}`,
  streamUrl: (p: string) => `${P(p)}/email/stream`,

  // postgres
  pg: (p: string) => request<PgInfo>("GET", `${P(p)}/postgres`),
  pgConnection: (p: string) => request<S["PostgresPGConnection"]>("GET", `${P(p)}/postgres/connection`),
  tables: (p: string, branch?: string) => arr(request<PgTable[] | null>("GET", `${P(p)}/tables${qs({ branch })}`)),
  /** Read-only: one statement in a READ ONLY transaction. */
  sql: (p: string, body: S["PostgresPGSQLRequest"]) => request<PgResult>("POST", `${P(p)}/sql`, body),
  /** Writes (DDL and DML), after a snapshot. Needs apply:irreversible. */
  sqlWrite: (p: string, body: S["PostgresPGSQLRequest"]) => request<PgResult>("POST", `${P(p)}/sql/write`, body),
  branches: (p: string) => arr(request<PgBranch[] | null>("GET", `${P(p)}/branches`)),
  createBranch: (p: string, name: string, from?: string) => request<PgBranchCreated>("POST", `${P(p)}/branches`, { name, ...(from ? { from } : {}) }),
  deleteBranch: (p: string, name: string) => request<void>("DELETE", `${P(p)}/branches/${e(name)}`),
  snapshots: (p: string) => arr(request<PgSnapshot[] | null>("GET", `${P(p)}/snapshots`)),
  restoreSnapshot: (p: string, id: string, confirm?: string) =>
    request<S["PostgresPGSnapshotRestored"]>("POST", `${P(p)}/snapshots/${e(id)}/restore`, confirm ? { confirm } : {}),

  // valkey
  kvStats: (p: string) => request<KVStats>("GET", `${P(p)}/kv/stats`),
  kvKeys: (p: string, match?: string, cursor?: string) => request<KVPage>("GET", `${P(p)}/kv/keys${qs({ match, cursor, count: 200 })}`),
  kvKey: (p: string, key: string, o: { cursor?: string; match?: string; count?: number } = {}) =>
    request<KVValue>("GET", `${P(p)}/kv/key${qs({ key, ...o })}`),
  kvTree: (p: string, o: { prefix?: string; delimiter?: string; match?: string; type?: string; expiry?: string; offset?: number; limit?: number }) =>
    request<KVTree>("GET", `${P(p)}/kv/tree${qs(o)}`),
  /** Secrets only with reveal, which needs full access to the project. */
  kvConnection: (p: string, reveal = false) => request<KVConnection>("GET", `${P(p)}/kv/connection${qs({ reveal })}`),
  /** Every write answers an undo id; one too big to undo answers 428 with a confirm value first. */
  kvWrite: <K extends keyof KVWrites>(p: string, op: K, body: KVWrites[K]) => request<KVWrite>("POST", `${P(p)}/kv/${op}`, body),
  kvCommand: (p: string, commands: string, write: boolean) =>
    request<S["ValkeyKVConsole"]>("POST", `${P(p)}/kv/command`, { commands, ...(write ? { write } : {}) }),

  // backups
  backups: () => request<BackupOverview>("GET", "/v1/backups"),
  backupNow: (kind: "full" | "incremental") => request<Backup>("POST", "/v1/backups", { kind }),
  /** Restores a set; with time (id "latest"), Postgres to that moment and the rest to the newest set before it. */
  restore: (id: string, targets: string[], confirm?: string, time?: string) =>
    request<BackupRestored>("POST", `/v1/backups/${e(id)}/restore`, { targets, ...(time ? { time } : {}), ...(confirm ? { confirm } : {}) }),
  setSchedule: (body: S["Backups-schedule-setRequest"]) => request<S["BackupSchedule"]>("PUT", "/v1/backups/schedule", body),
  /** Starts a restore drill of the newest good backup, or of one backup; poll drillGet until it isn't running. */
  drill: (backup?: string) => request<BackupDrill>("POST", backup ? `/v1/backups/${e(backup)}/drill` : "/v1/backups/drill", {}),
  drillGet: (id: string) => request<BackupDrill>("GET", `/v1/backups/drills/${e(id)}`),
  drillCancel: (id: string) => request<BackupDrill>("POST", `/v1/backups/drills/${e(id)}/cancel`, {}),
  /** Copies off the box: set (tested first; a new destination returns its passphrase once), test, copy now, off. */
  offsiteSet: (body: OffsiteInput) => request<BackupOffsite>("PUT", "/v1/backups/offsite", body),
  offsiteTest: () => request<BackupOffsiteTest>("POST", "/v1/backups/offsite/test", {}),
  offsiteCopy: () => request<S["BackupOffsiteCopy"]>("POST", "/v1/backups/offsite/copy", {}),
  offsiteOff: () => request<BackupOffsite>("DELETE", "/v1/backups/offsite"),
  /** A managed box's own storage (ShipTiffin's bucket): turn it on; show the passphrase the box made until the owner says it's saved. */
  offsiteManaged: (passphrase?: string) => request<BackupOffsite>("POST", "/v1/backups/offsite/managed", passphrase ? { passphrase } : {}),
  offsitePassphrase: () => request<S["BackupOffsitePassphrase"]>("POST", "/v1/backups/offsite/passphrase", {}),
  offsitePassphraseSaved: () => request<BackupOffsite>("POST", "/v1/backups/offsite/passphrase/saved", {}),

  // observe
  overview: () => request<Overview>("GET", "/v1/observe/overview"),
  apps: (project?: string, since = "1h") => arr(request<AppMetrics[] | null>("GET", `/v1/observe/apps${qs({ project, since })}`)),
  metrics: (query: string, since: string, step?: string) =>
    request<S["ObserveMetricsResult"]>("POST", "/v1/observe/metrics/query", { query, since, ...(step ? { step } : {}) }),
  logs: (body: S["ObserveLogsQueryBody"]) => request<LogsResult>("POST", "/v1/observe/logs/query", body),
  /** One page of error issues, most recently seen first, narrowed on the box. */
  issues: (o: { project?: string; status?: Issue["status"]; cursor?: string; limit?: number }, signal?: AbortSignal) =>
    request<S["PageObserveIssue"]>("GET", `/v1/observe/issues${qs({ ...o, limit: o.limit ?? 50 })}`, undefined, signal),
  issue: (id: string) => request<IssueDetail>("GET", `/v1/observe/issues/${e(id)}`),
  /** One page of request traces, slowest (or newest) first, narrowed on the box. */
  traces: (project: string, o: { since?: string; errors?: boolean; sort?: "slowest" | "recent"; cursor?: string; limit?: number }, signal?: AbortSignal) =>
    request<S["PageObserveTraceSummary"]>("GET", `/v1/observe/traces${qs({ project, ...o, limit: o.limit ?? 50 })}`, undefined, signal),
  trace: (project: string, id: string) => request<TraceDetail>("GET", `/v1/observe/traces/${e(id)}${qs({ project })}`),
  resolveIssue: (id: string, status: Issue["status"]) => request<Issue>("POST", `/v1/observe/issues/${e(id)}/resolve`, { status }),
  /** What fires now, and one page of history (newest first). */
  alerts: (cursor?: string, signal?: AbortSignal) => request<AlertsView>("GET", `/v1/observe/alerts${qs({ cursor, limit: 50 })}`, undefined, signal),
  rules: () => arr(request<AlertRule[] | null>("GET", "/v1/observe/alert-rules")),
  putRule: (name: string, body: S["ObserveRuleBody"]) => request<AlertRule>("PUT", `/v1/observe/alert-rules/${e(name)}`, body),
  deleteRule: (name: string) => request<void>("DELETE", `/v1/observe/alert-rules/${e(name)}`),
  testAlert: () => request<unknown>("POST", "/v1/observe/alerts/test", {}),
  observeSettings: () => request<ObserveSettings>("GET", "/v1/observe/settings"),
  setObserveSettings: (body: S["ObserveSettingsBody"]) => request<ObserveSettings>("PUT", "/v1/observe/settings", body),
  // the outside check (heartbeat)
  monitor: () => request<OutsideCheck>("GET", "/v1/monitor"),
  monitorSet: (url: string) => request<OutsideCheck>("PUT", "/v1/monitor", { url }),
  monitorTest: () => request<OutsideCheck>("POST", "/v1/monitor/test", {}),
  monitorOff: () => request<OutsideCheck>("DELETE", "/v1/monitor"),
};

/** What a jobs list can narrow to on the box. */
export type JobFilter = { queue?: string; state?: QueueJob["state"][]; kind?: Array<"job" | "cron" | "workflow">; q?: string };
/** What a workflow runs list can narrow to on the box. */
export type RunFilter = { workflow?: string; state?: WorkflowRun["state"][]; q?: string };

export const mod2 = {
  // queues
  queueStats: (p: string) => arr(request<QueueStats[] | null>("GET", `${P(p)}/queue/stats`)),
  /** One page of jobs, newest first, narrowed on the box. */
  jobs: (p: string, f: JobFilter & { cursor?: string; limit?: number } = {}, signal?: AbortSignal) =>
    request<S["PageQueueJob"]>(
      "GET",
      `${P(p)}/queue/jobs${qs({ queue: f.queue, state: f.state?.join(","), kind: f.kind?.join(","), q: f.q, cursor: f.cursor, limit: f.limit ?? 50 })}`,
      undefined,
      signal,
    ),
  job: (p: string, id: string) => request<QueueJob>("GET", `${P(p)}/queue/jobs/${e(id)}`),
  retryJob: (p: string, id: string) => request<QueueJob>("POST", `${P(p)}/queue/jobs/${e(id)}/retry`, {}),
  cancelJob: (p: string, id: string) => request<QueueJob>("POST", `${P(p)}/queue/jobs/${e(id)}/cancel`, {}),
  pause: (p: string, q: string) => request<unknown>("POST", `${P(p)}/queue/queues/${e(q)}/pause`, {}),
  resume: (p: string, q: string) => request<unknown>("POST", `${P(p)}/queue/queues/${e(q)}/resume`, {}),
  purge: (p: string, q: string, confirm?: string, dead?: boolean) =>
    request<QueuePurge>("POST", `${P(p)}/queue/queues/${e(q)}/purge`, { ...(confirm ? { confirm } : {}), ...(dead ? { dead } : {}) }),
  replay: (p: string, dryRun: boolean, queue?: string) =>
    request<QueueReplay>("POST", `${P(p)}/queue/dlq/replay`, { dryRun, ...(queue ? { queue } : {}) }),
  topics: (p: string) => arr(request<QueueTopic[] | null>("GET", `${P(p)}/queue/topics`)),
  crons: (p: string) => arr(request<QueueCron[] | null>("GET", `${P(p)}/queue/crons`)),
  triggerCron: (p: string, name: string) => request<unknown>("POST", `${P(p)}/queue/crons/${e(name)}/trigger`, {}),
  // workflows
  /** One page of workflow runs, newest first, narrowed on the box. */
  runs: (p: string, f: RunFilter & { cursor?: string; limit?: number } = {}, signal?: AbortSignal) =>
    request<S["PageQueueRun"]>("GET", `${P(p)}/workflows/runs${qs({ workflow: f.workflow, state: f.state?.join(","), q: f.q, cursor: f.cursor, limit: f.limit ?? 50 })}`, undefined, signal),
  run: (p: string, id: string) => request<WorkflowRun>("GET", `${P(p)}/workflows/runs/${e(id)}`),
  cancelRun: (p: string, id: string) => request<WorkflowRun>("POST", `${P(p)}/workflows/runs/${e(id)}/cancel`, {}),
  retryRun: (p: string, id: string) => request<WorkflowRun>("POST", `${P(p)}/workflows/runs/${e(id)}/retry`, {}),
  sendEvent: (p: string, name: string, payload?: unknown) => request<S["QueueEmitResult"]>("POST", `${P(p)}/workflows/events`, { name, payload }),
  wfApprovals: (p: string) => arr(request<WorkflowApproval[] | null>("GET", `${P(p)}/workflows/approvals`)),
  decide: (p: string, id: string, decision: "approve" | "reject", comment?: string) =>
    request<WorkflowApproval>("POST", `${P(p)}/workflows/approvals/${e(id)}`, { decision, ...(comment ? { comment } : {}) }),
  // analytics
  /** Every project's visits side by side (a key for all projects). */
  analyticsBox: (period: "24h" | "7d" | "30d") => request<AnalyticsBox>("GET", `/v1/analytics/box${qs({ period })}`),
  analytics: (p: string, period: Period) => request<AnalyticsOverview>("GET", `/v1/analytics/overview${qs({ project: p, period, limit: 8 })}`),
  /** The overview for a period or day range, one app and filters (see AnalyticsQuery). */
  analyticsView: (p: string, q: AnalyticsQuery, limit = 10) => request<AnalyticsOverview>("GET", `/v1/analytics/overview${qs({ project: p, ...q, limit })}`),
  realtime: (p: string, app?: string) => request<AnalyticsRealtime>("GET", `/v1/analytics/realtime${qs({ project: p, app })}`),
  events: (p: string, q: AnalyticsQuery, limit?: number) => request<AnalyticsEvents>("GET", `/v1/analytics/events${qs({ project: p, ...q, interval: undefined, limit })}`),
  next: (p: string, q: AnalyticsQuery, after: string, events?: string, signal?: AbortSignal) =>
    request<AnalyticsNext>("GET", `/v1/analytics/next${qs({ project: p, ...q, interval: undefined, page: undefined, after, events })}`, undefined, signal),
  funnel: (p: string, q: AnalyticsQuery, steps: string) => request<AnalyticsFunnel>("GET", `/v1/analytics/funnel${qs({ project: p, ...q, interval: undefined, steps })}`),
  /** Where visits begin, move and end, and what they click. */
  paths: (p: string, period: Period) => request<AnalyticsPaths>("GET", `/v1/analytics/paths${qs({ project: p, period })}`),
  /** Single visits, step by step, latest first, a page at a time. */
  journeys: (p: string, q: JourneysQuery, cursor?: string, signal?: AbortSignal) =>
    request<S["AnalyticsJourneys"]>("GET", `/v1/analytics/journeys${qs({ project: p, ...q, limit: 30, cursor })}`, undefined, signal).then((r) => ({ items: r.visits ?? [], nextCursor: r.nextCursor, total: r.total })),
  /** One visit; null once it is no longer kept. */
  visit: (p: string, id: string) => request<S["AnalyticsJourneys"]>("GET", `/v1/analytics/journeys${qs({ project: p, visit: id })}`).then((r) => r.visits?.[0] ?? null),
  personVisits: (p: string, person: string) => request<S["AnalyticsJourneys"]>("GET", `/v1/analytics/journeys${qs({ project: p, person, limit: 20 })}`),
  /** What became of every project's visits. */
  boxJourneys: (period: "24h" | "7d" | "30d") => request<BoxJourneys>("GET", `/v1/analytics/box/journeys${qs({ period })}`),
  // experiments
  experiments: (p: string) => request<S["Experiments-listResponse"]>("GET", `${P(p)}/experiments`).then((r) => r.experiments ?? []),
  experiment: (p: string, key: string) => request<Experiment>("GET", `${P(p)}/experiments/${e(key)}`),
  startExperiment: (p: string, key: string) => request<Experiment>("POST", `${P(p)}/experiments/${e(key)}/start`, {}),
  stopExperiment: (p: string, key: string, why: string) => request<Experiment>("POST", `${P(p)}/experiments/${e(key)}/stop`, { why }),
  finishExperiment: (p: string, key: string, lesson: string) => request<Experiment>("POST", `${P(p)}/experiments/${e(key)}/finish`, { lesson }),
  deleteExperiment: (p: string, key: string) => request<unknown>("DELETE", `${P(p)}/experiments/${e(key)}`),
  // front desk
  desk: (p: string) => request<Desk>("GET", `${P(p)}/desk`),
  setDesk: (p: string, c: DeskChange) => request<Desk>("PATCH", `${P(p)}/desk`, c),
  deskModels: (p: string) => request<S["Desk-modelsResponse"]>("GET", `/v1/desk/models${qs({ project: p })}`).then((r) => r.models ?? []),
  setDeskKey: (key: string) => request<unknown>("PUT", "/v1/desk/key", { key }),
  deskLearn: (p: string) => request<S["DeskKnowledge"]>("POST", `${P(p)}/desk/learn`, {}),
  deskTopics: (p: string) => request<S["Desk-topicsResponse"]>("GET", `/v1/desk/topics${qs({ project: p })}`).then((r) => r.topics ?? []),
  deskStatus: () => request<S["DeskStatus"]>("GET", "/v1/desk"),
  /** One page of conversations, the latest activity first, searched and filtered on the box. Without a project: every site's. */
  deskChats: (o: { project?: string; search?: string; show?: string; kind?: string; cursor?: string }, signal?: AbortSignal) =>
    request<S["PageDeskChat"]>("GET", `/v1/desk/chats${qs({ project: o.project, search: o.search || undefined, show: o.show, kind: o.kind, cursor: o.cursor, limit: 40 })}`, undefined, signal),
  deskChat: (id: string) => request<DeskChat>("GET", `/v1/desk/chats/${e(id)}`),
  setDeskChat: (id: string, waiting: boolean) => request<DeskChat>("PATCH", `/v1/desk/chats/${e(id)}`, { waiting }),
  deleteDeskChat: (id: string) => request<unknown>("DELETE", `/v1/desk/chats/${e(id)}`),
  deskReply: (id: string, text: string, subject: string) => request<DeskChat>("POST", `/v1/desk/chats/${e(id)}/replies`, { text, ...(subject ? { subject } : {}) }),
  vitals: (p: string, q: AnalyticsQuery) => request<AnalyticsVitals>("GET", `/v1/analytics/vitals${qs({ project: p, period: q.period, from: q.from, to: q.to, app: q.app, page: q.page, limit: 8 })}`),
  analyticsSetup: (p: string) => request<AnalyticsSetup>("GET", `/v1/analytics/setup${qs({ project: p })}`),
  /** The privacy policy text for the project's analytics settings, its version and a hash that changes with it. */
  analyticsPrivacy: (p: string) => request<AnalyticsPrivacy>("GET", `/v1/analytics/privacy${qs({ project: p })}`),
  /** Whether Stripe is connected for revenue, the hooks source its events and key come from, the import of the last 12 months and what keeps revenue incomplete. */
  stripe: (p: string) => request<StripeStatus>("GET", `/v1/analytics/stripe${qs({ project: p })}`),
  /** Connects revenue to the project's Stripe hook and imports the last 12 months (again, if that failed). 409 while attribution is off or the source has no key; 422 for a key Stripe refuses. */
  stripeConnect: (p: string) => request<StripeStatus>("POST", "/v1/analytics/stripe", { project: p }),
  /** Stores a Stripe source's API key, encrypted (422 for a key Stripe refuses). The key is never returned. */
  hooksSetKey: (source: string, value: string) => request<S["HooksSourceInfo"]>("PUT", `/v1/hooks/sources/${encodeURIComponent(source)}/key`, { value }),
  /** The Stripe account's products, how many imported payments each had, and which the project counts. */
  stripeProducts: (p: string) => request<StripeProducts>("GET", `/v1/analytics/stripe/products${qs({ project: p })}`),
  /** Which payments count: every one (all), or these products' (and those with no product). Re-imports nothing. */
  stripeProductsSet: (p: string, choice: { all: true } | { products: string[]; noProduct: boolean }) =>
    request<StripeProducts>("POST", "/v1/analytics/stripe/products", { project: p, ...choice }),
  /** Deletes every payment imported from Stripe; the project's Stripe hook stays. */
  stripeDisconnect: (p: string) => request<S["Analytics-stripe-disconnectResponse"]>("DELETE", `/v1/analytics/stripe${qs({ project: p })}`),
  revenue: (p: string, q: RevenueQuery) => request<RevenueReport>("GET", `/v1/analytics/revenue${qs({ project: p, ...q })}`),
  /** Matches the newest unmatched payments again: accounts may have signed up since. */
  revenueMatch: (p: string) => request<S["AnalyticsMatchResult"]>("POST", "/v1/analytics/revenue/match", { project: p }),
  // protection
  protect: () => request<ProtectStatus>("GET", "/v1/protect"),
  setProtect: (patch: ProtectPatch) => request<ProtectStatus>("PUT", "/v1/protect", patch),
  underAttack: (on: boolean, minutes?: number, hosts?: string[]) =>
    request<ProtectStatus>("POST", "/v1/protect/under-attack", { on, ...(minutes ? { minutes } : {}), ...(hosts?.length ? { hosts } : {}) }),
  protectTraffic: () => arr(request<S["ProtectTraffic"][] | null>("GET", "/v1/protect/traffic")),
  decisions: () => arr(request<ProtectDecision[] | null>("GET", "/v1/protect/decisions")),
  protectAlerts: () => arr(request<ProtectAlert[] | null>("GET", "/v1/protect/alerts?limit=50")),
  ban: (ip: string, duration: string, reason: string) => request<unknown>("POST", "/v1/protect/bans", { ip, duration, reason }),
  unban: (ip: string) => request<S["Protect-unbanResponse"]>("POST", "/v1/protect/unban", { ip }),
};

export const mod3 = {
  /** Memory, CPU, traffic and data over time, for the project or one app. */
  usageHistory: (p: string, range: "1h" | "24h" | "7d" | "30d", app?: string) => request<UsageHistory>("GET", `${P(p)}/usage/history${qs({ range, app })}`),
  // runtime
  runtime: (p: string, app: string) => request<AppRuntime>("GET", `${P(p)}/apps/${e(app)}/runtime`),
  deploys: (p: string, app: string, preview?: string) =>
    request<S["RuntimeDeployList"]>("GET", `${P(p)}/apps/${e(app)}/deploys${qs({ preview, limit: 50 })}`).then((r): Deploy[] => r.deploys ?? []),
  deploy: (p: string, app: string, id: string) => request<Deploy>("GET", `${P(p)}/apps/${e(app)}/deploys/${e(id)}`),
  buildLog: (p: string, app: string, id: string, offset = 0) =>
    request<S["RuntimeBuildLog"]>("GET", `${P(p)}/apps/${e(app)}/deploys/${e(id)}/build-log${qs({ offset })}`),
  buildLogStream: (p: string, app: string, id: string, offset: number) =>
    `${P(p)}/apps/${e(app)}/deploys/${e(id)}/build-log${qs({ offset, follow: true })}`,
  rollback: (p: string, app: string, id: string) => request<Deploy>("POST", `${P(p)}/apps/${e(app)}/deploys/${e(id)}/rollback`, {}),
  /** What a shared link to the deploy shows; wait (seconds) for a check still running. */
  linkPreview: (p: string, app: string, id: string, wait = 0) =>
    request<LinkPreview>("GET", `${P(p)}/apps/${e(app)}/deploys/${e(id)}/link-preview${qs({ wait: wait || undefined })}`),
  /** Reads the deploy's home page again, now. */
  checkLinkPreview: (p: string, app: string, id: string) => request<LinkPreview>("POST", `${P(p)}/apps/${e(app)}/deploys/${e(id)}/link-preview`, {}),
  restart: (p: string, app: string, preview?: string) => request<unknown>("POST", `${P(p)}/apps/${e(app)}/restart${qs({ preview })}`, {}),
  previews: (p: string, app: string) => arr(request<EnvStatus[] | null>("GET", `${P(p)}/apps/${e(app)}/previews`)),
  deletePreview: (p: string, app: string, name: string) => request<void>("DELETE", `${P(p)}/apps/${e(app)}/previews/${e(name)}`),
  sleepPreview: (p: string, app: string, name: string) => request<unknown>("POST", `${P(p)}/apps/${e(app)}/previews/${e(name)}/sleep`, {}),
  /** Starts the project's sleeping apps (or one) and answers once they are up. */
  wake: (p: string, app?: string) => arr(request<S["RuntimeWakeResult"][] | null>("POST", `${P(p)}/wake${qs({ app })}`, {})),
  appLogs: (p: string, app: string, o: { since?: string; preview?: string; deploy?: string }) =>
    request<S["RuntimeLogPage"]>("GET", `${P(p)}/apps/${e(app)}/logs${qs({ ...o, limit: 500 })}`),
  appLogStream: (p: string, app: string, o: { preview?: string; since?: string }) => `${P(p)}/apps/${e(app)}/logs${qs({ ...o, follow: true })}`,
  git: (p: string) => request<S["RuntimeGitInfo"]>("GET", `${P(p)}/git`),
  // auth (the project's own end users)
  auth: (p: string) => request<AuthOverview>("GET", `${P(p)}/auth`),
  /** One page of the project's users, newest first, searched on the box. */
  users: (p: string, search: string, cursor?: string, signal?: AbortSignal) =>
    request<S["PageAuthUser"]>("GET", `${P(p)}/auth/users${qs({ search, cursor, limit: 50 })}`, undefined, signal),
  user: (p: string, id: string) => request<AuthUserDetail>("GET", `${P(p)}/auth/users/${e(id)}`),
  ban: (p: string, id: string, reason: string) => request<S["AuthBanResult"]>("POST", `${P(p)}/auth/users/${e(id)}/ban`, reason ? { reason } : {}),
  unban: (p: string, id: string) => request<S["AuthBanResult"]>("POST", `${P(p)}/auth/users/${e(id)}/unban`, {}),
  revokeSessions: (p: string, id: string) => request<S["AuthRevokeResult"]>("POST", `${P(p)}/auth/users/${e(id)}/sessions/revoke`, {}),
  /** One page of the project's organizations, newest first, searched on the box. */
  orgs: (p: string, search: string, cursor?: string, signal?: AbortSignal) =>
    request<S["PageAuthOrg"]>("GET", `${P(p)}/auth/orgs${qs({ search, cursor, limit: 50 })}`, undefined, signal),
  org: (p: string, id: string) => request<AuthOrgDetail>("GET", `${P(p)}/auth/orgs/${e(id)}`),
};

export const mq = {
  storage: (p: string) => queryOptions({ queryKey: ["storage", p], queryFn: () => mod.storage(p), refetchInterval: 30_000 }),
  objects: (p: string, b: string, prefix: string) => queryOptions({ queryKey: ["objects", p, b, prefix], queryFn: () => mod.objects(p, b, prefix) }),
  trash: (p?: string) => queryOptions({ queryKey: ["trash", p ?? ""], queryFn: () => mod.trash(p) }),
  emailStatus: queryOptions({ queryKey: ["email-status"], queryFn: mod.emailStatus }),
  /** Mail a page at a time (the inbox), searched and narrowed on the box. */
  messagePages: (p: string, q: string, status?: EmailSummary["status"]) =>
    pagedQuery(["messages", p, "pages", q, status ?? ""], (cursor, signal) => mod.messages(p, { q: q || undefined, all: true, status, cursor }, signal)),
  message: (p: string, id: string) => queryOptions({ queryKey: ["message", p, id], queryFn: () => mod.message(p, id), staleTime: Infinity }),
  suppressions: (p: string) => queryOptions({ queryKey: ["suppressions", p], queryFn: () => mod.suppressions(p) }),
  pg: (p: string) => queryOptions({ queryKey: ["pg", p], queryFn: () => mod.pg(p) }),
  tables: (p: string, branch?: string) => queryOptions({ queryKey: ["tables", p, branch ?? ""], queryFn: () => mod.tables(p, branch) }),
  branches: (p: string) => queryOptions({ queryKey: ["branches", p], queryFn: () => mod.branches(p) }),
  snapshots: (p: string) => queryOptions({ queryKey: ["snapshots", p], queryFn: () => mod.snapshots(p) }),
  kvStats: (p: string) => queryOptions({ queryKey: ["kv-stats", p], queryFn: () => mod.kvStats(p), refetchInterval: 15_000 }),
  backups: queryOptions({ queryKey: ["backups"], queryFn: mod.backups, refetchInterval: 10_000 }),
  overview: queryOptions({ queryKey: ["overview"], queryFn: mod.overview, refetchInterval: 15_000 }),
  /** The latest issues (one page of up to 200), for summaries and counts; lists page with issuePages. */
  issues: (project?: string, status?: Issue["status"]) =>
    queryOptions({ queryKey: ["issues", project ?? "", status ?? ""], queryFn: async () => (await mod.issues({ project, status, limit: 200 })).items, refetchInterval: 30_000 }),
  issuePages: (project?: string, status?: Issue["status"]) =>
    pagedQuery(["issues", project ?? "", status ?? "", "pages"], (cursor, signal) => mod.issues({ project, status, cursor }, signal), { refetchInterval: 30_000 }),
  issue: (id: string) => queryOptions({ queryKey: ["issue", id], queryFn: () => mod.issue(id) }),
  /** The slowest traces (one page), for summaries; lists page with tracePages. */
  traces: (project: string, since: string, errors: boolean) =>
    queryOptions({ queryKey: ["traces", project, since, errors], queryFn: async () => (await mod.traces(project, { since, errors: errors || undefined })).items, enabled: !!project, refetchInterval: 30_000 }),
  tracePages: (project: string, since: string, errors: boolean, sort: "slowest" | "recent" = "slowest") =>
    pagedQuery(["traces", project, since, errors, sort, "pages"], (cursor, signal) => mod.traces(project, { since, errors: errors || undefined, sort, cursor }, signal), {
      enabled: !!project,
      refetchInterval: 30_000,
    }),
  trace: (project: string, id: string) => queryOptions({ queryKey: ["trace", project, id], queryFn: () => mod.trace(project, id), staleTime: Infinity }),
  /** What fires now and the latest history. */
  alerts: queryOptions({ queryKey: ["alerts"], queryFn: () => mod.alerts(), refetchInterval: 30_000 }),
  /** Alert history a page at a time (each page repeats what fires now). */
  alertPages: infiniteQueryOptions({
    queryKey: ["alerts", "pages"],
    initialPageParam: "",
    queryFn: ({ pageParam, signal }) => mod.alerts(pageParam || undefined, signal),
    getNextPageParam: (last: AlertsView) => last.nextCursor || undefined,
    refetchInterval: 30_000,
  }),
  rules: queryOptions({ queryKey: ["rules"], queryFn: mod.rules }),
  monitor: queryOptions({ queryKey: ["monitor"], queryFn: mod.monitor, refetchInterval: 30_000 }),
  // Polled by the shell for the alarm state; stops when the box has no protection module.
  experiments: (p: string) => queryOptions({ queryKey: ["experiments", p], queryFn: () => mod2.experiments(p), staleTime: 60_000 }),
  experiment: (p: string, key: string) => queryOptions({ queryKey: ["experiments", p, key], queryFn: () => mod2.experiment(p, key), staleTime: 60_000 }),
  /** Every Front Desk on the box: who is waiting for a reply (the sidebar's badge), and the sites to filter by. */
  deskStatus: queryOptions({ queryKey: ["desk", "status"], queryFn: () => mod2.deskStatus(), staleTime: 60_000, retry: false, refetchInterval: (q) => (q.state.error ? false : 120_000) }),
  protect: queryOptions({ queryKey: ["protect"], queryFn: mod2.protect, retry: false, refetchInterval: (q) => (q.state.error ? false : 20_000) }),
  wfApprovals: (p: string) => queryOptions({ queryKey: ["wf-approvals", p], queryFn: () => mod2.wfApprovals(p), refetchInterval: 15_000 }),
  run: (p: string, id: string) => queryOptions({ queryKey: ["run", p, id], queryFn: () => mod2.run(p, id), refetchInterval: 5_000 }),
  crons: (p: string) => queryOptions({ queryKey: ["crons", p], queryFn: () => mod2.crons(p), refetchInterval: 30_000 }),
  topics: (p: string) => queryOptions({ queryKey: ["topics", p], queryFn: () => mod2.topics(p) }),
};

// ------------------------------------------------------------------ deployments (project-wide)

export type ProjectDeployList = S["RuntimeProjectDeployList"];
/** What the project's Deployments list can narrow to. */
export type DeployFilter = NonNullable<O["project-deploys"]["parameters"]["query"]>;

export const deploysApi = {
  /** Every app's deploys in one list, newest first, filtered on the box; `next` is the cursor of the next (older) page. */
  projectDeploys: (p: string, f: DeployFilter = {}) =>
    request<ProjectDeployList>("GET", `${P(p)}/deploys${qs({ ...f, env: f.env === "all" ? undefined : f.env, limit: f.limit ?? 50 })}`).then((r) => ({
      deploys: (r.deploys ?? []) as Deploy[],
      next: r.nextCursor,
    })),
  /** A one-use link (a minute) that opens a deploy's own address for an hour, for people signed in here. */
  deployLink: (url: string) => request<S["RuntimeDeployLink"]>("POST", "/v1/deploy-link", { url } satisfies S["Deploy-linkRequest"]),
  /** One deploy's runtime log lines, followed as server-sent events. */
  deployLogStream: (p: string, app: string, deploy: string, o: { preview?: string; since?: string }) => `${P(p)}/apps/${e(app)}/logs${qs({ ...o, deploy, follow: true })}`,
};

// ------------------------------------------------------------------ DNS records (a domain's zone)

export type ZoneRecords = S["DomainsZoneRecords"];
export type ZoneRecord = S["DomainsZoneRecord"];
export type DnsLookup = S["DomainsDNSLookup"];
export type DnsLookupType = NonNullable<NonNullable<O["dns-lookup"]["parameters"]["query"]>["type"]>;
type DnsRecordInput = S["Record"];

export const dnsApi = {
  /** Every record in the zone that holds `name`, from the connected DNS provider. 412: no provider holds it (admins only). */
  records: (name: string) => request<ZoneRecords>("GET", `/v1/dns/records${qs({ name })}`),
  /** Each name and type ends up with exactly these values: send every value you want to keep. */
  setRecords: (records: DnsRecordInput[]) => request<S["Dns-records-setResponse"]>("PUT", "/v1/dns/records", { records } satisfies S["Dns-records-setRequest"]),
  /** Deletes these: with a value, exactly that record; without, every record of that type at that name. 409 for records the box relies on. */
  deleteRecords: (records: S["DomainsRecordRef"][]) =>
    request<S["DomainsRecordsDeleted"]>("POST", "/v1/dns/records/delete", { records } satisfies S["Dns-records-deleteRequest"]),
  /** What public DNS answers now (the box's resolvers). */
  lookup: (name: string, type: DnsLookupType) => request<DnsLookup>("GET", `/v1/dns/lookup${qs({ name, type })}`),
};

// ------------------------------------------------------------------ email relay providers and delivery events (box-wide)

export type EmailPreset = S["EmailPreset"];
export type EmailWebhook = S["EmailWebhook"];
export type EmailEvent = S["EmailEvent"];
export type EmailProvider = EmailPreset["id"];
export type EmailEventsProvider = EmailWebhook["provider"];

export const emailApi = {
  /** The mail services the box can fill in, with where to get keys and how events come back. */
  providers: () => arr(request<EmailPreset[] | null>("GET", "/v1/email/providers")),
  /** Point the box at a relay; with a provider, only the key (plus region or username for some) is needed. */
  setRelay: (body: S["Email-relay-setRequest"]) => request<EmailStatus>("PUT", "/v1/email/relay", body),
  /** Save the key the box checks a provider's event requests with. Postmark: the box makes it, and secretUrl comes back once. */
  setWebhook: (provider: EmailEventsProvider, key?: string) =>
    request<S["EmailWebhookOut"]>("PUT", `/v1/email/webhooks/${e(provider)}`, key ? { key } : {}),
  removeWebhook: (provider: EmailEventsProvider) => request<void>("DELETE", `/v1/email/webhooks/${e(provider)}`),
};

export const emailQ = {
  providers: queryOptions({ queryKey: ["email-providers"], queryFn: emailApi.providers, staleTime: Infinity }),
};

// ------------------------------------------------------------------ webhooks (the box's inbox; see docs/guide/hooks.md)

export type HookSource = S["HooksSourceInfo"];
export type HookTaker = S["HooksTaker"];
export type HookRecon = S["HooksReconInfo"];
export type HookEvent = S["HooksEventInfo"];
export type HookEventDetail = S["HooksEventDetail"];
export type HookStatus = HookEvent["status"];

export const hooksApi = {
  /** Every source the key can see: the box's shared ones and each project's own. */
  sources: () => request<HookSource[] | null>("GET", "/v1/hooks/sources").then((x) => x ?? []),
  /** A source's events, newest first (30 days kept); status narrows them, and project to that project's share (a project's key may read its share of a shared source). */
  events: (source: string, status?: HookStatus, project?: string, limit = 50) =>
    request<HookEvent[] | null>("GET", `/v1/hooks/sources/${e(source)}/events${qs({ status, project, limit })}`).then((x) => x ?? []),
  /** One event with the headers kept and its body as the sender sent it. */
  event: (id: string) => request<HookEventDetail>("GET", `/v1/hooks/events/${e(id)}`),
  /** Routes and delivers the event again, with the config as it is now. */
  replay: (id: string) => request<HookEvent>("POST", `/v1/hooks/events/${e(id)}/replay`),
  /** Stores a source's signing secret (never shown again). */
  setSecret: (source: string, value: string) => request<HookSource>("PUT", `/v1/hooks/sources/${e(source)}/secret`, { value }),
};

export const hooksQ = {
  sources: queryOptions({ queryKey: ["hooks-sources"], queryFn: hooksApi.sources, refetchInterval: 15_000 }),
  events: (source: string, status?: HookStatus, project?: string) =>
    queryOptions({
      queryKey: ["hook-events", source, status ?? "", project ?? ""],
      queryFn: () => hooksApi.events(source, status, project),
      refetchInterval: 15_000,
    }),
  event: (id: string) => queryOptions({ queryKey: ["hook-event", id], queryFn: () => hooksApi.event(id), staleTime: Infinity }),
};

// ------------------------------------------------------------------ cash register (what a project sells, and its orders)

export type PaymentsStatus = S["PaymentsStatus"];
export type PaymentsOrder = S["PaymentsOrder"];
export type PaymentsOffer = S["PaymentsOfferInfo"];
export type PaymentsAccount = S["PaymentsAccountInfo"];

export const paymentsApi = {
  status: (p: string) => request<PaymentsStatus>("GET", `${P(p)}/payments`),
  orders: (p: string, find: string) => request<PaymentsOrder[] | null>("GET", `${P(p)}/payments/orders${qs({ find: find || undefined, limit: 100 })}`).then((r) => r ?? []),
  accounts: () => request<PaymentsAccount[] | null>("GET", "/v1/payments/accounts").then((r) => r ?? []),
  /** Box admins only. The key is sealed on the box and never shown again. */
  connect: (key: string, name?: string) => request<PaymentsAccount>("POST", "/v1/payments/accounts", { key, ...(name ? { name } : {}) }),
  /** amount in the currency's smallest unit; none: all that is left. */
  refund: (p: string, id: string, amount?: number) => request<PaymentsOrder>("POST", `${P(p)}/payments/orders/${e(id)}/refund`, amount ? { amount } : {}),
  end: (p: string, id: string) => request<PaymentsOrder>("POST", `${P(p)}/payments/orders/${e(id)}/end`),
  give: (p: string, offer: string, email: string) => request<PaymentsOrder>("POST", `${P(p)}/payments/orders`, { offer, email }),
};

export const paymentsQ = {
  status: (p: string) => queryOptions({ queryKey: ["payments", p, "status"], queryFn: () => paymentsApi.status(p), staleTime: 30_000 }),
  orders: (p: string, find = "") => queryOptions({ queryKey: ["payments", p, "orders", find], queryFn: () => paymentsApi.orders(p, find), staleTime: 15_000, refetchInterval: 30_000 }),
  accounts: queryOptions({ queryKey: ["payments-accounts"], queryFn: paymentsApi.accounts, staleTime: 60_000 }),
};

// ------------------------------------------------------------------ mailroom (people who signed up, and the emails they can say no to)

export type MailroomStatus = S["MailroomStatus"];
export type MailTopic = S["MailroomTopicInfo"];
export type MailEmail = S["MailroomEmailInfo"];
export type MailSend = S["MailroomSendInfo"];
export type MailPreview = S["MailroomPreview"];
export type MailPerson = S["MailroomPersonInfo"];
export type MailPersonView = S["MailroomPersonView"];
export type MailHappened = S["MailroomHappened"];
export type Announcement = S["MailroomAnnouncement"];
export type MailLetter = S["MailroomLetter"];
export type PeopleFilter = { project?: string; search?: string; topic?: string; show?: string };

const M = (p: string) => `${P(p)}/mailroom`;
export const mailroomApi = {
  status: (p: string) => request<MailroomStatus>("GET", M(p)),
  email: (p: string, name: string) => request<S["MailroomEmailView"]>("GET", `${M(p)}/emails/${e(name)}`),
  preview: (p: string, name: string) => request<MailPreview>("GET", `${M(p)}/emails/${e(name)}/preview`),
  test: (p: string, name: string, to: string) => request<void>("POST", `${M(p)}/emails/${e(name)}/test`, { to }),
  /** Holds one email, or everything the project's mailroom sends. */
  pause: (p: string, on: boolean, name?: string) => request<MailroomStatus>("POST", `${M(p)}/${on ? "pause" : "resume"}${qs({ email: name })}`),
  cancel: (p: string, send: string) => request<void>("DELETE", `${M(p)}/sends/${e(send)}`),
  people: (f: PeopleFilter & { cursor?: string; limit?: number }, signal?: AbortSignal) => request<S["PageMailroomPersonInfo"]>("GET", `/v1/mailroom/people${qs(f)}`, undefined, signal),
  person: (p: string, id: string) => request<MailPersonView>("GET", `${M(p)}/people/${e(id)}`),
  stop: (p: string, id: string) => request<MailPersonView>("POST", `${M(p)}/people/${e(id)}/stop`),
  forget: (p: string, id: string) => request<void>("DELETE", `${M(p)}/people/${e(id)}`),
  announcements: (p: string) => request<Announcement[] | null>("GET", `${M(p)}/announcements`).then((r) => r ?? []),
  announcement: (p: string, id: string) => request<Announcement>("GET", `${M(p)}/announcements/${e(id)}`),
  save: (p: string, id: string | undefined, l: MailLetter) => (id ? request<Announcement>("PUT", `${M(p)}/announcements/${e(id)}`, l) : request<Announcement>("POST", `${M(p)}/announcements`, l)),
  /** An announcement as people would get it; nothing is kept. */
  look: (p: string, l: MailLetter) => request<MailPreview>("POST", `${M(p)}/look`, l),
  tryOut: (p: string, id: string, to: string) => request<void>("POST", `${M(p)}/announcements/${e(id)}/test`, { to }),
  /** read: changedAt of the draft that was looked at. */
  send: (p: string, id: string, how: { people: number; at?: string; read?: string }) => request<Announcement>("POST", `${M(p)}/announcements/${e(id)}/send`, how),
  halt: (p: string, id: string) => request<Announcement>("POST", `${M(p)}/announcements/${e(id)}/stop`),
  discard: (p: string, id: string) => request<void>("DELETE", `${M(p)}/announcements/${e(id)}`),
  box: () => request<S["MailroomBoxInfo"]>("GET", "/v1/mailroom/box"),
  setAddress: (address: string) => request<S["MailroomBoxInfo"]>("PUT", "/v1/mailroom/box", { address }),
  release: () => request<S["MailroomBoxInfo"]>("POST", "/v1/mailroom/release"),
};

export const mailroomQ = {
  status: (p: string) => queryOptions({ queryKey: ["mailroom", p, "status"], queryFn: () => mailroomApi.status(p), staleTime: 15_000, refetchInterval: 60_000 }),
  email: (p: string, name: string) => queryOptions({ queryKey: ["mailroom", p, "email", name], queryFn: () => mailroomApi.email(p, name), staleTime: 15_000, refetchInterval: 30_000 }),
  preview: (p: string, name: string) => queryOptions({ queryKey: ["mailroom", p, "preview", name], queryFn: () => mailroomApi.preview(p, name), staleTime: 5 * 60_000, retry: false }),
  person: (p: string, id: string) => queryOptions({ queryKey: ["mailroom", p, "person", id], queryFn: () => mailroomApi.person(p, id), staleTime: 10_000 }),
  announcements: (p: string) => queryOptions({ queryKey: ["mailroom", p, "announcements"], queryFn: () => mailroomApi.announcements(p), staleTime: 10_000, refetchInterval: 30_000 }),
  box: queryOptions({ queryKey: ["mailroom-box"], queryFn: mailroomApi.box, staleTime: 60_000 }),
};

// ------------------------------------------------------------------ sign-in providers (box-wide keys for every project's apps)

export type BoxProviders = S["AuthBoxProviders"];
export type BoxProvider = S["AuthBoxProviderState"];
export type ProviderState = S["AuthProviderState"];
/** What the box owner sets for a provider; omit clientSecret/privateKey to keep the stored one. */
export type BoxProviderInput = S["Auth-provider-setRequest"];

export const signInApi = {
  /** Every provider with its box-wide setup (never a secret) and the one callback URL. */
  providers: () => request<BoxProviders>("GET", "/v1/auth/providers"),
  /** Box admins only. */
  set: (id: string, body: BoxProviderInput) => request<BoxProvider>("PUT", `/v1/auth/providers/${e(id)}`, body),
  /** Box admins only. Projects in usedBy lose the button until they get keys again. */
  remove: (id: string) => request<BoxProvider>("DELETE", `/v1/auth/providers/${e(id)}`),
  /** This app's own keys, saved as the project's secrets (one change, with Undo). Empty fields keep stored values. */
  setAppKeys: (project: string, id: string, body: S["AppKeysInBody"]) =>
    request<ProviderState>("PUT", `/v1/projects/${e(project)}/auth/providers/${e(id)}/keys`, body),
  /** Back to the box-wide keys: deletes the project's own secrets for the provider. */
  removeAppKeys: (project: string, id: string) => request<ProviderState>("DELETE", `/v1/projects/${e(project)}/auth/providers/${e(id)}/keys`),
  /** The app's current redirect URI is registered with the provider. */
  confirmCallback: (project: string, id: string) => request<ProviderState>("POST", `/v1/projects/${e(project)}/auth/providers/${e(id)}/callback-confirm`, {}),
};

export const signInQ = {
  providers: queryOptions({ queryKey: ["signin-providers"], queryFn: signInApi.providers, staleTime: 30_000 }),
};

// ------------------------------------------------------------------ the box's own mail, email sign-in, sending domains

export type BoxMailResult = S["BoxMailResult"];
export type BoxSender = S["EmailBoxSender"];
export type BoxMessage = EmailSummary;
export type SendingDomain = S["EmailSendingDomain"];
export type SendingRecord = S["EmailSendingRecord"];
export type SendingView = S["EmailSendingView"];

const SD = (p: string) => `${P(p)}/email/sending-domain`;

export const boxMail = {
  sender: () => request<BoxSender>("GET", "/v1/email/box"),
  setSender: (body: S["Email-box-setRequest"]) => request<BoxSender>("PUT", "/v1/email/box", body),
  /** One page of the box's own mail, newest first. */
  messages: (cursor?: string, signal?: AbortSignal) => request<S["PageEmailSummary"]>("GET", `/v1/email/box/messages${qs({ cursor, limit: 10 })}`, undefined, signal),
  message: (id: string) => request<EmailDetail>("GET", `/v1/email/box/messages/${e(id)}`),
  setEmail: (person: string, email: string) => request<S["Person"]>("PUT", `/v1/people/${e(person)}/email`, { email } satisfies S["Person-email-setRequest"]),
  /** A fresh sign-in link, emailed to them too. */
  emailLink: (person: string) => request<S["Invite"]>("POST", `/v1/people/${e(person)}/login-link?email=true`),
  signInAvailable: () => request<S["EmailSignInStatus"]>("GET", "/v1/session/email"),
  emailSignIn: (email: string) => request<S["EmailSignInAnswer"]>("POST", "/v1/session/email", { email } satisfies S["Session-emailRequest"]),
  sending: (project: string, domain?: string) => request<SendingView>("GET", `${SD(project)}${qs({ domain })}`),
  startSending: (project: string, domain: string, local: string) =>
    request<SendingView>("POST", SD(project), { domain, local } satisfies S["Email-sending-domain-setRequest"]),
  checkSending: (project: string) => request<SendingView>("POST", `${SD(project)}/check`),
  stopSending: (project: string) => request<SendingView>("DELETE", SD(project)),
};

export const boxMailQ = {
  sender: queryOptions({ queryKey: ["box-mail-sender"], queryFn: boxMail.sender, retry: false }),
  messages: { ...pagedQuery(["box-mail-messages"], boxMail.messages), retry: false },
  signIn: queryOptions({ queryKey: ["session-email"], queryFn: boxMail.signInAvailable, retry: false, staleTime: 60_000 }),
  sending: (project: string) =>
    queryOptions({
      queryKey: ["email-sending", project],
      queryFn: () => boxMail.sending(project),
      retry: false,
      // While the box waits for the provider, follow along.
      refetchInterval: (q) => (q.state.data?.setup?.state === "verifying" ? 20_000 : false),
    }),
};

// ------------------------------------------------------------------ project icons

/** One of a project's icons. `url` changes with the image, so the browser keeps it for good. */
export type IconImage = S["RuntimeIconImage"];
export type IconInfo = S["RuntimeIconInfo"];

const iconPath = (project: string) => `${P(project)}/icon`;

export const iconQuery = (project: string) =>
  queryOptions({
    queryKey: ["project-icon", project],
    queryFn: () => request<IconInfo>("GET", iconPath(project)),
    staleTime: 5 * 60_000,
    retry: false,
  });

const base64 = async (b: Blob) => {
  const bytes = new Uint8Array(await b.arrayBuffer());
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
};

/** Uploads an image (PNG, JPEG, GIF, WebP, ICO or SVG, ≤ 512 KB); with an SVG, a PNG of it for email. */
export async function uploadIcon(project: string, image: Blob, png?: Blob) {
  const body: S["Icon-uploadRequest"] = { image: await base64(image), ...(png ? { png: await base64(png) } : {}) };
  return request<IconInfo>("PUT", iconPath(project), body);
}

/** app: the app's own icon (the box looks again now); letter: the initials. Removes an upload. */
export const resetIcon = (project: string, use: S["Icon-resetRequest"]["use"]) =>
  request<IconInfo>("POST", `${iconPath(project)}/reset`, { use } satisfies S["Icon-resetRequest"]);

/** The most a file may weigh. */
export const ICON_MAX_BYTES = 512 * 1024;
