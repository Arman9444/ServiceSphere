"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { api } from "@/lib/api/client";
import type { Dispute, DisputeStatus } from "@/lib/api/types";
import { formatMoney } from "@/lib/format";
import { PageHeader } from "@/components/ui/Card";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, QueryState } from "@/components/ui/States";
import { StateBadge } from "@/components/booking/Status";
import { DataTable } from "@/components/admin/DataTable";
import { AdminTime, label, TzNote } from "@/components/admin/kit";

export const DISPUTE_REASONS: Record<string, string> = {
  no_show: "Provider no-show",
  poor_quality: "Poor quality",
  incomplete_work: "Incomplete work",
  overcharged: "Overcharged",
  damage: "Damage",
  other: "Other",
};

const PAGE_SIZE = 20;

export function AdminDisputes() {
  const router = useRouter();
  const [status, setStatus] = useState<"" | DisputeStatus>("open");
  const [page, setPage] = useState(1);
  const list = useQuery({
    queryKey: ["admin", "disputes", { status, page }],
    queryFn: () => api.get<Dispute[]>("/admin/disputes", { status, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  return (
    <div>
      <PageHeader
        eyebrow="Admin · Trust"
        title="Disputes"
        description="Customers can dispute in-progress or recently completed jobs. A person reviews the evidence and decides any money movement."
        actions={<TzNote />}
      />
      <Tabs
        label="Dispute status"
        value={status}
        onChange={(s) => {
          setStatus(s);
          setPage(1);
        }}
        tabs={[
          { value: "open", label: "Open" },
          { value: "under_review", label: "Under review" },
          { value: "resolved_refund", label: "Resolved · refund" },
          { value: "resolved_no_refund", label: "Resolved · no refund" },
          { value: "", label: "All" },
        ]}
        className="mb-4"
      />
      <QueryState query={list} feature="Dispute resolution" endpoint="GET /api/v1/admin/disputes">
        {(res) => (
          <>
            <DataTable
              caption="Disputes"
              rows={res.data}
              rowKey={(d) => d.id}
              onRowClick={(d) => router.push(`/admin/disputes/${d.id}`)}
              rowLabel={(d) => `Open dispute for ${d.booking_reference}`}
              empty={<EmptyState title="No disputes here" description="Nothing matches this status." />}
              columns={[
                { key: "ref", header: "Booking", mono: true, cell: (d) => d.booking_reference },
                {
                  key: "svc",
                  header: "Service",
                  cell: (d) => (
                    <span className="block min-w-[170px]">
                      <span className="block">{d.service_title}</span>
                      <span className="block text-xs text-muted">
                        {d.customer_name} vs {d.provider_name}
                      </span>
                    </span>
                  ),
                },
                { key: "reason", header: "Reason", cell: (d) => DISPUTE_REASONS[d.reason] ?? label(d.reason) },
                { key: "paid", header: "Paid", align: "right", mono: true, cell: (d) => formatMoney(d.amount_paid_cents) },
                { key: "status", header: "Status", cell: (d) => <StateBadge value={d.status} /> },
                { key: "opened", header: "Opened", hideOnMobile: true, cell: (d) => <AdminTime iso={d.created_at} relative /> },
              ]}
            />
            <Pagination page={page} pageSize={PAGE_SIZE} total={res.meta?.total} onPage={setPage} />
          </>
        )}
      </QueryState>
    </div>
  );
}
