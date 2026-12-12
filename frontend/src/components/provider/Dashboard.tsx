"use client";

import { useQuery } from "@tanstack/react-query";
import { motion } from "motion/react";
import { ArrowRight, BadgeCheck, CalendarClock, MapPin, ShieldAlert } from "lucide-react";
import Link from "next/link";
import { api, isNotImplemented } from "@/lib/api/client";
import type { Booking, Earnings, ProviderDashboard } from "@/lib/api/types";
import {
  formatDate,
  formatMoney,
  formatMoneyCompact,
  formatPercent,
  formatShortDate,
  formatTimeRange,
  tzLabel,
  WEEKDAYS_SHORT,
} from "@/lib/format";
import { BookingActions } from "@/components/booking/BookingActions";
import { BookingRow } from "@/components/booking/BookingRow";
import { BarList, TimeSeriesChart } from "@/components/charts/Charts";
import { ButtonLink } from "@/components/ui/Button";
import { PageHeader, Panel, Stat } from "@/components/ui/Card";
import { EmptyState, ErrorState, FeatureUnavailable, Skeleton, SkeletonRows } from "@/components/ui/States";
import { Mono } from "@/components/ui/Misc";
import { useProviderProfile } from "./shared";
import { cn } from "@/lib/cn";

function greeting(): string {
  const h = Number(new Intl.DateTimeFormat("en-GB", { hour: "2-digit", hour12: false, timeZone: "Asia/Dhaka" }).format(new Date()));
  if (h < 12) return "Good morning";
  if (h < 17) return "Good afternoon";
  return "Good evening";
}

export function VerificationBanner({ status }: { status: string }) {
  if (status === "approved") return null;
  const pending = status === "pending";
  const rejected = status === "rejected";
  return (
    <div
      role="status"
      className={cn(
        "mb-6 flex flex-wrap items-start justify-between gap-4 rounded-[var(--radius-card)] border px-5 py-4",
        rejected ? "border-brick/30 bg-brick-soft/60" : "border-ochre/40 bg-ochre-soft/60",
      )}
    >
      <div className="flex items-start gap-3">
        <ShieldAlert size={20} className={rejected ? "mt-0.5 text-brick" : "mt-0.5 text-ochre-ink"} aria-hidden />
        <div>
          <p className="font-medium text-ink">
            {pending ? "Verification under review" : rejected ? "Verification was not approved" : "Verify your business to go live"}
          </p>
          <p className="mt-0.5 max-w-xl text-sm text-ink/75">
            {pending
              ? "An administrator is reviewing your documents. Until you are approved, your services stay hidden from search and cannot be booked."
              : rejected
                ? "Check the reviewer’s note on your documents and upload a corrected file. Your services stay hidden until approval."
                : "Upload an ID or trade licence. Until an administrator approves you, your services stay hidden from search and cannot be booked."}
          </p>
        </div>
      </div>
      <ButtonLink href="/provider/verification" size="sm" variant={rejected ? "danger" : "ink"}>
        {pending ? "View documents" : "Upload documents"}
      </ButtonLink>
    </div>
  );
}

function RequestCard({ booking, tz }: { booking: Booking; tz: string }) {
  return (
    <motion.li layout initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0 }} className="rounded-xl border border-line bg-paper px-4 py-3.5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <Link href={`/provider/bookings/${booking.id}`} className="font-medium text-ink hover:text-jade">
            {booking.service_title}
          </Link>
          <p className="mt-0.5 text-sm text-muted">
            {booking.customer_name} · <Mono className="text-ink">{formatMoney(booking.price_cents, booking.currency)}</Mono>
          </p>
          <p className="mt-1.5 inline-flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
            <CalendarClock size={14} className="text-jade" aria-hidden />
            <span>{formatDate(booking.starts_at, tz)}</span>
            <span className="font-mono text-[13px]">{formatTimeRange(booking.starts_at, booking.ends_at, tz)}</span>
          </p>
          {booking.address && (
            <p className="mt-1 inline-flex items-start gap-1.5 text-[13px] text-muted">
              <MapPin size={13} className="mt-0.5 shrink-0" aria-hidden /> {booking.address}
            </p>
          )}
          {booking.customer_notes && <p className="mt-1.5 border-l-2 border-line-strong pl-2.5 text-[13px] text-ink/80">“{booking.customer_notes}”</p>}
        </div>
        <Mono className="text-[11px] text-muted">{booking.reference}</Mono>
      </div>
      <div className="mt-3">
        <BookingActions booking={booking} role="provider" size="sm" />
      </div>
    </motion.li>
  );
}

function PeakHours({ data }: { data: ProviderDashboard["peak_hours"] }) {
  if (!data.length) return <p className="text-sm text-muted">Not enough bookings yet to show busy hours.</p>;
  const hours = data.map((d) => d.hour);
  const minH = Math.max(0, Math.min(8, ...hours));
  const maxH = Math.min(23, Math.max(20, ...hours));
  const cols = Array.from({ length: maxH - minH + 1 }, (_, i) => minH + i);
  const max = Math.max(1, ...data.map((d) => d.count));
  const lookup = new Map(data.map((d) => [`${d.weekday}-${d.hour}`, d.count]));
  return (
    <div className="overflow-x-auto">
      <table className="border-separate border-spacing-[3px]" aria-label="Bookings by weekday and hour">
        <thead>
          <tr>
            <th className="w-10" />
            {cols.map((h) => (
              <th key={h} scope="col" className="w-6 font-mono text-[9.5px] font-normal text-muted">
                {h % 3 === 0 ? h : ""}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {WEEKDAYS_SHORT.map((wd, w) => (
            <tr key={wd}>
              <th scope="row" className="pr-1 text-left font-mono text-[10.5px] font-normal text-muted">
                {wd}
              </th>
              {cols.map((h) => {
                const c = lookup.get(`${w}-${h}`) ?? 0;
                return (
                  <td
                    key={h}
                    title={`${wd} ${String(h).padStart(2, "0")}:00 — ${c} booking${c === 1 ? "" : "s"}`}
                    aria-label={`${wd} ${h}:00, ${c} bookings`}
                    className="h-5 w-6 rounded-[4px]"
                    style={{ background: c ? `rgba(30, 132, 103, ${0.15 + 0.85 * (c / max)})` : "var(--color-paper-2)" }}
                  />
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
      <p className="mt-2 text-xs text-muted">Darker cells = more bookings starting in that hour over the last 90 days (your business time zone).</p>
    </div>
  );
}

function DashboardAnalytics() {
  const q = useQuery({
    queryKey: ["dashboard", "provider"],
    queryFn: async () => (await api.get<ProviderDashboard>("/provider/dashboard")).data,
  });
  if (q.isPending) {
    return (
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        {Array.from({ length: 4 }).map((_, i) => (
          <Skeleton key={i} className="h-[104px]" />
        ))}
      </div>
    );
  }
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable compact feature="Performance KPIs and revenue charts" endpoint="GET /api/v1/provider/dashboard" />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const d = {
    ...q.data,
    revenue_series: q.data.revenue_series ?? [],
    top_services: q.data.top_services ?? [],
    peak_hours: q.data.peak_hours ?? [],
  };
  const k = d.kpis;
  const change = k.revenue_change_pct;
  return (
    <div className="space-y-5">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat
          label="Net earned · 30 days"
          value={formatMoney(k.revenue_cents_30d)}
          tone="jade"
          hint={
            change === null || change === undefined ? undefined : (
              <span className={change >= 0 ? "text-jade" : "text-brick"}>
                {change >= 0 ? "▲" : "▼"} {Math.abs(change).toFixed(1)}% vs previous 30 days
              </span>
            )
          }
        />
        <Stat label="Bookings · 30 days" value={k.bookings_30d} hint={`${k.pending_requests} waiting for you`} tone={k.pending_requests ? "tangerine" : "default"} />
        <Stat label="Completion · 90 days" value={formatPercent(k.completion_rate)} hint={`Cancelled or expired ${formatPercent(k.cancellation_rate)}`} />
        <Stat label="Rating" value={k.rating_avg ? k.rating_avg.toFixed(2) : "New"} hint={`Repeat customers ${formatPercent(k.repeat_customer_rate)}`} tone="ochre" />
      </div>
      <div className="grid gap-5 xl:grid-cols-[1.6fr_1fr]">
        <Panel eyebrow="Actual · after platform fee" title="Daily earnings, last 30 days">
          {d.revenue_series.length ? (
            <TimeSeriesChart
              data={d.revenue_series.map((p) => ({ x: p.date, y: p.cents }))}
              valueLabel="Net earned"
              formatValue={(v) => formatMoneyCompact(v)}
              formatX={(x) => formatShortDate(x)}
              caption="Daily net earnings from completed jobs over the last 30 days (Dhaka dates)"
            />
          ) : (
            <p className="text-sm text-muted">No completed jobs in this period yet.</p>
          )}
        </Panel>
        <Panel eyebrow="Last 90 days" title="Top services">
          {d.top_services.length ? (
            <BarList
              items={d.top_services.map((s) => ({ label: s.title, value: s.bookings, hint: `${formatMoney(s.revenue_cents)} net` }))}
              formatValue={(v) => `${v} booking${v === 1 ? "" : "s"}`}
            />
          ) : (
            <p className="text-sm text-muted">No bookings yet.</p>
          )}
        </Panel>
      </div>
      <Panel eyebrow="When customers book" title="Busy hours">
        <PeakHours data={d.peak_hours} />
      </Panel>
    </div>
  );
}

export function ProviderDashboardView() {
  const profile = useProviderProfile();
  const tz = profile.data?.timezone || "Asia/Dhaka";

  const pending = useQuery({
    queryKey: ["bookings", "provider", "pending"],
    queryFn: () => api.get<Booking[]>("/bookings", { status: "pending", page_size: 10 }),
    refetchInterval: 60_000,
  });
  const upcoming = useQuery({
    queryKey: ["bookings", "provider", "upcoming"],
    queryFn: () => api.get<Booking[]>("/bookings", { status: "accepted,confirmed,in_progress", from: new Date(Date.now() - 6 * 3_600_000).toISOString(), page_size: 8 }),
  });
  const earnings = useQuery({
    queryKey: ["provider", "earnings"],
    queryFn: async () => (await api.get<Earnings>("/provider/earnings")).data,
  });

  const name = profile.data?.business_name;

  return (
    <div>
      <PageHeader
        eyebrow={<span className="font-mono">Workspace · {formatDate(new Date(), tz)}</span>}
        title={
          <>
            {greeting()}
            {name ? (
              <>
                , <em className="italic">{name}</em>
              </>
            ) : null}
          </>
        }
        description={`Requests, schedule and earnings at a glance. Times are shown in ${tzLabel(tz)}.`}
        actions={
          <>
            <ButtonLink href="/provider/availability" variant="outline" size="sm">
              Edit hours
            </ButtonLink>
            <ButtonLink href="/provider/services/new" size="sm">
              New service
            </ButtonLink>
          </>
        }
      />

      {profile.data && <VerificationBanner status={profile.data.verification_status} />}
      {profile.data?.verification_status === "approved" && (
        <p className="-mt-2 mb-5 inline-flex items-center gap-1.5 text-sm text-jade">
          <BadgeCheck size={16} aria-hidden /> Verified business — your active services appear in search.
        </p>
      )}

      <div className="grid gap-5 lg:grid-cols-[1.35fr_1fr]">
        <Panel
          id="requests"
          eyebrow={
            <span className="inline-flex items-center gap-2">
              Needs your answer
              {(pending.data?.meta?.total ?? 0) > 0 && <span className="h-1.5 w-1.5 rounded-full bg-tangerine" aria-hidden />}
            </span>
          }
          title={`Pending requests${pending.data?.meta?.total ? ` · ${pending.data.meta.total}` : ""}`}
          actions={
            <Link href="/provider/bookings?tab=requests" className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline">
              All requests <ArrowRight size={14} aria-hidden />
            </Link>
          }
        >
          {pending.isPending ? (
            <SkeletonRows rows={2} />
          ) : pending.isError ? (
            <ErrorState error={pending.error} retry={() => void pending.refetch()} />
          ) : !pending.data.data.length ? (
            <EmptyState title="No pending requests" description="New booking requests appear here — accept or decline them before they expire." className="py-8" />
          ) : (
            <ul className="space-y-3">
              {pending.data.data.map((b) => (
                <RequestCard key={b.id} booking={b} tz={tz} />
              ))}
            </ul>
          )}
        </Panel>

        <div className="space-y-5">
          <Panel
            eyebrow="Earnings"
            title="Money in"
            actions={
              <Link href="/provider/earnings" className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline">
                Details <ArrowRight size={14} aria-hidden />
              </Link>
            }
          >
            {earnings.isPending ? (
              <Skeleton className="h-24" />
            ) : earnings.isError ? (
              <ErrorState error={earnings.error} retry={() => void earnings.refetch()} />
            ) : (
              <dl className="grid grid-cols-3 gap-3">
                {[
                  { label: "Net earned", value: earnings.data.net_cents, strong: true },
                  { label: "Gross", value: earnings.data.gross_cents },
                  { label: "Pending", value: earnings.data.pending_cents },
                ].map((s) => (
                  <div key={s.label}>
                    <dt className="eyebrow">{s.label}</dt>
                    <dd className={cn("mt-1 font-display leading-none tabular", s.strong ? "text-[1.9rem] text-jade-deep" : "text-2xl")}>
                      {formatMoney(s.value, earnings.data.currency)}
                    </dd>
                  </div>
                ))}
              </dl>
            )}
            <p className="mt-3 text-xs text-muted">Pending = paid bookings not yet completed. Net is after the platform fee and refunds.</p>
          </Panel>

          <Panel
            eyebrow="Next up"
            title="Upcoming jobs"
            bodyClassName="p-2"
            actions={
              <Link href="/provider/bookings?tab=upcoming" className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline">
                Schedule <ArrowRight size={14} aria-hidden />
              </Link>
            }
          >
            {upcoming.isPending ? (
              <div className="p-3">
                <SkeletonRows rows={3} />
              </div>
            ) : upcoming.isError ? (
              <div className="p-3">
                <ErrorState error={upcoming.error} retry={() => void upcoming.refetch()} />
              </div>
            ) : !upcoming.data.data.length ? (
              <p className="px-3 py-6 text-center text-sm text-muted">Nothing scheduled yet.</p>
            ) : (
              <ul>
                {upcoming.data.data.map((b) => (
                  <li key={b.id}>
                    <BookingRow booking={b} href={`/provider/bookings/${b.id}`} perspective="provider" />
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        </div>
      </div>

      <section className="mt-8" aria-labelledby="perf-title">
        <div className="mb-4 flex items-end justify-between gap-3 border-b border-line pb-3">
          <div>
            <p className="eyebrow">Performance</p>
            <h2 id="perf-title" className="font-display text-[1.7rem] leading-tight">
              How the business is doing
            </h2>
          </div>
          <Link href="/provider/analytics" className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline">
            Analytics & forecast <ArrowRight size={14} aria-hidden />
          </Link>
        </div>
        <DashboardAnalytics />
      </section>
    </div>
  );
}
