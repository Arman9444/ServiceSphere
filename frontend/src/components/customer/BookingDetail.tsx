"use client";

import { useQuery } from "@tanstack/react-query";
import { AnimatePresence, motion } from "motion/react";
import { ArrowLeft, CalendarClock, CheckCircle2, Clock, MapPin, MessageSquareText, RotateCcw, Store } from "lucide-react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useEffect, useState } from "react";
import { api, isApiError } from "@/lib/api/client";
import type { Booking, BookingHistoryEntry } from "@/lib/api/types";
import { formatDate, formatDuration, formatMoney, formatRelative, formatTimeRange, tzLabel } from "@/lib/format";
import { BookingActions } from "@/components/booking/BookingActions";
import { StatusBadge } from "@/components/booking/Status";
import { BookingTimeline } from "@/components/booking/Timeline";
import { Button, ButtonLink } from "@/components/ui/Button";
import { DefinitionList, Panel } from "@/components/ui/Card";
import { OrbitLoader } from "@/components/ui/OrbitLoader";
import { EmptyState, ErrorState, Skeleton, SkeletonRows } from "@/components/ui/States";
import { DisputeDialog, InvoicePanel, PayPanel, RescheduleDialog, ReviewPanel } from "./BookingExtras";
import { awaitingPayment } from "./util";

const POLL_MS = 1500;
const POLL_LIMIT_MS = 40_000;
const RESCHEDULABLE = new Set(["pending", "accepted", "confirmed"]);

function PaymentReturnBanner({ booking, outcome, timedOut, onDismiss }: { booking: Booking; outcome: "success" | "failed"; timedOut: boolean; onDismiss: () => void }) {
  const confirmed = booking.status === "confirmed" || booking.payment_status === "succeeded";
  let tone = "border-line bg-paper-2/70";
  let body: React.ReactNode;
  if (outcome === "failed") {
    tone = "border-brick/30 bg-brick-soft/60";
    body = (
      <p>
        <strong className="font-semibold">The sandbox payment failed.</strong> Nothing was charged. You can try again below.
      </p>
    );
  } else if (confirmed) {
    tone = "border-jade/30 bg-jade-soft/70";
    body = (
      <p className="flex items-center gap-2">
        <CheckCircle2 size={18} className="shrink-0 text-jade" aria-hidden />
        <span>
          <strong className="font-semibold">Payment received — your booking is confirmed.</strong> The slot is locked in.
        </span>
      </p>
    );
  } else if (timedOut) {
    body = (
      <p>
        <strong className="font-semibold">Still processing.</strong> The gateway hasn’t confirmed yet. This page will show the new status when you refresh — you won’t be charged twice.
      </p>
    );
  } else {
    body = (
      <p className="flex items-center gap-3">
        <OrbitLoader size={18} />
        <span>
          <strong className="font-semibold">Confirming your payment…</strong> Waiting for the gateway’s signed confirmation (usually 1–3 seconds).
        </span>
      </p>
    );
  }
  return (
    <div role="status" aria-live="polite" className={`mb-5 flex items-start justify-between gap-3 rounded-[var(--radius-card)] border px-4 py-3 text-sm ${tone}`}>
      {body}
      {(confirmed || timedOut || outcome === "failed") && (
        <button type="button" onClick={onDismiss} className="shrink-0 text-xs font-medium text-muted underline underline-offset-4 hover:text-ink">
          Dismiss
        </button>
      )}
    </div>
  );
}

export function BookingDetail({ id }: { id: string }) {
  const router = useRouter();
  const pathname = usePathname();
  const params = useSearchParams();
  const paymentParam = params.get("payment");
  const outcome = paymentParam === "success" || paymentParam === "failed" ? paymentParam : null;
  const [timedOut, setTimedOut] = useState(false);
  const [reschedule, setReschedule] = useState(false);
  const [dispute, setDispute] = useState(false);

  const q = useQuery({
    queryKey: ["booking", id],
    queryFn: async () => (await api.get<Booking>(`/bookings/${id}`)).data,
    // After the sandbox checkout, poll until the webhook confirms the booking.
    refetchInterval: (query) => {
      const b = query.state.data;
      if (outcome !== "success" || timedOut || !b) return false;
      return b.status === "confirmed" || b.payment_status === "succeeded" ? false : POLL_MS;
    },
  });
  const booking = q.data;

  useEffect(() => {
    if (outcome !== "success") return;
    const t = setTimeout(() => setTimedOut(true), POLL_LIMIT_MS);
    return () => clearTimeout(t);
  }, [outcome]);

  const history = useQuery({
    queryKey: ["booking", id, "history", booking?.status ?? ""],
    queryFn: async () => (await api.get<BookingHistoryEntry[]>(`/bookings/${id}/history`)).data ?? [],
    enabled: Boolean(booking),
  });

  const dismissBanner = () => router.replace(pathname, { scroll: false });

  if (q.isPending) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-10 w-2/3" />
        <Skeleton className="h-40" />
        <SkeletonRows rows={3} />
      </div>
    );
  }
  if (q.isError) {
    if (isApiError(q.error) && q.error.status === 404) {
      return (
        <EmptyState
          title="Booking not found"
          description="It may belong to another account, or the link is incomplete."
          action={<ButtonLink href="/bookings">Back to bookings</ButtonLink>}
        />
      );
    }
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  if (!booking) return null;

  const tz = booking.timezone;
  const durationMin = Math.round((new Date(booking.ends_at).getTime() - new Date(booking.starts_at).getTime()) / 60000);
  const showPay = awaitingPayment(booking);
  const canDispute = booking.allowed_actions?.includes("disputed");
  const showReview = booking.status === "completed" && !booking.has_review;

  return (
    <div>
      <Link href="/bookings" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
        <ArrowLeft size={15} aria-hidden /> All bookings
      </Link>

      {outcome && <PaymentReturnBanner booking={booking} outcome={outcome} timedOut={timedOut} onDismiss={dismissBanner} />}

      <header className="mb-6 border-b border-line pb-5">
        <div className="flex flex-wrap items-center gap-2">
          <StatusBadge status={booking.status} />
          <span className="font-mono text-xs tracking-wider text-muted">{booking.reference}</span>
          <span className="text-xs text-muted">· booked {formatRelative(booking.created_at)}</span>
        </div>
        <h1 className="mt-3 font-display text-[2.2rem] leading-[1.05] sm:text-[2.7rem]">{booking.service_title}</h1>
        <p className="mt-1 text-muted">
          {booking.category_name} · with <span className="text-ink">{booking.provider_name}</span>
        </p>
      </header>

      <div className="grid gap-6 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
        <div className="min-w-0 space-y-5">
          <AnimatePresence initial={false}>
            {showPay && (
              <motion.div initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0 }}>
                <PayPanel booking={booking} failed={outcome === "failed"} />
              </motion.div>
            )}
          </AnimatePresence>

          <Panel eyebrow="When & where" title={formatDate(booking.starts_at, tz)}>
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="flex gap-3">
                <Clock size={18} className="mt-0.5 shrink-0 text-jade" aria-hidden />
                <div>
                  <p className="font-mono text-lg tabular">{formatTimeRange(booking.starts_at, booking.ends_at, tz)}</p>
                  <p className="text-xs text-muted">
                    {tzLabel(tz)} · {formatDuration(durationMin)}
                  </p>
                </div>
              </div>
              <div className="flex gap-3">
                <MapPin size={18} className="mt-0.5 shrink-0 text-jade" aria-hidden />
                <div>
                  <p className="text-sm">{booking.address || "No address given"}</p>
                  <p className="text-xs text-muted">Service address</p>
                </div>
              </div>
            </div>
            {booking.customer_notes && (
              <div className="mt-4 rounded-xl bg-paper-2/60 px-4 py-3">
                <p className="eyebrow">Your notes</p>
                <p className="mt-1 text-sm">{booking.customer_notes}</p>
              </div>
            )}
            {booking.cancellation_reason && (
              <div className="mt-4 rounded-xl border border-line px-4 py-3">
                <p className="eyebrow">Cancellation reason</p>
                <p className="mt-1 text-sm">“{booking.cancellation_reason}”</p>
              </div>
            )}

            <div className="mt-5 flex flex-wrap items-center gap-2 border-t border-line pt-4">
              <BookingActions booking={booking} role="customer" onDispute={() => setDispute(true)} />
              {RESCHEDULABLE.has(booking.status) && (
                <Button variant="ghost" icon={<CalendarClock size={16} />} onClick={() => setReschedule(true)}>
                  Reschedule
                </Button>
              )}
              <ButtonLink href={`/services/${booking.service_id}`} variant="ghost" icon={<RotateCcw size={15} />}>
                Book again
              </ButtonLink>
              <ButtonLink href={`/support?booking=${booking.id}`} variant="ghost" icon={<MessageSquareText size={15} />}>
                Get help
              </ButtonLink>
            </div>
          </Panel>

          {showReview && <ReviewPanel booking={booking} />}
          <InvoicePanel booking={booking} />
        </div>

        <aside className="min-w-0 space-y-5">
          <Panel eyebrow="Price" title={<span className="font-mono text-2xl tabular">{formatMoney(booking.price_cents, booking.currency)}</span>}>
            <DefinitionList
              items={[
                { label: "Service price", value: <span className="font-mono tabular">{formatMoney(booking.price_cents, booking.currency)}</span> },
                {
                  label: "Payment",
                  value: (booking.payment_status ?? (booking.status === "pending" ? "after acceptance" : "not paid")).replace(/_/g, " "),
                },
                { label: "Booked via", value: booking.source },
              ]}
            />
            {booking.status === "pending" && (
              <p className="mt-3 text-xs text-muted">You pay nothing until {booking.provider_name} accepts. Then you’ll get a notification to pay and confirm the slot.</p>
            )}
          </Panel>

          <Panel eyebrow="Status history" title="Timeline">
            {history.isPending ? <SkeletonRows rows={3} /> : history.isError ? <ErrorState error={history.error} /> : <BookingTimeline entries={history.data ?? []} timezone={tz} />}
          </Panel>

          <Panel eyebrow="Provider" title={booking.provider_name}>
            <p className="flex items-center gap-2 text-sm text-muted">
              <Store size={15} aria-hidden /> {booking.category_name}
            </p>
            <ButtonLink href={`/services/${booking.service_id}`} variant="outline" size="sm" className="mt-3">
              View service
            </ButtonLink>
          </Panel>
        </aside>
      </div>

      <RescheduleDialog booking={booking} open={reschedule} onClose={() => setReschedule(false)} />
      {canDispute && <DisputeDialog booking={booking} open={dispute} onClose={() => setDispute(false)} />}
    </div>
  );
}
