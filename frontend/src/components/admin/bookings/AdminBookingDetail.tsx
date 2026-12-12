"use client";

import { useQuery } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";
import Link from "next/link";
import { api } from "@/lib/api/client";
import type { Booking, BookingHistoryEntry, Invoice } from "@/lib/api/types";
import { formatDateTime, formatDuration, formatMoney, formatTimeRange, formatDate, tzLabel } from "@/lib/format";
import { DefinitionList, PageHeader, Panel } from "@/components/ui/Card";
import { Mono } from "@/components/ui/Misc";
import { ErrorState, QueryState, SkeletonRows } from "@/components/ui/States";
import { BookingActions } from "@/components/booking/BookingActions";
import { StateBadge, StatusBadge } from "@/components/booking/Status";
import { BookingTimeline } from "@/components/booking/Timeline";
import { AdminTime } from "@/components/admin/kit";

export function AdminBookingDetail({ id }: { id: string }) {
  const booking = useQuery({
    queryKey: ["booking", id],
    queryFn: async () => (await api.get<Booking>(`/bookings/${id}`)).data,
  });
  const history = useQuery({
    queryKey: ["booking", id, "history"],
    queryFn: async () => (await api.get<BookingHistoryEntry[]>(`/bookings/${id}/history`)).data ?? [],
  });
  const invoice = useQuery({
    queryKey: ["booking", id, "invoice"],
    queryFn: async () => (await api.get<Invoice>(`/bookings/${id}/invoice`)).data,
    enabled: Boolean(booking.data?.payment_status),
  });

  if (booking.isPending) return <SkeletonRows rows={6} />;
  if (booking.isError) return <ErrorState error={booking.error} retry={() => void booking.refetch()} title="Booking not found" />;
  const b = booking.data;
  const minutes = Math.round((new Date(b.ends_at).getTime() - new Date(b.starts_at).getTime()) / 60000);

  return (
    <div>
      <Link href="/admin/bookings" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
        <ArrowLeft size={14} aria-hidden /> All bookings
      </Link>
      <PageHeader
        eyebrow={<Mono>{b.reference}</Mono>}
        title={b.service_title}
        description={`${b.customer_name} → ${b.provider_name}`}
        actions={<StatusBadge status={b.status} />}
      />
      <div className="grid gap-5 lg:grid-cols-[1.4fr_1fr]">
        <div className="space-y-5">
          <Panel title="Booking" eyebrow={`Times in ${tzLabel(b.timezone)}`}>
            <DefinitionList
              items={[
                { label: "Date", value: formatDate(b.starts_at, b.timezone) },
                { label: "Time", value: `${formatTimeRange(b.starts_at, b.ends_at, b.timezone)} (${formatDuration(minutes)})` },
                { label: "Category", value: b.category_name },
                { label: "Customer", value: `${b.customer_name}${b.customer_phone ? ` · ${b.customer_phone}` : ""}` },
                { label: "Provider", value: b.provider_name },
                { label: "Address", value: b.address || "—" },
                { label: "Customer notes", value: b.customer_notes || "—" },
                { label: "Source", value: b.source },
                ...(b.cancellation_reason ? [{ label: "Cancellation reason", value: b.cancellation_reason }] : []),
                { label: "Created", value: <AdminTime iso={b.created_at} /> },
              ]}
            />
          </Panel>
          <Panel title="Money" eyebrow="BDT">
            <DefinitionList
              items={[
                { label: "Price", value: <Mono>{formatMoney(b.price_cents, b.currency)}</Mono> },
                { label: "Platform fee", value: <Mono>{formatMoney(b.platform_fee_cents, b.currency)}</Mono> },
                { label: "Provider receives", value: <Mono>{formatMoney(b.price_cents - b.platform_fee_cents, b.currency)}</Mono> },
                { label: "Payment status", value: <StateBadge value={b.payment_status} /> },
              ]}
            />
            {b.payment_status && (
              <div className="mt-4 border-t border-line pt-4">
                <p className="eyebrow mb-2">Invoice</p>
                <QueryState query={invoice} feature="Invoice" loading={<SkeletonRows rows={1} />}>
                  {(inv) => (
                    <DefinitionList
                      items={[
                        { label: "Number", value: <Mono>{inv.number}</Mono> },
                        { label: "Paid", value: <Mono>{formatMoney(inv.paid_cents, inv.currency)}</Mono> },
                        { label: "Refunded", value: <Mono>{formatMoney(inv.refunded_cents, inv.currency)}</Mono> },
                        { label: "Gateway", value: inv.payment_gateway },
                        { label: "Paid at", value: inv.paid_at ? formatDateTime(inv.paid_at, b.timezone) : "—" },
                      ]}
                    />
                  )}
                </QueryState>
              </div>
            )}
          </Panel>
        </div>
        <div className="space-y-5">
          <Panel title="Actions" eyebrow="From the server's allowed actions">
            {b.allowed_actions?.length ? (
              <div className="space-y-3">
                <BookingActions booking={b} role="admin" />
                <p className="text-xs text-muted">Admin cancellations refund the customer 100% of any captured payment.</p>
              </div>
            ) : (
              <p className="text-sm text-muted">No admin actions are available in the current state.</p>
            )}
          </Panel>
          <Panel title="Timeline">
            <QueryState query={history} feature="Booking history" loading={<SkeletonRows rows={3} />}>
              {(entries) => <BookingTimeline entries={entries} timezone={b.timezone} />}
            </QueryState>
          </Panel>
        </div>
      </div>
    </div>
  );
}
