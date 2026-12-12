"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Gavel, Search } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Dispute, Engine } from "@/lib/api/types";
import { formatMoney } from "@/lib/format";
import { DefinitionList, PageHeader, Panel } from "@/components/ui/Card";
import { Button } from "@/components/ui/Button";
import { Field, Input, Textarea } from "@/components/ui/Field";
import { Mono, Segmented } from "@/components/ui/Misc";
import { QueryState, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { AdvisoryNotice, EngineBadge } from "@/components/ai/AI";
import { StateBadge } from "@/components/booking/Status";
import { AdminTime, ConfirmDialog, KeyValue } from "@/components/admin/kit";
import { DISPUTE_REASONS } from "./AdminDisputes";

interface Brief {
  summary: string | null;
  evidence: unknown[];
  engine: Engine | null;
  advisory: string | null;
  rest: Record<string, unknown>;
}

/** The brief is `{summary, evidence[], advisory, engine}` on the server; tolerate a plain string too. */
function normaliseBrief(brief: Dispute["ai_brief"]): Brief | null {
  if (!brief) return null;
  if (typeof brief === "string") return { summary: brief, evidence: [], engine: null, advisory: null, rest: {} };
  const { summary, evidence, engine, advisory, ...rest } = brief as Record<string, unknown>;
  return {
    summary: typeof summary === "string" && summary ? summary : null,
    evidence: Array.isArray(evidence) ? evidence : [],
    engine: typeof engine === "string" && engine ? (engine as Engine) : null,
    advisory: typeof advisory === "string" && advisory ? advisory : null,
    rest,
  };
}

export function AdminDisputeDetail({ id }: { id: string }) {
  const dispute = useQuery({
    queryKey: ["admin", "dispute", id],
    queryFn: async () => (await api.get<Dispute>(`/admin/disputes/${id}`)).data,
  });

  return (
    <div>
      <Link href="/admin/disputes" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
        <ArrowLeft size={14} aria-hidden /> All disputes
      </Link>
      <QueryState query={dispute} feature="Dispute resolution" endpoint={`GET /api/v1/admin/disputes/${id}`} loading={<SkeletonRows rows={6} />}>
        {(d) => <DisputeBody d={d} />}
      </QueryState>
    </div>
  );
}

function DisputeBody({ d }: { d: Dispute }) {
  const qc = useQueryClient();
  const toast = useToast();
  const brief = normaliseBrief(d.ai_brief);
  const resolved = d.status === "resolved_refund" || d.status === "resolved_no_refund";

  const review = useMutation({
    mutationFn: () => api.post(`/admin/disputes/${d.id}/review`),
    onSuccess: () => {
      toast.success("Dispute moved to review");
      qc.invalidateQueries({ queryKey: ["admin", "dispute", d.id] });
      qc.invalidateQueries({ queryKey: ["admin", "disputes"] });
    },
    onError: (e) => toast.error("Could not start review", errorMessage(e)),
  });

  return (
    <>
      <PageHeader
        eyebrow={<Mono>{d.booking_reference}</Mono>}
        title={DISPUTE_REASONS[d.reason] ?? d.reason}
        description={`${d.service_title} · ${d.customer_name} vs ${d.provider_name}`}
        actions={
          <>
            <StateBadge value={d.status} />
            {d.status === "open" && (
              <Button size="sm" variant="outline" icon={<Search size={14} />} loading={review.isPending} onClick={() => review.mutate()}>
                Start review
              </Button>
            )}
          </>
        }
      />
      <div className="grid gap-5 lg:grid-cols-[1.35fr_1fr]">
        <div className="space-y-5">
          <Panel title="The customer’s account" eyebrow={<>Opened <AdminTime iso={d.created_at} /></>}>
            <p className="whitespace-pre-wrap text-[15px] leading-relaxed text-ink/90">{d.details}</p>
          </Panel>
          <Panel title="The provider’s response">
            {d.provider_response ? (
              <p className="whitespace-pre-wrap text-[15px] leading-relaxed text-ink/90">{d.provider_response}</p>
            ) : (
              <p className="text-sm text-muted">The provider has not responded yet.</p>
            )}
          </Panel>
          <Panel title="AI brief" eyebrow="Neutral summary of the evidence" actions={brief?.engine ? <EngineBadge engine={brief.engine} /> : null}>
            <AdvisoryNotice className="mb-4">
              {brief?.advisory ?? "This brief summarises both sides to save reading time. It does not recommend an outcome — you decide, from the evidence."}
            </AdvisoryNotice>
            {brief ? (
              <div className="space-y-4">
                {brief.summary && <p className="text-[15px] leading-relaxed">{brief.summary}</p>}
                {brief.evidence.length > 0 && (
                  <div>
                    <p className="eyebrow mb-2">Evidence cited</p>
                    <ol className="space-y-2">
                      {brief.evidence.map((e, i) => (
                        <li key={i} className="flex gap-3 rounded-lg border border-line bg-paper-2/40 px-3 py-2 text-sm">
                          <span className="font-mono text-xs text-muted">{String(i + 1).padStart(2, "0")}</span>
                          <div className="min-w-0">
                            <KeyValue value={e} />
                          </div>
                        </li>
                      ))}
                    </ol>
                  </div>
                )}
                {Object.keys(brief.rest).length > 0 && <KeyValue value={brief.rest} />}
              </div>
            ) : (
              <p className="text-sm text-muted">No brief has been generated for this dispute.</p>
            )}
          </Panel>
        </div>
        <div className="space-y-5">
          <Panel title="Booking">
            <DefinitionList
              items={[
                { label: "Reference", value: <Link href={`/admin/bookings/${d.booking_id}`} className="font-mono text-jade hover:underline">{d.booking_reference}</Link> },
                { label: "Service", value: d.service_title },
                { label: "Customer", value: d.customer_name },
                { label: "Provider", value: d.provider_name },
                { label: "Amount paid", value: <Mono>{formatMoney(d.amount_paid_cents)}</Mono> },
              ]}
            />
          </Panel>
          {resolved ? (
            <Panel title="Decision" eyebrow={<>Decided <AdminTime iso={d.decided_at} /></>}>
              <StateBadge value={d.status} />
              {d.resolution_note && <p className="mt-3 text-sm">{d.resolution_note}</p>}
              {d.refund_id && <p className="mt-2 font-mono text-xs text-muted">Refund {d.refund_id}</p>}
            </Panel>
          ) : (
            <ResolutionForm d={d} />
          )}
        </div>
      </div>
    </>
  );
}

function ResolutionForm({ d }: { d: Dispute }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [outcome, setOutcome] = useState<"refund" | "no_refund">("refund");
  const [percent, setPercent] = useState(100);
  const [note, setNote] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pct = Math.max(1, Math.min(100, Math.round(percent || 0)));
  const refundCents = Math.floor((d.amount_paid_cents * pct) / 100);

  const resolve = useMutation({
    mutationFn: () =>
      api.post(`/admin/disputes/${d.id}/resolution`, {
        outcome,
        refund_percent: outcome === "refund" ? pct : undefined,
        note: note.trim(),
      }),
    onSuccess: () => {
      toast.success("Dispute resolved", outcome === "refund" ? `Refund of ${formatMoney(refundCents)} issued` : "No refund");
      setConfirm(false);
      qc.invalidateQueries({ queryKey: ["admin", "dispute", d.id] });
      qc.invalidateQueries({ queryKey: ["admin", "disputes"] });
      qc.invalidateQueries({ queryKey: ["booking", d.booking_id] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  return (
    <Panel title="Resolve" eyebrow="A human decides money">
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          setError(null);
          setConfirm(true);
        }}
      >
        <div>
          <p className="mb-2 text-[13px] font-medium">Outcome</p>
          <Segmented
            label="Outcome"
            value={outcome}
            onChange={setOutcome}
            options={[
              { value: "refund", label: "Refund customer" },
              { value: "no_refund", label: "No refund" },
            ]}
          />
        </div>
        {outcome === "refund" && (
          <div className="space-y-2">
            <Field label="Refund percentage" hint="1–100% of the amount paid.">
              {(p) => (
                <div className="flex items-center gap-3">
                  <input
                    type="range"
                    min={1}
                    max={100}
                    value={pct}
                    onChange={(e) => setPercent(Number(e.target.value))}
                    className="flex-1 accent-jade"
                    aria-label="Refund percentage slider"
                  />
                  <Input {...p} type="number" min={1} max={100} value={percent} onChange={(e) => setPercent(Number(e.target.value))} className="h-10 w-20 font-mono" />
                </div>
              )}
            </Field>
            <div className="rounded-xl border border-line bg-paper-2/60 px-4 py-3">
              <p className="eyebrow">Customer receives</p>
              <p className="font-display text-3xl tabular">{formatMoney(refundCents)}</p>
              <p className="text-xs text-muted">
                {pct}% of {formatMoney(d.amount_paid_cents)} · booking becomes {pct === 100 ? "cancelled" : "completed"}
              </p>
            </div>
          </div>
        )}
        {outcome === "no_refund" && <p className="rounded-xl border border-line bg-paper-2/60 px-4 py-3 text-sm">The payment stays with the provider and the booking is marked completed.</p>}
        <p className="text-xs text-muted">A full refund cancels the booking; a partial refund or no refund completes it. The refund itself is executed by the payment job after this decision.</p>
        <Field label="Resolution note" required hint="At least 5 characters. Shared with both parties and stored in the audit log.">
          {(p) => <Textarea {...p} rows={4} maxLength={2000} value={note} onChange={(e) => setNote(e.target.value)} />}
        </Field>
        <Button type="submit" icon={<Gavel size={15} />} disabled={note.trim().length < 5} className="w-full">
          Review decision
        </Button>
      </form>
      <ConfirmDialog
        open={confirm}
        onClose={() => setConfirm(false)}
        title="Confirm the resolution"
        description={`${d.booking_reference} · ${d.service_title}`}
        confirmLabel={outcome === "refund" ? `Refund ${formatMoney(refundCents)}` : "Close without refund"}
        variant={outcome === "refund" ? "primary" : "ink"}
        noteLabel={null}
        pending={resolve.isPending}
        error={error}
        onConfirm={() => resolve.mutate()}
      >
        <DefinitionList
          items={[
            { label: "Outcome", value: outcome === "refund" ? "Refund customer" : "No refund" },
            ...(outcome === "refund" ? [{ label: "Refund", value: <Mono>{`${formatMoney(refundCents)} (${pct}%)`}</Mono> }] : []),
            { label: "Booking becomes", value: outcome === "refund" && pct === 100 ? "Cancelled" : "Completed" },
            { label: "Note", value: <span className="whitespace-pre-wrap text-left font-normal">{note.trim()}</span> },
          ]}
        />
        <p className="text-xs text-muted">This is final and notifies both parties.</p>
      </ConfirmDialog>
    </Panel>
  );
}
