"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useState } from "react";
import { api } from "@/lib/api/client";
import type { Booking, BookingStatus } from "@/lib/api/types";
import { formatMoney, formatTimeRange, formatDate } from "@/lib/format";
import { PageHeader } from "@/components/ui/Card";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Field";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, ErrorState } from "@/components/ui/States";
import { StatusBadge } from "@/components/booking/Status";
import { DataTable } from "@/components/admin/DataTable";
import { FilterBar, SearchBox, TzNote, useDebounced } from "@/components/admin/kit";

const PAGE_SIZE = 20;
const STATUS_TABS: { value: "" | BookingStatus; label: string }[] = [
  { value: "", label: "All" },
  { value: "pending", label: "Pending" },
  { value: "accepted", label: "Accepted" },
  { value: "confirmed", label: "Confirmed" },
  { value: "in_progress", label: "In progress" },
  { value: "completed", label: "Completed" },
  { value: "disputed", label: "Disputed" },
  { value: "cancelled", label: "Cancelled" },
  { value: "rejected", label: "Rejected" },
  { value: "expired", label: "Expired" },
];

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function AdminBookings() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const initial = (params.get("status") ?? "") as "" | BookingStatus;
  const [status, setStatus] = useState<"" | BookingStatus>(STATUS_TABS.some((t) => t.value === initial) ? initial : "");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const [lookup, setLookup] = useState("");
  const query = useDebounced(q.trim());

  const list = useQuery({
    queryKey: ["admin", "bookings", { status, query, page }],
    queryFn: () => api.get<Booking[]>("/admin/bookings", { status, q: query, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const changeStatus = (s: "" | BookingStatus) => {
    setStatus(s);
    setPage(1);
    router.replace(s ? `${pathname}?status=${s}` : pathname, { scroll: false });
  };

  return (
    <div>
      <PageHeader eyebrow="Admin · Operations" title="Bookings" description="Every booking on the platform. Open one to see its timeline and act on it." actions={<TzNote />} />
      <Tabs label="Booking status" value={status} onChange={changeStatus} tabs={STATUS_TABS} className="mb-4" />
      <FilterBar>
        <SearchBox
          value={q}
          onChange={(v) => {
            setQ(v);
            setPage(1);
          }}
          placeholder="Reference, service or customer"
          label="Search bookings"
        />
      </FilterBar>
      {list.isError ? (
        <div className="space-y-4">
          <ErrorState error={list.error} retry={() => void list.refetch()} title="The booking list could not be loaded" />
          <form
            className="flex flex-wrap items-end gap-2 rounded-[var(--radius-card)] border border-line bg-paper-3 p-4"
            onSubmit={(e) => {
              e.preventDefault();
              if (UUID_RE.test(lookup.trim())) router.push(`/admin/bookings/${lookup.trim()}`);
            }}
          >
            <label className="min-w-[260px] flex-1 text-[13px] font-medium">
              Open a booking by ID
              <Input value={lookup} onChange={(e) => setLookup(e.target.value)} placeholder="e.g. 7b4081bb-e327-4416-9d3d-7e3681e58391" className="mt-1.5 font-mono text-sm" />
            </label>
            <Button type="submit" variant="outline" icon={<ArrowRight size={15} />} disabled={!UUID_RE.test(lookup.trim())}>
              Open
            </Button>
          </form>
        </div>
      ) : (
        <>
          <DataTable
            caption="Bookings"
            loading={list.isPending}
            rows={list.data?.data}
            rowKey={(b) => b.id}
            onRowClick={(b) => router.push(`/admin/bookings/${b.id}`)}
            rowLabel={(b) => `Open booking ${b.reference}`}
            empty={<EmptyState title="No bookings here" description="Nothing matches this status and search." />}
            columns={[
              { key: "ref", header: "Ref", mono: true, cell: (b) => b.reference },
              {
                key: "service",
                header: "Service",
                cell: (b) => (
                  <span className="block min-w-[180px]">
                    <span className="block font-medium">{b.service_title}</span>
                    <span className="block text-xs text-muted">{b.category_name}</span>
                  </span>
                ),
              },
              {
                key: "parties",
                header: "Customer → Provider",
                hideOnMobile: true,
                cell: (b) => (
                  <span className="text-sm">
                    {b.customer_name} <span className="text-muted">→</span> {b.provider_name}
                  </span>
                ),
              },
              {
                key: "when",
                header: "When",
                cell: (b) => (
                  <span className="whitespace-nowrap text-sm">
                    {formatDate(b.starts_at, b.timezone)}
                    <span className="block text-xs text-muted">{formatTimeRange(b.starts_at, b.ends_at, b.timezone)}</span>
                  </span>
                ),
              },
              { key: "status", header: "Status", cell: (b) => <StatusBadge status={b.status} short /> },
              { key: "payment", header: "Payment", hideOnMobile: true, cell: (b) => <span className="text-xs text-muted">{b.payment_status ?? "—"}</span> },
              { key: "price", header: "Amount", align: "right", mono: true, cell: (b) => formatMoney(b.price_cents, b.currency) },
            ]}
          />
          <Pagination page={page} pageSize={PAGE_SIZE} total={list.data?.meta?.total} onPage={setPage} />
        </>
      )}
    </div>
  );
}
