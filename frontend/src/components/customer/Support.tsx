"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, ArrowUpRight, Copy, LifeBuoy, Plus, Send, Sparkles } from "lucide-react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { z } from "@/lib/zod";
import { api, isApiError, isNotImplemented } from "@/lib/api/client";
import { applyApiErrors } from "@/lib/api/forms";
import type { Booking, Ticket, TicketStatus } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { formatDateTime, formatRelative } from "@/lib/format";
import { EngineBadge } from "@/components/ai/AI";
import { StateBadge } from "@/components/booking/Status";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { PageHeader, Panel } from "@/components/ui/Card";
import { Field, FormError, Input, Select, Textarea } from "@/components/ui/Field";
import { Avatar, Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, ErrorState, FeatureUnavailable, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { cn } from "@/lib/cn";

const PAGE_SIZE = 15;
type StatusTab = "all" | TicketStatus;

const URGENCY_TONE: Record<string, "neutral" | "ochre" | "tangerine" | "brick"> = {
  low: "neutral",
  medium: "ochre",
  high: "tangerine",
  critical: "brick",
};

function UrgencyBadge({ urgency }: { urgency: string }) {
  return (
    <Badge tone={URGENCY_TONE[urgency] ?? "neutral"} mono>
      {urgency}
    </Badge>
  );
}

const ticketSchema = z.object({
  subject: z.string().trim().min(3, "At least 3 characters").max(200, "At most 200 characters"),
  body: z.string().trim().min(10, "Describe the issue in at least 10 characters").max(5000),
  booking_id: z.string(),
});
type TicketValues = z.infer<typeof ticketSchema>;

function NewTicketForm({ defaultBooking, onCancel }: { defaultBooking?: string; onCancel: () => void }) {
  const router = useRouter();
  const qc = useQueryClient();
  const toast = useToast();
  const [formError, setFormError] = useState<string | null>(null);
  const bookings = useQuery({
    queryKey: ["bookings", "support-picker"],
    queryFn: async () => (await api.get<Booking[]>("/bookings", { page_size: 20 })).data ?? [],
  });
  const form = useForm<TicketValues>({
    resolver: zodResolver(ticketSchema),
    defaultValues: { subject: "", body: "", booking_id: defaultBooking ?? "" },
  });
  const { errors } = form.formState;
  const m = useMutation({
    mutationFn: async (v: TicketValues) =>
      (await api.post<Ticket>("/support/tickets", { subject: v.subject, body: v.body, booking_id: v.booking_id || undefined })).data,
    onSuccess: (t) => {
      qc.invalidateQueries({ queryKey: ["support"] });
      toast.success("Ticket created", t.reference);
      router.push(`/support/${t.id}?created=1`);
    },
    onError: (e) => {
      if (isNotImplemented(e)) setFormError("Support tickets are not available on this server yet.");
      else setFormError(applyApiErrors(e, form.setError, ["subject", "body", "booking_id"]));
    },
  });

  return (
    <Panel eyebrow="New ticket" title="How can we help?" className="mb-6">
      <form
        noValidate
        className="space-y-4"
        onSubmit={form.handleSubmit((v) => {
          setFormError(null);
          m.mutate(v);
        })}
      >
        <Field label="Subject" required error={errors.subject?.message}>
          {(p) => <Input {...p} placeholder="e.g. Technician arrived late and left early" {...form.register("subject")} />}
        </Field>
        <Field label="Related booking" hint="Optional — helps us route your ticket." error={errors.booking_id?.message}>
          {(p) => (
            <Select {...p} {...form.register("booking_id")} disabled={bookings.isPending}>
              <option value="">No specific booking</option>
              {(bookings.data ?? []).map((b) => (
                <option key={b.id} value={b.id}>
                  {b.reference} · {b.service_title} · {formatDateTime(b.starts_at, b.timezone)}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label="What happened?" required hint="Our triage assistant reads this to route your ticket; a person replies." error={errors.body?.message}>
          {(p) => <Textarea {...p} rows={6} {...form.register("body")} />}
        </Field>
        <FormError message={formError} />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" icon={<Send size={15} />} loading={m.isPending}>
            Submit ticket
          </Button>
          <Button variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        </div>
      </form>
    </Panel>
  );
}

export function SupportList() {
  const params = useSearchParams();
  const bookingParam = params.get("booking") ?? undefined;
  const [tab, setTab] = useState<StatusTab>("all");
  const [page, setPage] = useState(1);
  const [creating, setCreating] = useState(Boolean(bookingParam));

  const q = useQuery({
    queryKey: ["support", "tickets", tab, page],
    queryFn: () => api.get<Ticket[]>("/support/tickets", { status: tab === "all" ? undefined : tab, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });
  const unavailable = q.isError && isNotImplemented(q.error);
  const items = q.data?.data ?? [];

  return (
    <div>
      <PageHeader
        eyebrow="Help"
        title="Support"
        description="Tickets are triaged automatically and answered by people."
        actions={
          !unavailable && !creating ? (
            <Button icon={<Plus size={16} />} onClick={() => setCreating(true)}>
              New ticket
            </Button>
          ) : null
        }
      />
      {unavailable ? (
        <div className="space-y-4">
          <FeatureUnavailable feature="Support tickets" endpoint="GET /api/v1/support/tickets" />
          <p className="text-sm text-muted">
            For a booking problem you can still cancel, reschedule or report a problem from the{" "}
            <Link href="/bookings" className="font-medium text-jade underline underline-offset-4">
              booking page
            </Link>
            , or read our{" "}
            <Link href="/help" className="font-medium text-jade underline underline-offset-4">
              help & policies
            </Link>
            .
          </p>
        </div>
      ) : (
        <>
          {creating && <NewTicketForm defaultBooking={bookingParam} onCancel={() => setCreating(false)} />}
          <Tabs
            label="Filter tickets by status"
            value={tab}
            onChange={(v) => {
              setTab(v);
              setPage(1);
            }}
            tabs={[
              { value: "all", label: "All" },
              { value: "open", label: "Open" },
              { value: "pending", label: "Awaiting you" },
              { value: "resolved", label: "Resolved" },
              { value: "closed", label: "Closed" },
            ]}
            className="mb-4"
          />
          {q.isPending ? (
            <SkeletonRows rows={4} />
          ) : q.isError ? (
            <ErrorState error={q.error} retry={() => void q.refetch()} />
          ) : !items.length ? (
            <EmptyState
              title="No tickets here"
              description="If something went wrong with a booking or payment, open a ticket and we’ll get back to you."
              action={
                !creating ? (
                  <Button icon={<LifeBuoy size={16} />} onClick={() => setCreating(true)}>
                    Open a ticket
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <>
              <ul className="divide-y divide-line rounded-[var(--radius-card)] border border-line bg-paper-3/60">
                {items.map((t) => (
                  <li key={t.id}>
                    <Link href={`/support/${t.id}`} className="group flex flex-wrap items-center justify-between gap-3 px-4 py-3.5 hover:bg-paper-2/50">
                      <div className="min-w-0">
                        <p className="flex flex-wrap items-center gap-2">
                          <span className="font-mono text-[11px] text-muted">{t.reference}</span>
                          <StateBadge value={t.status} />
                          {t.urgency && <UrgencyBadge urgency={t.urgency} />}
                        </p>
                        <p className="mt-1 truncate font-medium group-hover:text-jade">{t.subject}</p>
                        <p className="text-xs text-muted">
                          {t.category ? `${t.category.replace(/_/g, " ")} · ` : ""}
                          updated {formatRelative(t.last_message_at ?? t.created_at)}
                        </p>
                      </div>
                      <ArrowUpRight size={16} className="text-muted group-hover:text-jade" aria-hidden />
                    </Link>
                  </li>
                ))}
              </ul>
              <Pagination page={page} pageSize={PAGE_SIZE} total={Number(q.data?.meta?.total ?? 0)} onPage={setPage} />
            </>
          )}
        </>
      )}
    </div>
  );
}

const replySchema = z.object({ body: z.string().trim().min(1, "Write a message").max(5000) });

export function TicketDetail({ id }: { id: string }) {
  const params = useSearchParams();
  const justCreated = params.get("created") === "1";
  const qc = useQueryClient();
  const { user } = useSession();
  const [formError, setFormError] = useState<string | null>(null);
  const q = useQuery({ queryKey: ["support", "ticket", id], queryFn: async () => (await api.get<Ticket>(`/support/tickets/${id}`)).data });
  const form = useForm<{ body: string }>({ resolver: zodResolver(replySchema), defaultValues: { body: "" } });
  const reply = useMutation({
    mutationFn: (body: string) => api.post(`/support/tickets/${id}/messages`, { body }),
    onSuccess: () => {
      form.reset();
      qc.invalidateQueries({ queryKey: ["support"] });
    },
    onError: (e) => setFormError(applyApiErrors(e, form.setError, ["body"])),
  });

  if (q.isPending) return <SkeletonRows rows={5} />;
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable feature="Support tickets" endpoint={`GET /api/v1/support/tickets/${id}`} />;
    if (isApiError(q.error) && q.error.status === 404)
      return <EmptyState title="Ticket not found" description="It may belong to another account." action={<Link href="/support" className="text-jade underline">Back to support</Link>} />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const t = q.data!;
  // Internal notes are staff-only; never render them to the requester.
  const messages = (t.messages ?? []).filter((m) => !m.is_internal);
  const closed = t.status === "closed";

  return (
    <div>
      <Link href="/support" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
        <ArrowLeft size={15} aria-hidden /> All tickets
      </Link>
      <header className="mb-6 border-b border-line pb-5">
        <p className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-xs text-muted">{t.reference}</span>
          <StateBadge value={t.status} />
          {t.urgency && <UrgencyBadge urgency={t.urgency} />}
        </p>
        <h1 className="mt-2 font-display text-[2.1rem] leading-tight">{t.subject}</h1>
        <p className="mt-1 text-sm text-muted">Opened {formatDateTime(t.created_at)}</p>
      </header>

      {justCreated && (
        <div role="status" className="mb-5 rounded-[var(--radius-card)] border border-jade/30 bg-jade-soft/60 px-4 py-3 text-sm">
          <strong className="font-semibold">Ticket received.</strong> It was triaged automatically — a person from{" "}
          {t.department ? <strong>{t.department.replace(/_/g, " ")}</strong> : "our team"} will reply.
        </div>
      )}

      <div className="grid gap-6 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <section aria-label="Conversation" className="min-w-0">
          <ol className="space-y-4">
            {messages.map((m) => {
              const mine = m.author_role === user?.role && m.author_name === user?.full_name;
              const staff = m.author_role === "admin" || m.author_role === "system";
              return (
                <li key={m.id} className={cn("flex gap-3", mine && "flex-row-reverse")}>
                  <Avatar name={m.author_name || m.author_role} size={34} />
                  <div className={cn("max-w-[85%] rounded-2xl border px-4 py-3", mine ? "border-ink bg-ink text-paper" : staff ? "border-jade/25 bg-jade-soft/50" : "border-line bg-paper-3")}>
                    <p className={cn("text-xs", mine ? "text-paper/60" : "text-muted")}>
                      <span className="font-medium">{m.author_name}</span> · {staff ? "ServiceSphere support" : m.author_role} · {formatRelative(m.created_at)}
                    </p>
                    <p className="mt-1 whitespace-pre-wrap text-sm leading-relaxed">{m.body}</p>
                  </div>
                </li>
              );
            })}
            {!messages.length && <li className="text-sm text-muted">No messages yet.</li>}
          </ol>

          {closed ? (
            <p className="mt-6 rounded-xl bg-paper-2/70 px-4 py-3 text-sm text-muted">This ticket is closed. Open a new ticket if you need more help.</p>
          ) : (
            <form
              noValidate
              className="mt-6 space-y-3"
              onSubmit={form.handleSubmit((v) => {
                setFormError(null);
                reply.mutate(v.body);
              })}
            >
              <Field label="Reply" srLabel error={form.formState.errors.body?.message}>
                {(p) => <Textarea {...p} rows={4} placeholder="Write a reply…" {...form.register("body")} />}
              </Field>
              <FormError message={formError} />
              <Button type="submit" icon={<Send size={15} />} loading={reply.isPending}>
                Send reply
              </Button>
            </form>
          )}
        </section>

        <aside className="space-y-5">
          <Panel eyebrow="Triage" title="How we routed it">
            <dl className="space-y-2 text-sm">
              <div className="flex justify-between gap-3">
                <dt className="text-muted">Category</dt>
                <dd className="capitalize">{t.category?.replace(/_/g, " ") || "—"}</dd>
              </div>
              <div className="flex justify-between gap-3">
                <dt className="text-muted">Urgency</dt>
                <dd>{t.urgency ? <UrgencyBadge urgency={t.urgency} /> : "—"}</dd>
              </div>
              <div className="flex justify-between gap-3">
                <dt className="text-muted">Team</dt>
                <dd className="capitalize">{t.department?.replace(/_/g, " ") || "—"}</dd>
              </div>
              {t.booking_id && (
                <div className="flex justify-between gap-3">
                  <dt className="text-muted">Booking</dt>
                  <dd>
                    <Link href={user?.role === "provider" ? `/provider/bookings/${t.booking_id}` : `/bookings/${t.booking_id}`} className="font-medium text-jade underline underline-offset-4">
                      View booking
                    </Link>
                  </dd>
                </div>
              )}
            </dl>
            {t.ai_summary && (
              <div className="mt-4 rounded-xl border border-line bg-paper-2/50 p-3">
                <p className="flex items-center justify-between gap-2">
                  <span className="eyebrow inline-flex items-center gap-1">
                    <Sparkles size={12} aria-hidden /> Summary
                  </span>
                  <EngineBadge engine={t.ai_engine} />
                </p>
                <p className="mt-1.5 text-sm">{t.ai_summary}</p>
              </div>
            )}
            {t.duplicate_of && (
              <p className="mt-4 flex items-start gap-2 text-sm text-muted">
                <Copy size={14} className="mt-0.5 shrink-0" aria-hidden />
                <span>
                  Looks related to{" "}
                  <Link href={`/support/${t.duplicate_of}`} className="font-medium text-jade underline underline-offset-4">
                    an earlier ticket
                  </Link>
                  .
                </span>
              </p>
            )}
            <p className="mt-4 text-xs text-muted">Routing is automatic; replies always come from a person.</p>
          </Panel>
        </aside>
      </div>
    </div>
  );
}
