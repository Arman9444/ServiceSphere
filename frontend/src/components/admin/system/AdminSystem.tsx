"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Megaphone, Pencil, RotateCcw, Trash2 } from "lucide-react";
import { useState } from "react";
import { Controller, useForm } from "react-hook-form";
import { z } from "@/lib/zod";
import { api } from "@/lib/api/client";
import { applyApiErrors, errorMessage } from "@/lib/api/forms";
import { formatNumber } from "@/lib/format";
import { DefinitionList, PageHeader, Panel, SectionLabel, Stat } from "@/components/ui/Card";
import { Badge } from "@/components/ui/Badge";
import { Button, IconButton } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Input, Select, Switch, Textarea } from "@/components/ui/Field";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { QueryState, Skeleton, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, ConfirmDialog, FilterBar, FilterSelect, humanSeconds, JsonBlock, KeyValue, label, SearchBox, TzNote, useDebounced } from "@/components/admin/kit";
import { cn } from "@/lib/cn";

/* ---------- local response shapes (DB: jobs.id and audit_logs.id are bigint) ---------- */

type SystemStatus = {
  database?: Record<string, unknown>;
  queue?: Record<string, number>;
  outbox_lag_seconds?: number | null;
  redis?: unknown;
  ai?: { provider?: string; model?: string; embeddings?: string; pgvector?: boolean } | null;
  version?: string;
  uptime_seconds?: number;
  [k: string]: unknown;
};

type JobRow = {
  id: string | number;
  kind: string;
  status: string;
  attempts: number;
  max_attempts: number;
  last_error?: string | null;
  run_at?: string | null;
  created_at: string;
  updated_at?: string | null;
  completed_at?: string | null;
};

type AuditRow = {
  id: string | number;
  actor_id: string | null;
  actor_name?: string | null;
  actor_role?: string;
  action: string;
  entity_type: string;
  entity_id: string;
  metadata?: Record<string, unknown> | null;
  ip?: string;
  request_id?: string;
  created_at: string;
};

type AnnouncementRow = {
  id: string;
  title: string;
  body: string;
  audience: "all" | "customer" | "provider";
  is_active: boolean;
  starts_at?: string | null;
  ends_at?: string | null;
  created_at?: string;
  updated_at?: string;
};

const PAGE_SIZE = 25;

export function AdminSystem() {
  return (
    <div className="space-y-8">
      <PageHeader
        eyebrow="Admin · Operations"
        title="System"
        description="Health of the API and its dependencies, the background job queue, every audited admin action, and site-wide announcements."
        actions={<TzNote />}
      />
      <section>
        <SectionLabel n={1} className="mb-3">
          Health
        </SectionLabel>
        <Health />
      </section>
      <section>
        <SectionLabel n={2} className="mb-3">
          Background jobs
        </SectionLabel>
        <Jobs />
      </section>
      <section>
        <SectionLabel n={3} className="mb-3">
          Announcements
        </SectionLabel>
        <Announcements />
      </section>
      <section>
        <SectionLabel n={4} className="mb-3">
          Audit log
        </SectionLabel>
        <AuditLog />
      </section>
    </div>
  );
}

/* ---------------------------------- Health --------------------------------- */

function Health() {
  const q = useQuery({
    queryKey: ["admin", "system"],
    queryFn: async () => (await api.get<SystemStatus>("/admin/system")).data,
    refetchInterval: 30_000,
  });
  return (
    <QueryState query={q} feature="System health" endpoint="GET /api/v1/admin/system" loading={<Skeleton className="h-48 w-full" />}>
      {(s) => {
        const queue = s.queue ?? {};
        const lag = s.outbox_lag_seconds ?? null;
        const redis = s.redis;
        const redisOk = redis === true || redis === "ok" || redis === "up" || (typeof redis === "object" && redis !== null && (redis as Record<string, unknown>).ok === true);
        const redisOff = redis === false || redis === "disabled" || redis === "none" || redis === null || redis === undefined;
        const redisDown = redis === "unavailable" || redis === "down";
        return (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
              <Stat label="Version" value={<span className="font-mono text-xl">{s.version ?? "—"}</span>} />
              <Stat label="Uptime" value={humanSeconds(s.uptime_seconds)} />
              <Stat
                label="Outbox lag"
                value={lag === null ? "—" : humanSeconds(lag)}
                tone={lag !== null && lag > 60 ? "brick" : "default"}
                hint="Oldest unpublished domain event"
              />
              {Object.entries(queue).map(([k, v]) => (
                <Stat key={k} label={`Jobs ${label(k)}`} value={formatNumber(v)} tone={k === "dead" && v > 0 ? "brick" : k === "failing" && v > 0 ? "ochre" : "default"} hint={k === "failing" ? "Queued again after an error" : undefined} />
              ))}
            </div>
            <div className="grid gap-4 lg:grid-cols-3">
              <Panel title="Database pool" eyebrow="PostgreSQL">
                {s.database && Object.keys(s.database).length ? <KeyValue value={s.database} /> : <p className="text-sm text-muted">No pool statistics reported.</p>}
              </Panel>
              <Panel title="Cache & rate limits" eyebrow="Redis">
                <div className="flex items-center gap-2">
                  <Badge tone={redisOk ? "jade" : redisOff ? "neutral" : redisDown ? "brick" : "ochre"}>{redisOk ? "Connected" : redisOff ? "Not configured" : redisDown ? "Unavailable" : "Check"}</Badge>
                  {redisOff && <span className="text-xs text-muted">Rate limits fall back to in-process memory.</span>}
                </div>
                {typeof redis === "object" && redis !== null && (
                  <div className="mt-3">
                    <KeyValue value={redis} />
                  </div>
                )}
                {typeof redis === "string" && !redisOk && !redisOff && !redisDown && <p className="mt-2 font-mono text-xs text-muted">{redis}</p>}
              </Panel>
              <Panel title="AI runtime" eyebrow="Models in use">
                {s.ai ? (
                  <div className="space-y-2">
                    <Badge tone={!s.ai.provider || s.ai.provider === "none" ? "neutral" : "tangerine"}>
                      {!s.ai.provider || s.ai.provider === "none" ? "No language model — smart rules only" : `LLM: ${s.ai.provider}${s.ai.model ? ` · ${s.ai.model}` : ""}`}
                    </Badge>
                    <KeyValue value={{ embeddings: s.ai.embeddings || "—", pgvector: s.ai.pgvector ? "enabled" : "not enabled" }} />
                  </div>
                ) : (
                  <p className="text-sm text-muted">The server did not report its AI runtime.</p>
                )}
              </Panel>
            </div>
          </div>
        );
      }}
    </QueryState>
  );
}

/* ----------------------------------- Jobs ---------------------------------- */

/**
 * jobs.status in the database is queued | running | done | dead. The list endpoint
 * also accepts "failed" (queued again after an error); dead and failed jobs are retryable.
 */
const JOB_TABS = [
  { value: "dead", label: "Dead" },
  { value: "failed", label: "Failing" },
  { value: "queued", label: "Queued" },
  { value: "running", label: "Running" },
  { value: "done", label: "Done" },
] as const;
type JobTab = (typeof JOB_TABS)[number]["value"];

function Jobs() {
  const qc = useQueryClient();
  const toast = useToast();
  const [status, setStatus] = useState<JobTab>("dead");
  const [page, setPage] = useState(1);
  const [retrying, setRetrying] = useState<JobRow | null>(null);
  const [errorOpen, setErrorOpen] = useState<JobRow | null>(null);

  const q = useQuery({
    queryKey: ["admin", "jobs", status, page],
    queryFn: () => api.get<JobRow[]>("/admin/jobs", { status, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });
  const retry = useMutation({
    mutationFn: (j: JobRow) => api.post(`/admin/jobs/${j.id}/retry`),
    onSuccess: () => {
      toast.success("Job re-queued");
      setRetrying(null);
      qc.invalidateQueries({ queryKey: ["admin", "jobs"] });
      qc.invalidateQueries({ queryKey: ["admin", "system"] });
    },
  });

  return (
    <Panel title="Queue" eyebrow="Postgres-backed worker queue with retries and back-off" bodyClassName="space-y-3">
      <Tabs
        label="Job status"
        value={status}
        onChange={(v) => {
          setStatus(v);
          setPage(1);
        }}
        tabs={JOB_TABS.map((t) => ({ value: t.value, label: t.label }))}
      />
      <QueryState query={q} feature="The job queue viewer" endpoint="GET /api/v1/admin/jobs" loading={<SkeletonRows rows={4} />}>
        {(res) => (
          <>
            <DataTable
              caption={`${status} jobs`}
              rows={res.data ?? []}
              rowKey={(j) => String(j.id)}
              maxHeight={480}
              empty={<p className="p-5 text-sm text-muted">{status === "dead" ? "No dead jobs — nothing has exhausted its retries." : status === "failed" ? "No failing jobs — nothing is waiting to retry after an error." : `No ${status} jobs.`}</p>}
              columns={[
                { key: "id", header: "ID", mono: true, cell: (j) => <span className="text-xs">{String(j.id)}</span> },
                { key: "kind", header: "Kind", cell: (j) => <span className="font-mono text-xs">{j.kind}</span> },
                {
                  key: "attempts",
                  header: "Attempts",
                  mono: true,
                  cell: (j) => (
                    <span className={cn("text-xs", j.attempts >= j.max_attempts && "text-brick")}>
                      {j.attempts}/{j.max_attempts}
                    </span>
                  ),
                },
                {
                  key: "err",
                  header: "Last error",
                  cell: (j) =>
                    j.last_error ? (
                      <button type="button" className="line-clamp-2 max-w-[340px] text-left font-mono text-[11px] text-brick underline-offset-2 hover:underline" onClick={() => setErrorOpen(j)}>
                        {j.last_error}
                      </button>
                    ) : (
                      <span className="text-xs text-muted">—</span>
                    ),
                },
                { key: "run", header: status === "done" ? "Completed" : "Run at", hideOnMobile: true, cell: (j) => <AdminTime iso={status === "done" ? (j.completed_at ?? j.updated_at) : (j.run_at ?? j.created_at)} relative /> },
                {
                  key: "act",
                  header: <span className="sr-only">Actions</span>,
                  align: "right",
                  cell: (j) =>
                    j.status === "dead" || status === "dead" || status === "failed" ? (
                      <Button size="sm" variant="outline" icon={<RotateCcw size={13} />} onClick={() => setRetrying(j)}>
                        Retry
                      </Button>
                    ) : null,
                },
              ]}
            />
            <Pagination page={page} pageSize={PAGE_SIZE} total={res.meta?.total ?? (res.data ?? []).length} onPage={setPage} />
          </>
        )}
      </QueryState>

      <ConfirmDialog
        open={retrying !== null}
        onClose={() => {
          setRetrying(null);
          retry.reset();
        }}
        title="Retry this job?"
        description={retrying ? `Job ${retrying.id} (${retrying.kind}) goes back to the queue with a fresh attempt counter. Make sure the cause of “${retrying.last_error ?? "the failure"}” is fixed first.` : undefined}
        confirmLabel="Re-queue job"
        noteLabel={null}
        pending={retry.isPending}
        error={retry.error ? errorMessage(retry.error) : null}
        onConfirm={() => retrying && retry.mutate(retrying)}
      />
      <Dialog open={errorOpen !== null} onClose={() => setErrorOpen(null)} title={`Job ${errorOpen?.id ?? ""} · ${errorOpen?.kind ?? ""}`} size="lg">
        {errorOpen && <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-xl bg-ink p-4 font-mono text-xs text-paper">{errorOpen.last_error}</pre>}
      </Dialog>
    </Panel>
  );
}

/* -------------------------------- Audit log -------------------------------- */

const ENTITY_TYPES = ["", "user", "provider", "service", "category", "booking", "payment", "refund", "review", "dispute", "ticket", "fraud_flag", "knowledge_document", "announcement", "ai_settings", "job"];

function AuditLog() {
  const [action, setAction] = useState("");
  const [entityType, setEntityType] = useState("");
  const [actor, setActor] = useState("");
  const [page, setPage] = useState(1);
  const [open, setOpen] = useState<AuditRow | null>(null);
  const dAction = useDebounced(action.trim());
  const dActor = useDebounced(actor.trim());
  const actorValid = dActor === "" || /^[0-9a-f-]{36}$/i.test(dActor);

  const q = useQuery({
    queryKey: ["admin", "audit-logs", dAction, entityType, dActor, page],
    queryFn: () =>
      api.get<AuditRow[]>("/admin/audit-logs", {
        action: dAction || undefined,
        entity_type: entityType || undefined,
        actor_id: dActor && actorValid ? dActor : undefined,
        page,
        page_size: PAGE_SIZE,
      }),
    placeholderData: keepPreviousData,
  });

  return (
    <Panel title="Who did what" eyebrow="Append-only record of admin and system actions" bodyClassName="space-y-3">
      <FilterBar>
        <SearchBox
          label="Action prefix"
          placeholder="Action starts with… e.g. refund. or user.status"
          value={action}
          onChange={(v) => {
            setAction(v);
            setPage(1);
          }}
        />
        <FilterSelect
          label="Entity type"
          value={entityType}
          onChange={(v) => {
            setEntityType(v);
            setPage(1);
          }}
          options={ENTITY_TYPES.map((t) => ({ value: t, label: t ? label(t) : "All entities" }))}
        />
        <div className="min-w-[220px] flex-1">
          <label htmlFor="audit-actor" className="sr-only">
            Actor user ID
          </label>
          <Input
            id="audit-actor"
            value={actor}
            onChange={(e) => {
              setActor(e.target.value);
              setPage(1);
            }}
            placeholder="Actor user ID (UUID)"
            className={cn("h-10 font-mono text-xs", !actorValid && "border-brick")}
            aria-invalid={!actorValid}
          />
        </div>
      </FilterBar>
      {!actorValid && <p className="text-xs text-brick">Actor filter needs a full user UUID — ignored until it is one.</p>}
      <QueryState query={q} feature="The audit log" endpoint="GET /api/v1/admin/audit-logs" loading={<SkeletonRows rows={6} />}>
        {(res) => (
          <>
            <DataTable
              caption="Audit log entries"
              rows={res.data ?? []}
              rowKey={(r) => String(r.id)}
              onRowClick={setOpen}
              rowLabel={(r) => `View ${r.action} on ${r.entity_type} ${r.entity_id}`}
              maxHeight={560}
              empty={<p className="p-5 text-sm text-muted">No entries match these filters.</p>}
              columns={[
                { key: "when", header: "When", cell: (r) => <AdminTime iso={r.created_at} /> },
                {
                  key: "actor",
                  header: "Actor",
                  cell: (r) => (
                    <span className="flex flex-col">
                      <span className="text-sm">{r.actor_name ?? (r.actor_id ? "Unknown user" : "System")}</span>
                      {r.actor_role && <span className="text-[11px] uppercase tracking-wide text-muted">{r.actor_role}</span>}
                    </span>
                  ),
                },
                { key: "action", header: "Action", cell: (r) => <span className="font-mono text-xs">{r.action}</span> },
                {
                  key: "entity",
                  header: "Entity",
                  cell: (r) => (
                    <span className="flex flex-col">
                      <span className="text-xs">{label(r.entity_type)}</span>
                      <span className="max-w-[180px] truncate font-mono text-[11px] text-muted">{r.entity_id}</span>
                    </span>
                  ),
                },
                { key: "ip", header: "IP", hideOnMobile: true, mono: true, cell: (r) => <span className="text-xs text-muted">{r.ip || "—"}</span> },
              ]}
            />
            <Pagination page={page} pageSize={PAGE_SIZE} total={res.meta?.total ?? (res.data ?? []).length} onPage={setPage} />
          </>
        )}
      </QueryState>
      <Dialog open={open !== null} onClose={() => setOpen(null)} title={open?.action ?? ""} description={open ? `${label(open.entity_type)} · ${open.entity_id}` : undefined} size="lg">
        {open && (
          <div className="space-y-4">
            <DefinitionList
              items={[
                { label: "When", value: <AdminTime iso={open.created_at} /> },
                { label: "Actor", value: `${open.actor_name ?? (open.actor_id ? "Unknown user" : "System")}${open.actor_role ? ` (${open.actor_role})` : ""}` },
                { label: "Actor ID", value: <span className="font-mono text-xs">{open.actor_id ?? "—"}</span> },
                { label: "IP", value: <span className="font-mono text-xs">{open.ip || "—"}</span> },
                { label: "Request ID", value: <span className="font-mono text-xs">{open.request_id || "—"}</span> },
              ]}
            />
            <div>
              <p className="eyebrow mb-2">Metadata</p>
              {open.metadata && Object.keys(open.metadata).length ? <JsonBlock value={open.metadata} /> : <p className="text-sm text-muted">No metadata recorded.</p>}
            </div>
          </div>
        )}
      </Dialog>
    </Panel>
  );
}

/* ------------------------------- Announcements ------------------------------ */

const AUDIENCES = [
  { value: "all", label: "Everyone" },
  { value: "customer", label: "Customers" },
  { value: "provider", label: "Providers" },
] as const;

/** Bangladesh has no DST, so Asia/Dhaka is always UTC+06:00. */
const DHAKA_OFFSET_MS = 6 * 60 * 60 * 1000;
function isoToDhakaInput(iso: string | null | undefined): string {
  if (!iso) return "";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "";
  return new Date(t + DHAKA_OFFSET_MS).toISOString().slice(0, 16);
}
function dhakaInputToIso(v: string): string | null {
  return v ? `${v}:00+06:00` : null;
}

function announcementState(a: AnnouncementRow): { text: string; tone: "jade" | "ochre" | "neutral" } {
  if (!a.is_active) return { text: "Off", tone: "neutral" };
  const now = Date.now();
  if (a.starts_at && new Date(a.starts_at).getTime() > now) return { text: "Scheduled", tone: "ochre" };
  if (a.ends_at && new Date(a.ends_at).getTime() < now) return { text: "Ended", tone: "neutral" };
  return { text: "Live", tone: "jade" };
}

function Announcements() {
  const qc = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState<AnnouncementRow | "new" | null>(null);
  const [deleting, setDeleting] = useState<AnnouncementRow | null>(null);

  const q = useQuery({
    queryKey: ["admin", "announcements"],
    queryFn: () => api.get<AnnouncementRow[]>("/admin/announcements"),
  });
  const toggle = useMutation({
    mutationFn: (a: AnnouncementRow) => api.patch(`/admin/announcements/${a.id}`, { is_active: !a.is_active }),
    onSuccess: (_r, a) => {
      toast.success(a.is_active ? "Announcement switched off" : "Announcement switched on");
      qc.invalidateQueries({ queryKey: ["admin", "announcements"] });
      qc.invalidateQueries({ queryKey: ["announcements"] });
    },
    onError: (e) => toast.error("Could not update", errorMessage(e)),
  });
  const remove = useMutation({
    mutationFn: (a: AnnouncementRow) => api.del(`/admin/announcements/${a.id}`),
    onSuccess: () => {
      toast.success("Announcement deleted");
      setDeleting(null);
      qc.invalidateQueries({ queryKey: ["admin", "announcements"] });
      qc.invalidateQueries({ queryKey: ["announcements"] });
    },
  });

  return (
    <Panel
      title="Site-wide banners"
      eyebrow="Shown to the chosen audience between start and end"
      actions={
        <Button size="sm" icon={<Megaphone size={14} />} onClick={() => setEditing("new")} disabled={q.isError}>
          New announcement
        </Button>
      }
    >
      <QueryState query={q} feature="Announcements" endpoint="GET /api/v1/admin/announcements" loading={<SkeletonRows rows={3} />}>
        {(res) =>
          (res.data ?? []).length === 0 ? (
            <p className="text-sm text-muted">No announcements. Create one for maintenance windows, holidays or policy changes.</p>
          ) : (
            <ul className="divide-y divide-line">
              {(res.data ?? []).map((a) => {
                const st = announcementState(a);
                return (
                  <li key={a.id} className="flex flex-col gap-3 py-3 first:pt-0 last:pb-0 sm:flex-row sm:items-start">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium">{a.title}</span>
                        <Badge tone={st.tone}>{st.text}</Badge>
                        <Badge tone="outline">{AUDIENCES.find((x) => x.value === a.audience)?.label ?? a.audience}</Badge>
                      </div>
                      <p className="mt-1 line-clamp-2 text-sm text-muted">{a.body}</p>
                      <p className="mt-1 text-xs text-muted">
                        {a.starts_at ? <AdminTime iso={a.starts_at} /> : "Now"} → {a.ends_at ? <AdminTime iso={a.ends_at} /> : "no end"}
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <Switch checked={a.is_active} onChange={() => toggle.mutate(a)} label={a.is_active ? "Active" : "Inactive"} />
                      <IconButton label={`Edit ${a.title}`} onClick={() => setEditing(a)}>
                        <Pencil size={14} />
                      </IconButton>
                      <IconButton label={`Delete ${a.title}`} onClick={() => setDeleting(a)}>
                        <Trash2 size={14} />
                      </IconButton>
                    </div>
                  </li>
                );
              })}
            </ul>
          )
        }
      </QueryState>

      <Dialog open={editing !== null} onClose={() => setEditing(null)} title={editing === "new" ? "New announcement" : "Edit announcement"} size="lg">
        {editing !== null && <AnnouncementForm key={editing === "new" ? "new" : editing.id} initial={editing === "new" ? null : editing} onDone={() => setEditing(null)} />}
      </Dialog>
      <ConfirmDialog
        open={deleting !== null}
        onClose={() => {
          setDeleting(null);
          remove.reset();
        }}
        title="Delete announcement?"
        description={deleting ? `“${deleting.title}” disappears for everyone immediately. Switch it off instead if you may need it again.` : undefined}
        confirmLabel="Delete"
        variant="danger"
        noteLabel={null}
        pending={remove.isPending}
        error={remove.error ? errorMessage(remove.error) : null}
        onConfirm={() => deleting && remove.mutate(deleting)}
      />
    </Panel>
  );
}

const annSchema = z
  .object({
    title: z.string().trim().min(3, "At least 3 characters").max(160, "At most 160 characters"),
    body: z.string().trim().min(1, "Required").max(4000, "At most 4000 characters"),
    audience: z.enum(["all", "customer", "provider"]),
    is_active: z.boolean(),
    starts_at: z.string(),
    ends_at: z.string(),
  })
  .refine((v) => !v.starts_at || !v.ends_at || v.ends_at > v.starts_at, { path: ["ends_at"], message: "Must be after the start" });
type AnnValues = z.infer<typeof annSchema>;
const ANN_FIELDS = ["title", "body", "audience", "is_active", "starts_at", "ends_at"] as const;

function AnnouncementForm({ initial, onDone }: { initial: AnnouncementRow | null; onDone: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [formError, setFormError] = useState<string | null>(null);
  const {
    register,
    control,
    handleSubmit,
    setError,
    formState: { errors },
  } = useForm<AnnValues>({
    resolver: zodResolver(annSchema),
    defaultValues: {
      title: initial?.title ?? "",
      body: initial?.body ?? "",
      audience: initial?.audience ?? "all",
      is_active: initial?.is_active ?? true,
      starts_at: isoToDhakaInput(initial?.starts_at),
      ends_at: isoToDhakaInput(initial?.ends_at),
    },
  });

  const save = useMutation({
    mutationFn: (v: AnnValues) => {
      const body = {
        title: v.title,
        body: v.body,
        audience: v.audience,
        is_active: v.is_active,
        starts_at: dhakaInputToIso(v.starts_at) ?? undefined,
        ends_at: dhakaInputToIso(v.ends_at),
      };
      return initial ? api.patch(`/admin/announcements/${initial.id}`, body) : api.post("/admin/announcements", body);
    },
    onSuccess: () => {
      toast.success(initial ? "Announcement updated" : "Announcement created");
      qc.invalidateQueries({ queryKey: ["admin", "announcements"] });
      qc.invalidateQueries({ queryKey: ["announcements"] });
      onDone();
    },
    onError: (e) => setFormError(applyApiErrors(e, setError, ANN_FIELDS)),
  });

  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={handleSubmit((v) => {
        setFormError(null);
        save.mutate(v);
      })}
    >
      <Field label="Title" required error={errors.title?.message}>
        {(p) => <Input {...p} {...register("title")} placeholder="Scheduled maintenance on Friday night" />}
      </Field>
      <Field label="Message" required error={errors.body?.message}>
        {(p) => <Textarea {...p} {...register("body")} rows={4} />}
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Audience" error={errors.audience?.message}>
          {(p) => (
            <Select {...p} {...register("audience")}>
              {AUDIENCES.map((a) => (
                <option key={a.value} value={a.value}>
                  {a.label}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <div className="flex items-end pb-2">
          <Controller control={control} name="is_active" render={({ field }) => <Switch checked={field.value} onChange={field.onChange} label="Active" />} />
        </div>
        <Field label="Starts (Asia/Dhaka, UTC+6)" hint="Empty = immediately." error={errors.starts_at?.message}>
          {(p) => <Input {...p} type="datetime-local" {...register("starts_at")} className="font-mono" />}
        </Field>
        <Field label="Ends (Asia/Dhaka, UTC+6)" hint="Empty = until switched off." error={errors.ends_at?.message}>
          {(p) => <Input {...p} type="datetime-local" {...register("ends_at")} className="font-mono" />}
        </Field>
      </div>
      <FormError message={formError} />
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" loading={save.isPending}>
          {initial ? "Save" : "Publish announcement"}
        </Button>
      </div>
    </form>
  );
}
