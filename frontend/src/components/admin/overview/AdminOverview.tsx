"use client";

import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, Radio } from "lucide-react";
import Link from "next/link";
import type { ReactNode } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import type { AdminDashboard, AdminForecast, AdminUser, Booking, PendingProvider, Refund } from "@/lib/api/types";
import { formatMoney, formatMoneyCompact, formatNumber, formatShortDate } from "@/lib/format";
import { PageHeader, Panel, SectionLabel, Stat } from "@/components/ui/Card";
import { QueryState, Skeleton } from "@/components/ui/States";
import { Badge, Dot } from "@/components/ui/Badge";
import { BarList, DualSeriesChart, ForecastChart, TimeSeriesChart, type ForecastDatum } from "@/components/charts/Charts";
import { statusLabel } from "@/components/booking/Status";
import { DataTable } from "@/components/admin/DataTable";
import { cn } from "@/lib/cn";

function LiveTile({
  label,
  href,
  query,
}: {
  label: string;
  href: string;
  query: { isPending: boolean; isError: boolean; data: number | undefined; error: unknown };
}) {
  let value: ReactNode;
  if (query.isPending) value = <Skeleton className="h-8 w-14" />;
  else if (query.isError) value = <span className="text-base text-muted">{isNotImplemented(query.error) ? "Not on server" : "Unavailable"}</span>;
  else value = formatNumber(query.data ?? 0);
  const hot = !query.isError && (query.data ?? 0) > 0;
  return (
    <Link
      href={href}
      className={cn(
        "group relative flex flex-col justify-between rounded-[var(--radius-card)] border bg-paper-3 px-4 py-4 transition-colors hover:border-ink",
        hot ? "border-tangerine/50" : "border-line",
      )}
    >
      <span className="flex items-center justify-between gap-2">
        <span className="eyebrow">{label}</span>
        <ArrowUpRight size={15} className="text-muted group-hover:text-ink" aria-hidden />
      </span>
      <span className="mt-3 flex items-center gap-2 font-display text-[2rem] leading-none tabular">
        {value}
        {hot && <Dot tone="tangerine" pulse />}
      </span>
    </Link>
  );
}

const day = (d: string) => formatShortDate(d.length === 10 ? `${d}T12:00:00+06:00` : d);

export function AdminOverview() {
  // Live counts from section-1 endpoints (work regardless of the dashboard endpoint).
  const verifications = useQuery({
    queryKey: ["admin", "live", "verifications"],
    queryFn: async () => ((await api.get<PendingProvider[]>("/admin/verifications")).data ?? []).length,
  });
  const refunds = useQuery({
    queryKey: ["admin", "live", "refunds"],
    queryFn: async () => Number((await api.get<Refund[]>("/admin/refunds", { status: "requested", page_size: 1 })).meta?.total ?? 0),
  });
  const pendingBookings = useQuery({
    queryKey: ["admin", "live", "bookings-pending"],
    queryFn: async () => Number((await api.get<Booking[]>("/admin/bookings", { status: "pending", page_size: 1 })).meta?.total ?? 0),
  });
  const users = useQuery({
    queryKey: ["admin", "live", "users"],
    queryFn: async () => Number((await api.get<AdminUser[]>("/admin/users", { page_size: 1 })).meta?.total ?? 0),
  });

  const dashboard = useQuery({
    queryKey: ["admin", "dashboard"],
    queryFn: async () => (await api.get<AdminDashboard>("/admin/dashboard")).data,
  });
  const forecast = useQuery({
    queryKey: ["admin", "forecast"],
    queryFn: async () => (await api.get<PlatformForecast>("/admin/forecast", { weeks: 8 })).data,
  });

  return (
    <div className="space-y-8">
      <PageHeader eyebrow="Admin console" title="Platform overview" description="Health of the marketplace: money, bookings, trust & safety queues and demand ahead." />

      <section aria-labelledby="live-title">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <SectionLabel n={1}>
            <span id="live-title">Needs attention</span>
          </SectionLabel>
          <span className="inline-flex items-center gap-1.5 font-mono text-[10.5px] uppercase tracking-wider text-muted">
            <Radio size={12} aria-hidden /> Live counts from the API
          </span>
        </div>
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <LiveTile label="Pending verifications" href="/admin/verifications" query={verifications} />
          <LiveTile label="Refunds to decide" href="/admin/payments?tab=refunds" query={refunds} />
          <LiveTile label="Bookings awaiting provider" href="/admin/bookings?status=pending" query={pendingBookings} />
          <LiveTile label="Registered users" href="/admin/users" query={users} />
        </div>
      </section>

      <section aria-labelledby="kpi-title" className="space-y-4">
        <SectionLabel n={2}>
          <span id="kpi-title">Last 30 days</span>
        </SectionLabel>
        <QueryState query={dashboard} feature="The admin dashboard" endpoint="GET /api/v1/admin/dashboard" loading={<Skeleton className="h-64 w-full" />}>
          {(d) => <DashboardBody d={d} />}
        </QueryState>
      </section>

      <section aria-labelledby="forecast-title">
        <SectionLabel n={3} className="mb-3">
          <span id="forecast-title">Demand ahead</span>
        </SectionLabel>
        <QueryState query={forecast} feature="The platform demand forecast" endpoint="GET /api/v1/admin/forecast?weeks=8" loading={<Skeleton className="h-72 w-full" />}>
          {(f) => <ForecastBody f={f} />}
        </QueryState>
      </section>
    </div>
  );
}

function DashboardBody({ d }: { d: AdminDashboard }) {
  const k = d.kpis;
  // Go encodes empty slices as null; never trust a list to be an array.
  const gmvSeries = d.gmv_series ?? [];
  const byStatus = d.bookings_by_status ?? [];
  const topCategories = d.top_categories ?? [];
  const signups = d.signups_series ?? [];
  const attention = [
    { label: "Verifications", value: k.pending_verifications, href: "/admin/verifications" },
    { label: "Open disputes", value: k.open_disputes, href: "/admin/disputes" },
    { label: "Open tickets", value: k.open_tickets, href: "/admin/tickets" },
    { label: "Fraud flags", value: k.open_fraud_flags, href: "/admin/fraud" },
    { label: "Pending refunds", value: k.pending_refunds, href: "/admin/payments?tab=refunds" },
  ];
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-5">
        <Stat label="GMV" value={formatMoney(k.gmv_cents_30d)} tone="jade" />
        <Stat label="Platform fees" value={formatMoney(k.platform_fee_cents_30d)} />
        <Stat label="Bookings" value={formatNumber(k.bookings_30d)} />
        <Stat label="Active customers" value={formatNumber(k.active_customers_30d)} />
        <Stat label="Active providers" value={formatNumber(k.active_providers)} />
      </div>
      <div className="flex flex-wrap gap-2">
        {attention.map((a) => (
          <Link
            key={a.label}
            href={a.href}
            className={cn(
              "inline-flex items-center gap-2 rounded-full border px-3 py-1.5 text-sm transition-colors hover:border-ink",
              a.value > 0 ? "border-tangerine/50 bg-tangerine-soft/40" : "border-line bg-paper-3",
            )}
          >
            {a.label}
            <span className="font-mono text-xs tabular">{formatNumber(a.value)}</span>
          </Link>
        ))}
      </div>
      <div className="grid gap-4 xl:grid-cols-[1.6fr_1fr]">
        <Panel title="Gross merchandise value" eyebrow="Daily · BDT">
          {gmvSeries.length ? (
            <TimeSeriesChart
              data={gmvSeries.map((p) => ({ x: p.date, y: p.cents }))}
              valueLabel="GMV"
              formatValue={(v) => formatMoneyCompact(v)}
              formatX={day}
              caption="Daily gross merchandise value over the last 30 days"
            />
          ) : (
            <p className="text-sm text-muted">No paid bookings in this window.</p>
          )}
        </Panel>
        <Panel title="Bookings by status" eyebrow="Last 30 days">
          <BarList items={byStatus.map((s) => ({ label: statusLabel(s.status), value: s.count }))} formatValue={(v) => formatNumber(v)} />
        </Panel>
      </div>
      <div className="grid gap-4 xl:grid-cols-2">
        <Panel title="Top categories" eyebrow="By bookings" bodyClassName="p-0">
          <DataTable
            className="rounded-none border-0"
            caption="Top categories by bookings"
            columns={[
              { key: "name", header: "Category", cell: (r) => r.name },
              { key: "bookings", header: "Bookings", align: "right", mono: true, cell: (r) => formatNumber(r.bookings) },
              { key: "gmv", header: "GMV", align: "right", mono: true, cell: (r) => formatMoney(r.gmv_cents) },
            ]}
            rows={topCategories}
            rowKey={(r) => r.name}
            empty={<p className="p-5 text-sm text-muted">No category activity yet.</p>}
          />
        </Panel>
        <Panel title="Sign-ups" eyebrow="Customers vs providers">
          <DualSeriesChart
            data={signups.map((s) => ({ x: s.date, a: s.customers, b: s.providers }))}
            labels={["Customers", "Providers"]}
            formatX={day}
            caption="Daily sign-ups of customers and providers"
          />
        </Panel>
      </div>
    </div>
  );
}

/**
 * Shape served by GET /admin/forecast. The backtest compares Holt's damped trend
 * with a 4-week moving average on held-out weeks using WAPE (Σ|error| / Σ|actual|).
 */
type ForecastBacktest = {
  metric: string;
  holdout_weeks: number;
  error: number;
  baseline: string;
  baseline_error: number;
  beats_baseline: boolean;
};
type PlatformForecast = Omit<AdminForecast, "forecast" | "by_category"> & {
  forecast: Omit<AdminForecast["forecast"], "backtest"> & { backtest?: ForecastBacktest | null };
  by_category: { category: string; next_week_bookings: number; lower: number; upper: number }[];
};

function ForecastBody({ f }: { f: PlatformForecast }) {
  const data: ForecastDatum[] = [
    ...(f.history ?? []).map((h) => ({ x: h.week_start, actual: h.bookings, predicted: null, band: null })),
    ...(f.forecast.points ?? []).map((p) => ({ x: p.week_start, actual: null, predicted: p.bookings, band: [p.lower, p.upper] as [number, number] })),
  ];
  const bt = f.forecast.backtest;
  return (
    <div className="grid gap-4 xl:grid-cols-[1.6fr_1fr]">
      <Panel
        title="Weekly bookings — actual vs predicted"
        eyebrow={`Method: ${f.forecast.method}`}
        actions={<Badge tone="tangerine">Predicted · {f.forecast.horizon_weeks} weeks</Badge>}
      >
        <ForecastChart data={data} valueLabel="Bookings" formatValue={(v) => formatNumber(v, 1)} formatX={day} caption="Weekly platform bookings: actual history and predicted weeks with confidence band" />
        {bt ? (
          <p className="mt-3 flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-muted">
            <span>
              Backtest on the last {bt.holdout_weeks} weeks — error ({bt.metric.toUpperCase()}){" "}
              <span className="font-mono text-ink">{(bt.error * 100).toFixed(1)}%</span> vs{" "}
              <span className="font-mono text-ink">{(bt.baseline_error * 100).toFixed(1)}%</span> for the {bt.baseline.replace(/_/g, " ")} baseline. Lower is better.
            </span>
            <Badge tone={bt.beats_baseline ? "jade" : "ochre"}>{bt.beats_baseline ? "Beats baseline" : "Does not beat baseline"}</Badge>
          </p>
        ) : (
          <p className="mt-3 text-xs text-muted">Not enough history yet to backtest this forecast.</p>
        )}
      </Panel>
      <Panel title="Next week by category" eyebrow="Predicted bookings" bodyClassName="p-0">
        <DataTable
          className="rounded-none border-0"
          caption="Predicted bookings next week per category"
          columns={[
            { key: "category", header: "Category", cell: (r) => r.category },
            {
              key: "pred",
              header: "Predicted",
              align: "right",
              cell: (r) => (
                <span className="inline-flex items-center gap-2">
                  <span className="font-mono tabular">{formatNumber(r.next_week_bookings, 1)}</span>
                  <Badge tone="tangerine">Predicted</Badge>
                </span>
              ),
            },
            {
              key: "range",
              header: "Likely range",
              align: "right",
              mono: true,
              hideOnMobile: true,
              cell: (r) => (
                <span className="text-xs text-muted">
                  {formatNumber(r.lower, 1)}–{formatNumber(r.upper, 1)}
                </span>
              ),
            },
          ]}
          rows={f.by_category ?? []}
          rowKey={(r) => r.category}
          empty={<p className="p-5 text-sm text-muted">No category forecast available.</p>}
        />
      </Panel>
    </div>
  );
}
