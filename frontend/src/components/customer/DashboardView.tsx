"use client";

import { useQuery } from "@tanstack/react-query";
import { motion, useReducedMotion } from "motion/react";
import { ArrowRight, Bot, CreditCard, Search, Star } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import type { Booking, CustomerDashboard, Payment } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { dateKeyInTz, formatDateTime, formatMoney, formatMoneyCompact, formatMonth } from "@/lib/format";
import { BookingRow } from "@/components/booking/BookingRow";
import { BarList, MiniBars } from "@/components/charts/Charts";
import { Badge } from "@/components/ui/Badge";
import { Button, ButtonLink } from "@/components/ui/Button";
import { PageHeader, Panel, Stat } from "@/components/ui/Card";
import { EmptyState, ErrorState, Skeleton, SkeletonRows } from "@/components/ui/States";
import { awaitingPayment, greeting } from "./util";

interface DashData {
  source: "api" | "computed";
  counts: { upcoming: number; completed: number; cancelled: number; total: number };
  upcoming: Booking[];
  spendTotal: number;
  spendByMonth: { month: string; cents: number }[];
  topCategories: { name: string; count: number }[];
  topCategoriesNote?: string;
  pendingReviews: Booking[];
}

const UPCOMING = "pending,accepted,confirmed,in_progress";

async function total(status: string): Promise<number> {
  const res = await api.get<Booking[]>("/bookings", { status, page_size: 1 });
  return Number(res.meta?.total ?? res.data?.length ?? 0);
}

/** Pulls every payment page (100 per page, capped) to sum real spend. */
async function allPayments(): Promise<Payment[]> {
  const out: Payment[] = [];
  for (let page = 1; page <= 5; page++) {
    const res = await api.get<Payment[]>("/payments", { page, page_size: 100 });
    out.push(...(res.data ?? []));
    const t = Number(res.meta?.total ?? 0);
    if (out.length >= t || !res.data?.length) break;
  }
  return out;
}

function lastMonths(n: number): string[] {
  const key = dateKeyInTz(new Date()).slice(0, 7);
  const [y, m] = key.split("-").map(Number);
  return Array.from({ length: n }, (_, i) => {
    const d = new Date(Date.UTC(y, m - 1 - (n - 1 - i), 1));
    return d.toISOString().slice(0, 7);
  });
}

/** Fallback when GET /me/dashboard is not on this server: computed from live endpoints only. */
async function computeDashboard(): Promise<DashData> {
  const nowIso = new Date().toISOString();
  const [upcomingRes, upcomingTotal, completed, cancelled, all, payments, completedList] = await Promise.all([
    api.get<Booking[]>("/bookings", { status: UPCOMING, from: nowIso, page_size: 5 }),
    total(UPCOMING),
    total("completed"),
    total("cancelled,rejected,expired"),
    total(""),
    allPayments(),
    api.get<Booking[]>("/bookings", { status: "completed", page_size: 100 }),
  ]);
  const paid = payments.filter((p) => ["succeeded", "refunded", "partially_refunded"].includes(p.status));
  const spendTotal = paid.reduce((s, p) => s + p.amount_cents - (p.refunded_cents ?? 0), 0);
  const byMonth = new Map<string, number>();
  for (const p of paid) {
    if (!p.paid_at) continue;
    const m = dateKeyInTz(p.paid_at).slice(0, 7);
    byMonth.set(m, (byMonth.get(m) ?? 0) + p.amount_cents - (p.refunded_cents ?? 0));
  }
  const spendByMonth = lastMonths(6).map((month) => ({ month, cents: byMonth.get(month) ?? 0 }));
  const completedBookings = completedList.data ?? [];
  const cats = new Map<string, number>();
  for (const b of completedBookings) cats.set(b.category_name, (cats.get(b.category_name) ?? 0) + 1);
  const topCategories = [...cats.entries()]
    .map(([name, count]) => ({ name, count }))
    .sort((a, b) => b.count - a.count)
    .slice(0, 5);
  return {
    source: "computed",
    counts: { upcoming: upcomingTotal, completed, cancelled, total: all },
    upcoming: upcomingRes.data ?? [],
    spendTotal,
    spendByMonth,
    topCategories,
    topCategoriesNote: completedBookings.length ? `From your ${completedBookings.length} most recent completed bookings` : undefined,
    pendingReviews: completedBookings.filter((b) => !b.has_review).slice(0, 4),
  };
}

async function loadDashboard(): Promise<DashData> {
  try {
    const d = (await api.get<CustomerDashboard>("/me/dashboard")).data;
    return {
      source: "api",
      counts: d.counts,
      upcoming: d.upcoming ?? [],
      spendTotal: d.spend_cents_total,
      spendByMonth: d.spend_by_month ?? [],
      topCategories: d.top_categories ?? [],
      pendingReviews: d.pending_reviews ?? [],
    };
  } catch (e) {
    if (isNotImplemented(e)) return computeDashboard();
    throw e;
  }
}

function ProblemBox() {
  const router = useRouter();
  const [q, setQ] = useState("");
  const reduce = useReducedMotion();
  return (
    <motion.section
      initial={reduce ? false : { opacity: 0, y: 8 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.35 }}
      className="on-ink relative overflow-hidden rounded-[var(--radius-card)] bg-ink px-5 py-6 text-paper sm:px-7"
      aria-labelledby="problem-title"
    >
      <svg aria-hidden viewBox="0 0 400 160" className="pointer-events-none absolute -right-16 -top-6 h-48 w-[420px] opacity-40">
        <ellipse cx="200" cy="80" rx="180" ry="46" fill="none" stroke="#F4F1EA" strokeOpacity="0.25" transform="rotate(-12 200 80)" />
        <ellipse cx="200" cy="80" rx="160" ry="56" fill="none" stroke="#4fb58f" strokeOpacity="0.4" transform="rotate(18 200 80)" />
        <circle cx="352" cy="46" r="5" fill="#FF6B35" />
      </svg>
      <p className="font-mono text-[11px] uppercase tracking-[0.14em] text-paper/55">Describe your problem</p>
      <h2 id="problem-title" className="mt-2 max-w-xl font-display text-[1.9rem] leading-tight">
        Tell us what&apos;s wrong — <em className="text-tangerine">we&apos;ll find who can fix it.</em>
      </h2>
      <form
        className="relative mt-4 flex flex-col gap-2 sm:flex-row"
        onSubmit={(e) => {
          e.preventDefault();
          const v = q.trim();
          router.push(v ? `/assistant?q=${encodeURIComponent(v)}` : "/assistant");
        }}
      >
        <label htmlFor="problem" className="sr-only">
          Describe your problem
        </label>
        <input
          id="problem"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="e.g. AC is noisy and not cooling, need someone tomorrow"
          className="h-11 w-full rounded-xl border border-paper/15 bg-ink-2 px-3.5 text-[15px] text-paper placeholder:text-paper/40 hover:border-paper/30 focus:border-tangerine focus:outline-none focus:ring-2 focus:ring-tangerine/30"
        />
        <div className="flex gap-2">
          <Button type="submit" variant="signal" icon={<Bot size={16} />} className="flex-1 sm:flex-none">
            Ask the assistant
          </Button>
          <Link
            href={q.trim() ? `/services?q=${encodeURIComponent(q.trim())}` : "/services"}
            className="inline-flex h-10 flex-1 items-center justify-center gap-2 whitespace-nowrap rounded-full border border-paper/40 px-5 text-sm font-medium text-paper transition-colors hover:bg-paper hover:text-ink sm:flex-none"
          >
            <Search size={15} aria-hidden /> Search
          </Link>
        </div>
      </form>
    </motion.section>
  );
}

function AwaitingPayment() {
  const q = useQuery({
    queryKey: ["bookings", "awaiting-payment"],
    queryFn: async () => (await api.get<Booking[]>("/bookings", { status: "accepted", page_size: 5 })).data ?? [],
  });
  const list = (q.data ?? []).filter(awaitingPayment);
  if (!list.length) return null;
  return (
    <section aria-label="Bookings awaiting payment" className="space-y-2">
      {list.map((b) => (
        <div key={b.id} className="flex flex-wrap items-center justify-between gap-3 rounded-[var(--radius-card)] border border-tangerine/40 bg-tangerine-soft/60 px-4 py-3">
          <div className="flex min-w-0 items-start gap-3">
            <CreditCard size={18} className="mt-0.5 shrink-0 text-tangerine-ink" aria-hidden />
            <div className="min-w-0">
              <p className="text-sm font-medium">
                {b.provider_name} accepted <span className="font-semibold">{b.service_title}</span> — pay to lock in your slot
              </p>
              <p className="text-xs text-ink/70">
                <span className="font-mono">{b.reference}</span> · {formatDateTime(b.starts_at, b.timezone)} · {formatMoney(b.price_cents, b.currency)}
              </p>
            </div>
          </div>
          <ButtonLink href={`/bookings/${b.id}`} size="sm" variant="ink">
            Pay now
          </ButtonLink>
        </div>
      ))}
    </section>
  );
}

export function DashboardView() {
  const { user } = useSession();
  const [hello] = useState(() => greeting());
  const q = useQuery({ queryKey: ["dashboard", "customer"], queryFn: loadDashboard });
  const d = q.data;

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow="01 — Overview"
        title={
          <>
            {hello}, <em>{user?.full_name.split(" ")[0] ?? "there"}</em>
          </>
        }
        description="Your bookings, payments and what needs your attention."
        actions={
          d?.source === "computed" ? (
            <Badge tone="outline" mono>
              Computed from your bookings and payments
            </Badge>
          ) : null
        }
      />

      <ProblemBox />
      <AwaitingPayment />

      {q.isError ? (
        <ErrorState error={q.error} retry={() => void q.refetch()} />
      ) : (
        <>
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            {!d ? (
              Array.from({ length: 4 }).map((_, i) => <Skeleton key={i} className="h-[104px]" />)
            ) : (
              <>
                <Stat label="Upcoming" value={d.counts.upcoming} tone="tangerine" hint="Pending, accepted, confirmed or in progress" />
                <Stat label="Completed" value={d.counts.completed} tone="jade" />
                <Stat label="Cancelled" value={d.counts.cancelled} hint="Incl. rejected & expired" />
                <Stat label="Total spent" value={formatMoney(d.spendTotal)} tone="ochre" hint={`${d.counts.total} bookings overall`} />
              </>
            )}
          </div>

          <div className="grid gap-5 lg:grid-cols-[1.25fr_1fr]">
            <Panel
              eyebrow="02 — Next up"
              title="Upcoming bookings"
              actions={
                <Link href="/bookings?tab=upcoming" className="inline-flex items-center gap-1 text-sm font-medium text-jade hover:underline">
                  All upcoming <ArrowRight size={14} aria-hidden />
                </Link>
              }
              bodyClassName="p-2"
            >
              {!d ? (
                <SkeletonRows rows={3} className="p-3" />
              ) : d.upcoming.length ? (
                <ul>
                  {d.upcoming.map((b) => (
                    <li key={b.id}>
                      <BookingRow booking={b} href={`/bookings/${b.id}`} />
                    </li>
                  ))}
                </ul>
              ) : (
                <EmptyState
                  className="m-3 border-none"
                  title="Nothing scheduled"
                  description="When you book a service it will appear here with its live status."
                  action={<ButtonLink href="/services">Find a service</ButtonLink>}
                />
              )}
            </Panel>

            <Panel eyebrow="03 — Spend" title="Spend by month">
              {!d ? (
                <Skeleton className="h-[200px]" />
              ) : d.spendByMonth.some((m) => m.cents > 0) ? (
                <MiniBars
                  caption="Amount paid per month, net of refunds"
                  data={d.spendByMonth.map((m) => ({ x: formatMonth(m.month).split(" ")[0], y: m.cents }))}
                  formatValue={(v) => formatMoneyCompact(v)}
                />
              ) : (
                <p className="py-10 text-center text-sm text-muted">No payments in the last {d.spendByMonth.length || 6} months.</p>
              )}
              {d?.source === "computed" && <p className="mt-2 text-xs text-muted">Net of refunds, from your payment history (paid date, Dhaka time).</p>}
            </Panel>
          </div>

          <div className="grid gap-5 lg:grid-cols-2">
            <Panel eyebrow="04 — Habits" title="What you book most">
              {!d ? (
                <SkeletonRows rows={3} />
              ) : d.topCategories.length ? (
                <>
                  <BarList items={d.topCategories.map((c) => ({ label: c.name, value: c.count }))} formatValue={(v) => `${v}×`} />
                  {d.topCategoriesNote && <p className="mt-3 text-xs text-muted">{d.topCategoriesNote}.</p>}
                </>
              ) : (
                <p className="py-6 text-sm text-muted">Complete a booking to see your categories here.</p>
              )}
            </Panel>
            <Panel eyebrow="05 — Your voice" title="Waiting for your review" bodyClassName="p-2">
              {!d ? (
                <SkeletonRows rows={2} className="p-3" />
              ) : d.pendingReviews.length ? (
                <ul>
                  {d.pendingReviews.map((b) => (
                    <li key={b.id} className="flex items-center justify-between gap-3 rounded-xl px-3 py-3 hover:bg-paper-2/50">
                      <div className="min-w-0">
                        <p className="truncate text-sm font-medium">{b.service_title}</p>
                        <p className="truncate text-xs text-muted">
                          {b.provider_name} · {formatDateTime(b.starts_at, b.timezone)}
                        </p>
                      </div>
                      <ButtonLink href={`/bookings/${b.id}#review`} size="sm" variant="soft" icon={<Star size={14} />}>
                        Review
                      </ButtonLink>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="px-3 py-6 text-sm text-muted">You&apos;re all caught up — no completed bookings without a review.</p>
              )}
            </Panel>
          </div>
        </>
      )}
    </div>
  );
}
