"use client";

import { useQuery } from "@tanstack/react-query";
import { Download } from "lucide-react";
import Link from "next/link";
import { useMemo, useState } from "react";
import { api } from "@/lib/api/client";
import type { Earnings } from "@/lib/api/types";
import { formatDate, formatMoney, formatMoneyCompact, formatMonth } from "@/lib/format";
import { StateBadge } from "@/components/booking/Status";
import { MiniBars } from "@/components/charts/Charts";
import { Button } from "@/components/ui/Button";
import { PageHeader, Panel, Stat } from "@/components/ui/Card";
import { Mono, Pagination } from "@/components/ui/Misc";
import { EmptyState, ErrorState, Skeleton } from "@/components/ui/States";
import { downloadCsv, TableWrap, td, th, useProviderTz } from "./shared";
import { cn } from "@/lib/cn";

const PAGE = 15;

function monthKey(iso: string, tz: string): string {
  const parts = new Intl.DateTimeFormat("en-CA", { timeZone: tz, year: "numeric", month: "2-digit" }).formatToParts(new Date(iso));
  return `${parts.find((p) => p.type === "year")?.value}-${parts.find((p) => p.type === "month")?.value}`;
}

export function ProviderEarningsView() {
  const tz = useProviderTz();
  const [page, setPage] = useState(1);
  const q = useQuery({
    queryKey: ["provider", "earnings"],
    queryFn: async () => (await api.get<Earnings>("/provider/earnings")).data,
  });

  const monthly = useMemo(() => {
    if (!q.data) return [];
    const map = new Map<string, number>();
    for (const t of q.data.transactions ?? []) {
      if (!t.paid_at || t.status === "failed" || t.status === "pending") continue;
      const k = monthKey(t.paid_at, tz);
      map.set(k, (map.get(k) ?? 0) + t.amount_cents - (t.refunded_cents ?? 0));
    }
    return [...map.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .slice(-12)
      .map(([k, v]) => ({ x: formatMonth(k), y: v }));
  }, [q.data, tz]);

  if (q.isPending) {
    return (
      <div>
        <PageHeader eyebrow="Money" title="Earnings" />
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-[104px]" />
          ))}
        </div>
      </div>
    );
  }
  if (q.isError) {
    return (
      <div>
        <PageHeader eyebrow="Money" title="Earnings" />
        <ErrorState error={q.error} retry={() => void q.refetch()} />
      </div>
    );
  }
  const e = q.data;
  const tx = e.transactions ?? [];
  const pageItems = tx.slice((page - 1) * PAGE, page * PAGE);

  const exportCsv = () =>
    downloadCsv(`servicesphere-earnings-${new Date().toISOString().slice(0, 10)}.csv`, [
      ["reference", "service", "customer", "amount_bdt", "refunded_bdt", "status", "gateway", "paid_at"],
      ...tx.map((t) => [t.booking_reference, t.service_title, t.customer_name, (t.amount_cents / 100).toFixed(2), (t.refunded_cents / 100).toFixed(2), t.status, t.gateway, t.paid_at ?? ""]),
    ]);

  return (
    <div>
      <PageHeader
        eyebrow="Money"
        title="Earnings"
        description="Customers pay ServiceSphere when they confirm; you earn the price minus the platform fee and any refunds."
        actions={
          <Button variant="outline" size="sm" icon={<Download size={14} />} onClick={exportCsv} disabled={!tx.length}>
            Export CSV
          </Button>
        }
      />
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat label="Net earned" value={formatMoney(e.net_cents, e.currency)} tone="jade" hint="After fees and refunds" />
        <Stat label="Gross payments" value={formatMoney(e.gross_cents, e.currency)} />
        <Stat label="Platform fees" value={formatMoney(e.platform_fees_cents, e.currency)} hint={e.gross_cents ? `${((e.platform_fees_cents / e.gross_cents) * 100).toFixed(1)}% of gross` : undefined} />
        <Stat label="Pending" value={formatMoney(e.pending_cents, e.currency)} tone="ochre" hint="Paid, job not completed yet" />
      </div>
      {e.refunded_cents > 0 && <p className="mt-2 text-sm text-muted">Refunded to customers so far: <Mono>{formatMoney(e.refunded_cents, e.currency)}</Mono></p>}

      <Panel eyebrow="Computed from your transactions" title="Money received by month" className="mt-5">
        {monthly.length ? (
          <MiniBars data={monthly} formatValue={(v) => formatMoneyCompact(v, e.currency)} caption="Payments received per month, minus refunds" />
        ) : (
          <p className="text-sm text-muted">No paid bookings yet.</p>
        )}
        <p className="mt-2 text-xs text-muted">Grouped by payment date in {tz}; amounts are what customers paid minus refunds, before the platform fee.</p>
      </Panel>

      <Panel eyebrow={`${tx.length} payments`} title="Transactions" className="mt-5">
        {!tx.length ? (
          <EmptyState title="No payments yet" description="Payments appear here once customers pay for accepted bookings." className="py-8" />
        ) : (
          <>
            <TableWrap label="Transactions">
              <table className="w-full min-w-[720px]">
                <thead>
                  <tr className="border-b border-line">
                    <th className={th}>Reference</th>
                    <th className={th}>Service</th>
                    <th className={th}>Customer</th>
                    <th className={cn(th, "text-right")}>Amount</th>
                    <th className={cn(th, "text-right")}>Refunded</th>
                    <th className={th}>Status</th>
                    <th className={th}>Paid</th>
                  </tr>
                </thead>
                <tbody>
                  {pageItems.map((t) => (
                    <tr key={t.id} className="border-b border-line/60">
                      <td className={td}>
                        <Link href={`/provider/bookings/${t.booking_id}`} className="font-mono text-[13px] text-jade hover:underline">
                          {t.booking_reference}
                        </Link>
                      </td>
                      <td className={cn(td, "max-w-[220px] truncate")}>{t.service_title}</td>
                      <td className={td}>{t.customer_name}</td>
                      <td className={cn(td, "text-right font-mono tabular")}>{formatMoney(t.amount_cents, t.currency)}</td>
                      <td className={cn(td, "text-right font-mono tabular", t.refunded_cents > 0 && "text-brick")}>{t.refunded_cents ? formatMoney(t.refunded_cents, t.currency) : "—"}</td>
                      <td className={td}>
                        <StateBadge value={t.status} />
                      </td>
                      <td className={cn(td, "whitespace-nowrap text-[13px]")}>{t.paid_at ? formatDate(t.paid_at, tz) : "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
            <Pagination page={page} pageSize={PAGE} total={tx.length} onPage={setPage} />
          </>
        )}
      </Panel>
    </div>
  );
}
