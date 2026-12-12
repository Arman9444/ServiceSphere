"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Lock, Send, Sparkles, UserCheck, UserX } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Engine, Ticket, TicketMessage } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { PageHeader, Panel } from "@/components/ui/Card";
import { Button } from "@/components/ui/Button";
import { Field, FormError, Select, Textarea } from "@/components/ui/Field";
import { Avatar, Mono, Segmented } from "@/components/ui/Misc";
import { QueryState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { AdvisoryNotice, DraftNotice, EngineBadge } from "@/components/ai/AI";
import { StateBadge } from "@/components/booking/Status";
import { AdminTime, Meter } from "@/components/admin/kit";
import { cn } from "@/lib/cn";
import { CATEGORIES, DEPARTMENTS, pretty, TICKET_STATUSES, URGENCIES, UrgencyBadge } from "./shared";

export function AdminTicketDetail({ id }: { id: string }) {
  const ticket = useQuery({
    queryKey: ["admin", "ticket", id],
    queryFn: async () => (await api.get<Ticket>(`/admin/tickets/${id}`)).data,
  });
  return (
    <div>
      <Link href="/admin/tickets" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
        <ArrowLeft size={14} aria-hidden /> All tickets
      </Link>
      <QueryState query={ticket} feature="Support ticket triage" endpoint={`GET /api/v1/admin/tickets/${id}`} loading={<SkeletonRows rows={6} />}>
        {(t) => <TicketBody t={t} />}
      </QueryState>
    </div>
  );
}

function TicketBody({ t }: { t: Ticket }) {
  const [composer, setComposer] = useState("");
  const [mode, setMode] = useState<"reply" | "internal">("reply");

  return (
    <>
      <PageHeader
        eyebrow={<Mono>{t.reference}</Mono>}
        title={t.subject}
        description={
          <>
            {t.requester_name} · opened <AdminTime iso={t.created_at} />
          </>
        }
        actions={
          <>
            <UrgencyBadge urgency={t.urgency} />
            <StateBadge value={t.status} />
          </>
        }
      />
      {t.duplicate_of && (
        <div className="mb-4 rounded-xl border border-ochre/40 bg-ochre-soft/50 px-4 py-2.5 text-sm">
          Linked as a possible duplicate of{" "}
          <Link href={`/admin/tickets/${t.duplicate_of}`} className="font-medium underline underline-offset-4">
            another ticket
          </Link>
          . Check before replying twice.
        </div>
      )}
      <div className="grid gap-5 lg:grid-cols-[1.5fr_1fr]">
        <div className="space-y-5">
          <Panel title="Conversation" eyebrow={`${t.messages?.length ?? 0} messages`}>
            <Thread messages={t.messages ?? []} />
          </Panel>
          <Composer ticket={t} body={composer} setBody={setComposer} mode={mode} setMode={setMode} />
        </div>
        <div className="space-y-5">
          <Properties t={t} />
          <Triage
            t={t}
            onInsert={(text) => {
              setComposer(text);
              setMode("reply");
              document.getElementById("ticket-composer")?.focus();
            }}
          />
          {t.booking_id && (
            <Panel title="Linked booking">
              <Link href={`/admin/bookings/${t.booking_id}`} className="font-mono text-sm text-jade hover:underline">
                Open booking →
              </Link>
            </Panel>
          )}
        </div>
      </div>
    </>
  );
}

function Thread({ messages }: { messages: TicketMessage[] }) {
  if (!messages.length) return <p className="text-sm text-muted">No messages yet.</p>;
  return (
    <ol className="space-y-3">
      {messages.map((m) => {
        const staff = m.author_role === "admin";
        return (
          <li
            key={m.id}
            className={cn(
              "rounded-xl border px-4 py-3",
              m.is_internal ? "border-dashed border-ochre/70 bg-ochre-soft/40" : staff ? "border-jade/25 bg-jade-soft/40" : "border-line bg-paper",
            )}
          >
            <div className="mb-1.5 flex flex-wrap items-center gap-2 text-xs">
              <Avatar name={m.author_name || pretty(m.author_role)} size={22} />
              <span className="font-medium text-ink">{m.author_name || pretty(m.author_role)}</span>
              <span className="text-muted">{pretty(m.author_role)}</span>
              {m.is_internal && (
                <span className="inline-flex items-center gap-1 font-mono text-[10.5px] uppercase tracking-wider text-ochre-ink">
                  <Lock size={11} aria-hidden /> Internal note — not visible to the requester
                </span>
              )}
              <span className="ml-auto text-muted">
                <AdminTime iso={m.created_at} relative />
              </span>
            </div>
            <p className="whitespace-pre-wrap text-[14.5px] leading-relaxed">{m.body}</p>
          </li>
        );
      })}
    </ol>
  );
}

function Composer({
  ticket,
  body,
  setBody,
  mode,
  setMode,
}: {
  ticket: Ticket;
  body: string;
  setBody: (v: string) => void;
  mode: "reply" | "internal";
  setMode: (v: "reply" | "internal") => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const [error, setError] = useState<string | null>(null);
  const send = useMutation({
    mutationFn: () => api.post(`/admin/tickets/${ticket.id}/messages`, { body: body.trim(), internal: mode === "internal" }),
    onSuccess: () => {
      toast.success(mode === "internal" ? "Internal note added" : "Reply sent", ticket.reference);
      setBody("");
      qc.invalidateQueries({ queryKey: ["admin", "ticket", ticket.id] });
      qc.invalidateQueries({ queryKey: ["admin", "tickets"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  return (
    <form
      className={cn("rounded-[var(--radius-card)] border bg-paper-3 p-4", mode === "internal" ? "border-dashed border-ochre/70" : "border-line")}
      onSubmit={(e) => {
        e.preventDefault();
        setError(null);
        if (body.trim()) send.mutate();
      }}
    >
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <Segmented
          size="sm"
          label="Message type"
          value={mode}
          onChange={setMode}
          options={[
            { value: "reply", label: "Reply to requester" },
            { value: "internal", label: "Internal note" },
          ]}
        />
        <span className="text-xs text-muted">{mode === "internal" ? "Only admins see internal notes." : `Sent to ${ticket.requester_name}.`}</span>
      </div>
      <label htmlFor="ticket-composer" className="sr-only">
        {mode === "internal" ? "Internal note" : "Reply"}
      </label>
      <Textarea id="ticket-composer" rows={5} value={body} onChange={(e) => setBody(e.target.value)} maxLength={5000} placeholder={mode === "internal" ? "Context for other admins…" : "Write your reply…"} />
      <FormError message={error} />
      <div className="mt-3 flex justify-end">
        <Button type="submit" variant={mode === "internal" ? "ink" : "primary"} icon={mode === "internal" ? <Lock size={14} /> : <Send size={14} />} loading={send.isPending} disabled={!body.trim()}>
          {mode === "internal" ? "Add note" : "Send reply"}
        </Button>
      </div>
    </form>
  );
}

function Properties({ t }: { t: Ticket }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { user } = useSession();
  const [status, setStatus] = useState<string>(t.status);
  const [urgency, setUrgency] = useState<string>(t.urgency);
  const [category, setCategory] = useState<string>(t.category);
  const [department, setDepartment] = useState<string>(t.department);
  const [error, setError] = useState<string | null>(null);

  const patch = useMutation({
    mutationFn: (body: Record<string, unknown>) => api.patch(`/admin/tickets/${t.id}`, body),
    onSuccess: (_r, body) => {
      toast.success(body.unassign ? "Ticket unassigned" : body.assignee_id ? "Ticket assigned to you" : "Ticket updated", t.reference);
      qc.invalidateQueries({ queryKey: ["admin", "ticket", t.id] });
      qc.invalidateQueries({ queryKey: ["admin", "tickets"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  const changes: Record<string, unknown> = {};
  if (status !== t.status) changes.status = status;
  if (urgency !== t.urgency) changes.urgency = urgency;
  if (category !== t.category) changes.category = category;
  if (department !== t.department) changes.department = department;
  const dirty = Object.keys(changes).length > 0;
  const mine = user && t.assignee_id === user.id;

  return (
    <Panel title="Properties" eyebrow="Triage can be overridden">
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault();
          setError(null);
          if (dirty) patch.mutate(changes);
        }}
      >
        <div className="grid grid-cols-2 gap-3">
          <Field label="Status">
            {(p) => (
              <Select {...p} value={status} onChange={(e) => setStatus(e.target.value)} className="h-10 text-sm">
                {TICKET_STATUSES.map((s) => (
                  <option key={s} value={s}>
                    {pretty(s)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label="Urgency">
            {(p) => (
              <Select {...p} value={urgency} onChange={(e) => setUrgency(e.target.value)} className="h-10 text-sm">
                {URGENCIES.map((s) => (
                  <option key={s} value={s}>
                    {pretty(s)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label="Category">
            {(p) => (
              <Select {...p} value={category} onChange={(e) => setCategory(e.target.value)} className="h-10 text-sm">
                {[...new Set([t.category, ...CATEGORIES])].map((s) => (
                  <option key={s} value={s}>
                    {pretty(s)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label="Department">
            {(p) => (
              <Select {...p} value={department} onChange={(e) => setDepartment(e.target.value)} className="h-10 text-sm">
                {[...new Set([t.department, ...DEPARTMENTS])].map((s) => (
                  <option key={s} value={s}>
                    {pretty(s)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </div>
        <FormError message={error} />
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
          <span className="flex flex-wrap gap-1">
            <Button size="sm" variant="ghost" icon={<UserCheck size={14} />} disabled={patch.isPending || !user || Boolean(mine)} onClick={() => patch.mutate({ assignee_id: user?.id })}>
              {mine ? "Assigned to you" : t.assignee_id ? "Take over" : "Assign to me"}
            </Button>
            {t.assignee_id && (
              <Button size="sm" variant="ghost" icon={<UserX size={14} />} disabled={patch.isPending} onClick={() => patch.mutate({ unassign: true })}>
                Unassign
              </Button>
            )}
          </span>
          <Button size="sm" type="submit" loading={patch.isPending} disabled={!dirty}>
            Save changes
          </Button>
        </div>
        <p className="text-xs text-muted">{t.assignee_id ? (mine ? "Assigned to you." : "Assigned to another admin.") : "Unassigned."}</p>
      </form>
    </Panel>
  );
}

function Triage({ t, onInsert }: { t: Ticket; onInsert: (text: string) => void }) {
  const toast = useToast();
  const ai = t.ai;
  const engine: Engine | null = (ai?.engine ?? t.ai_engine ?? null) as Engine | null;
  const [draft, setDraft] = useState<{ text: string; engine: Engine } | null>(ai?.suggested_reply ? { text: ai.suggested_reply, engine: ai.engine } : null);

  const suggest = useMutation({
    mutationFn: async () => (await api.post<{ engine: Engine; reply: string }>(`/admin/tickets/${t.id}/suggest-reply`)).data,
    onSuccess: (r) => setDraft({ text: r.reply, engine: r.engine }),
    onError: (e) => toast.error("No suggestion", errorMessage(e)),
  });

  const summary = ai?.summary || t.ai_summary;
  const duplicates = ai?.duplicates ?? [];
  const signals = ai?.signals ?? [];

  return (
    <Panel title="AI triage" eyebrow="Suggestions for the agent" actions={<EngineBadge engine={engine} />}>
      <AdvisoryNotice className="mb-4">Triage and summaries help you read faster. Check the thread before acting.</AdvisoryNotice>
      {summary ? <p className="text-sm leading-relaxed">{summary}</p> : <p className="text-sm text-muted">No summary for this ticket.</p>}
      {signals.length > 0 && (
        <div className="mt-3">
          <p className="eyebrow mb-1.5">Signals behind the triage</p>
          <ul className="flex flex-wrap gap-1.5">
            {signals.map((sig, i) => (
              <li key={i} className="rounded-full border border-line bg-paper-2/60 px-2 py-0.5 text-xs">
                {typeof sig === "string" ? sig : JSON.stringify(sig)}
              </li>
            ))}
          </ul>
        </div>
      )}

      <div className="mt-4">
        <p className="eyebrow mb-2">Possible duplicates</p>
        {duplicates.length ? (
          <ul className="space-y-2">
            {duplicates.map((d) => (
              <li key={d.id} className="flex items-center justify-between gap-3 text-sm">
                <Link href={`/admin/tickets/${d.id}`} className="min-w-0 hover:text-jade hover:underline">
                  <span className="font-mono text-xs text-muted">{d.reference}</span> <span className="truncate">{d.subject}</span>
                </Link>
                <Meter value={d.similarity} tone="ochre" label={`Similarity to ${d.reference}`} />
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-muted">None found.</p>
        )}
      </div>

      <div className="mt-5 border-t border-line pt-4">
        <div className="mb-2 flex items-center justify-between gap-2">
          <p className="eyebrow">Suggested reply</p>
          <Button size="sm" variant="soft" icon={<Sparkles size={14} />} loading={suggest.isPending} onClick={() => suggest.mutate()}>
            {draft ? "Suggest again" : "Suggest a reply"}
          </Button>
        </div>
        {draft ? (
          <div className="space-y-3">
            <div className="flex items-center gap-2">
              <EngineBadge engine={draft.engine} />
            </div>
            <DraftNotice>Edit freely. Nothing is sent until you insert it into the reply box and press “Send reply”.</DraftNotice>
            <label htmlFor="ai-draft" className="sr-only">
              Suggested reply draft
            </label>
            <Textarea id="ai-draft" rows={6} value={draft.text} onChange={(e) => setDraft({ ...draft, text: e.target.value })} className="border-dashed border-tangerine/50" />
            <div className="flex flex-wrap justify-end gap-2">
              <Button size="sm" variant="ghost" onClick={() => setDraft(null)}>
                Discard
              </Button>
              <Button size="sm" variant="outline" onClick={() => onInsert(draft.text)}>
                Insert into reply
              </Button>
            </div>
          </div>
        ) : (
          <p className="text-sm text-muted">Ask for a draft based on the thread and the knowledge base.</p>
        )}
      </div>
    </Panel>
  );
}
