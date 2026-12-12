"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, X } from "lucide-react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Payment, Refund } from "@/lib/api/types";
import { formatMoney } from "@/lib/format";
import { DefinitionList, PageHeader } from "@/components/ui/Card";
import { Button } from "@/components/ui/Button";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, ErrorState } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { StateBadge } from "@/components/booking/Status";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, ConfirmDialog, FilterBar, FilterSelect, label, TzNote } from "@/components/admin/kit";

const PAGE_SIZE = 20;

export function AdminPayments() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const [tab, setTab] = useState<"payments" | "refunds">(params.get("tab") === "refunds" ? "refunds" : "payments");

  return (
    <div>
      <PageHeader eyebrow="Admin · Money" title="Payments & refunds" description="Gateway payments and the refunds that need a human decision. Amounts in BDT." actions={<TzNote />} />
      <Tabs
        label="Money views"
        value={tab}
        onChange={(t) => {
          setTab(t);
          router.replace(t === "refunds" ? `${pathname}?tab=refunds` : pathname, { scroll: false });
        }}
        tabs={[
          { value: "payments", label: "Payments" },
          { value: "refunds", label: "Refunds" },
        ]}
        className="mb-4"
      />
      {tab === "payments" ? <Payments /> : <Refunds />}
    </div>
  );
}

function Payments() {
  const [status, setStatus] = useState("");
  const [page, setPage] = useState(1);
  const list = useQuery({
    queryKey: ["admin", "payments", { status, page }],
    queryFn: () => api.get<Payment[]>("/admin/payments", { status, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });
  return (
    <>
      <FilterBar>
        <FilterSelect
          label="Payment status"
          value={status}
          onChange={(v) => {
            setStatus(v);
            setPage(1);
          }}
          options={[
            { value: "", label: "Any status" },
            { value: "pending", label: "Pending" },
            { value: "succeeded", label: "Succeeded" },
            { value: "failed", label: "Failed" },
            { value: "cancelled", label: "Cancelled" },
            { value: "refunded", label: "Refunded" },
            { value: "partially_refunded", label: "Partially refunded" },
          ]}
        />
        {list.data?.meta?.total !== undefined && <span className="font-mono text-xs text-muted">{list.data.meta.total} payments</span>}
      </FilterBar>
      {list.isError ? (
        <ErrorState error={list.error} retry={() => void list.refetch()} />
      ) : (
        <>
          <DataTable
            caption="Payments"
            loading={list.isPending}
            rows={list.data?.data}
            rowKey={(p) => p.id}
            empty={<EmptyState title="No payments" description="No payments match this status." />}
            columns={[
              {
                key: "ref",
                header: "Booking",
                cell: (p) => (
                  <Link href={`/admin/bookings/${p.booking_id}`} className="font-mono text-[12.5px] hover:text-jade hover:underline">
                    {p.booking_reference}
                  </Link>
                ),
              },
              {
                key: "svc",
                header: "Service",
                cell: (p) => (
                  <span className="block min-w-[160px]">
                    <span className="block">{p.service_title}</span>
                    <span className="block text-xs text-muted">
                      {p.customer_name} → {p.provider_name}
                    </span>
                  </span>
                ),
              },
              { key: "amount", header: "Amount", align: "right", mono: true, cell: (p) => formatMoney(p.amount_cents, p.currency) },
              {
                key: "refunded",
                header: "Refunded",
                align: "right",
                mono: true,
                cell: (p) => (p.refunded_cents ? <span className="text-brick">{formatMoney(p.refunded_cents, p.currency)}</span> : <span className="text-muted">—</span>),
              },
              {
                key: "status",
                header: "Status",
                cell: (p) => (
                  <span className="flex flex-col items-start gap-1">
                    <StateBadge value={p.status} />
                    {p.failure_reason && <span className="text-xs text-brick">{p.failure_reason}</span>}
                  </span>
                ),
              },
              { key: "gateway", header: "Gateway", hideOnMobile: true, cell: (p) => <span className="font-mono text-xs uppercase">{p.gateway}</span> },
              { key: "paid", header: "Paid at", hideOnMobile: true, cell: (p) => <AdminTime iso={p.paid_at} /> },
            ]}
          />
          <Pagination page={page} pageSize={PAGE_SIZE} total={list.data?.meta?.total} onPage={setPage} />
        </>
      )}
    </>
  );
}

function Refunds() {
  const qc = useQueryClient();
  const toast = useToast();
  const [status, setStatus] = useState("requested");
  const [page, setPage] = useState(1);
  const [decision, setDecision] = useState<{ refund: Refund; kind: "approve" | "reject" } | null>(null);
  const [error, setError] = useState<string | null>(null);

  const list = useQuery({
    queryKey: ["admin", "refunds", { status, page }],
    queryFn: () => api.get<Refund[]>("/admin/refunds", { status, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const decide = useMutation({
    mutationFn: ({ id, kind, note }: { id: string; kind: "approve" | "reject"; note: string }) => api.post(`/admin/refunds/${id}/decision`, { decision: kind, note }),
    onSuccess: (_d, v) => {
      toast.success(v.kind === "approve" ? "Refund approved — sent to the gateway" : "Refund rejected", decision?.refund.booking_reference);
      setDecision(null);
      qc.invalidateQueries({ queryKey: ["admin", "refunds"] });
      qc.invalidateQueries({ queryKey: ["admin", "payments"] });
      qc.invalidateQueries({ queryKey: ["admin", "live"] });
    },
    onError: (e) => setError(errorMessage(e)),
  });

  const open = (refund: Refund, kind: "approve" | "reject") => {
    setError(null);
    setDecision({ refund, kind });
  };

  return (
    <>
      <FilterBar>
        <FilterSelect
          label="Refund status"
          value={status}
          onChange={(v) => {
            setStatus(v);
            setPage(1);
          }}
          options={[
            { value: "requested", label: "Awaiting decision" },
            { value: "", label: "All refunds" },
            { value: "approved", label: "Approved" },
            { value: "processing", label: "Processing" },
            { value: "succeeded", label: "Succeeded" },
            { value: "rejected", label: "Rejected" },
            { value: "failed", label: "Failed" },
          ]}
        />
        <p className="text-xs text-muted">Policy refunds from cancellations are executed automatically; manual and disputed refunds wait here for an admin.</p>
      </FilterBar>
      {list.isError ? (
        <ErrorState error={list.error} retry={() => void list.refetch()} />
      ) : (
        <>
          <DataTable
            caption="Refunds"
            loading={list.isPending}
            rows={list.data?.data}
            rowKey={(r) => r.id}
            empty={
              <EmptyState
                title={status === "requested" ? "No refunds waiting" : "No refunds"}
                description={status === "requested" ? "Nothing needs a decision right now. Refund requests from disputes and manual adjustments appear here." : "No refunds match this filter."}
              />
            }
            columns={[
              {
                key: "ref",
                header: "Booking",
                cell: (r) => (
                  <Link href={`/admin/bookings/${r.booking_id}`} className="font-mono text-[12.5px] hover:text-jade hover:underline">
                    {r.booking_reference}
                  </Link>
                ),
              },
              { key: "customer", header: "Customer", cell: (r) => r.customer_name },
              { key: "amount", header: "Amount", align: "right", mono: true, cell: (r) => formatMoney(r.amount_cents) },
              {
                key: "reason",
                header: "Reason · policy",
                cell: (r) => (
                  <span className="block min-w-[180px] text-sm">
                    {r.reason}
                    <span className="block font-mono text-[11px] text-muted">{label(r.policy)}</span>
                  </span>
                ),
              },
              {
                key: "status",
                header: "Status",
                cell: (r) => (
                  <span className="flex flex-col items-start gap-1">
                    <StateBadge value={r.status} />
                    {r.decision_note && <span className="max-w-[200px] text-xs text-muted">“{r.decision_note}”</span>}
                    {r.failure_reason && <span className="text-xs text-brick">{r.failure_reason}</span>}
                  </span>
                ),
              },
              { key: "created", header: "Requested", hideOnMobile: true, cell: (r) => <AdminTime iso={r.created_at} relative /> },
              {
                key: "act",
                header: <span className="sr-only">Decision</span>,
                align: "right",
                cell: (r) =>
                  r.status === "requested" ? (
                    <span className="inline-flex gap-1.5">
                      <Button size="sm" variant="outline" icon={<X size={14} />} onClick={() => open(r, "reject")}>
                        Reject
                      </Button>
                      <Button size="sm" icon={<Check size={14} />} onClick={() => open(r, "approve")}>
                        Approve
                      </Button>
                    </span>
                  ) : null,
              },
            ]}
          />
          <Pagination page={page} pageSize={PAGE_SIZE} total={list.data?.meta?.total} onPage={setPage} />
        </>
      )}
      <ConfirmDialog
        open={Boolean(decision)}
        onClose={() => setDecision(null)}
        title={decision?.kind === "approve" ? "Approve this refund?" : "Reject this refund?"}
        description={decision ? `${decision.refund.booking_reference} · ${decision.refund.customer_name}` : undefined}
        confirmLabel={decision?.kind === "approve" ? `Refund ${formatMoney(decision?.refund.amount_cents ?? 0)}` : "Reject refund"}
        variant={decision?.kind === "approve" ? "primary" : "danger"}
        noteLabel="Decision note"
        noteMin={3}
        pending={decide.isPending}
        error={error}
        onConfirm={(note) => decision && decide.mutate({ id: decision.refund.id, kind: decision.kind, note })}
      >
        {decision && (
          <div className="rounded-xl border border-line bg-paper-2/60 p-4">
            <p className="eyebrow">Amount</p>
            <p className="mt-1 font-display text-4xl tabular">{formatMoney(decision.refund.amount_cents)}</p>
            <DefinitionList
              className="mt-3"
              items={[
                { label: "Reason", value: decision.refund.reason },
                { label: "Policy", value: label(decision.refund.policy) },
              ]}
            />
            <p className="mt-3 text-xs text-muted">
              {decision.kind === "approve"
                ? "Approving sends the refund to the payment gateway. This moves real money in production."
                : "Rejecting keeps the payment captured. The customer is notified with your note."}
            </p>
          </div>
        )}
      </ConfirmDialog>
    </>
  );
}
