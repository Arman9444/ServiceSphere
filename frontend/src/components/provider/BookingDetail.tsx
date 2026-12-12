"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, CalendarClock, MapPin, Phone, StickyNote, User } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Booking, BookingHistoryEntry, Dispute } from "@/lib/api/types";
import { formatDate, formatDateTime, formatMoney, formatRelative, formatTimeRange, tzLabel } from "@/lib/format";
import { AdvisoryNotice } from "@/components/ai/AI";
import { BookingActions } from "@/components/booking/BookingActions";
import { StateBadge, StatusBadge } from "@/components/booking/Status";
import { BookingTimeline } from "@/components/booking/Timeline";
import { Button } from "@/components/ui/Button";
import { DefinitionList, Panel } from "@/components/ui/Card";
import { Field, FormError, Textarea } from "@/components/ui/Field";
import { Mono } from "@/components/ui/Misc";
import { ErrorState, FeatureUnavailable, Skeleton, SkeletonRows } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";

const DISPUTE_REASON: Record<string, string> = {
  no_show: "Provider did not show up",
  poor_quality: "Poor quality of work",
  incomplete_work: "Work left incomplete",
  overcharged: "Overcharged",
  damage: "Damage to property",
  other: "Other",
};

function DisputePanel({ booking }: { booking: Booking }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [body, setBody] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const disputes = useQuery({
    queryKey: ["disputes", "provider"],
    queryFn: async () => (await api.get<Dispute[]>("/disputes", { page_size: 100 })).data ?? [],
  });
  const respond = useMutation({
    mutationFn: (id: string) => api.post(`/disputes/${id}/response`, { body: body.trim() }),
    onSuccess: () => {
      toast.success("Response sent", "The admin reviewing the dispute can now read your side.");
      setBody("");
      qc.invalidateQueries({ queryKey: ["disputes"] });
    },
    onError: (e) => setErr(errorMessage(e)),
  });

  if (disputes.isPending) return <Skeleton className="h-40" />;
  if (disputes.isError) {
    if (isNotImplemented(disputes.error)) return <FeatureUnavailable compact feature="Dispute details" endpoint="GET /api/v1/disputes" />;
    return <ErrorState error={disputes.error} retry={() => void disputes.refetch()} />;
  }
  const d = disputes.data.find((x) => x.booking_id === booking.id);
  if (!d) return <p className="text-sm text-muted">No dispute record was found for this booking.</p>;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <StateBadge value={d.status} />
        <span className="text-sm text-muted">opened {formatRelative(d.created_at)}</span>
      </div>
      <DefinitionList
        items={[
          { label: "Reason", value: DISPUTE_REASON[d.reason] ?? d.reason },
          { label: "Amount paid", value: <Mono>{formatMoney(d.amount_paid_cents)}</Mono> },
        ]}
      />
      {d.details && <p className="rounded-xl border border-line bg-paper px-3.5 py-3 text-sm text-ink/85">“{d.details}”</p>}
      {d.resolution_note && (
        <p className="text-sm">
          <span className="font-medium">Admin decision:</span> {d.resolution_note}
        </p>
      )}
      {d.provider_response ? (
        <div>
          <p className="eyebrow mb-1">Your response</p>
          <p className="text-sm text-ink/85">{d.provider_response}</p>
        </div>
      ) : d.status === "open" || d.status === "under_review" ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setErr(null);
            if (body.trim().length < 10) {
              setErr("Please write at least a couple of sentences (10+ characters).");
              return;
            }
            respond.mutate(d.id);
          }}
          className="space-y-3"
        >
          <Field label="Your side of the story" hint="Stick to facts: what was agreed, what happened, any evidence. An administrator decides the outcome.">
            {(p) => <Textarea {...p} value={body} onChange={(e) => setBody(e.target.value)} rows={4} maxLength={2000} />}
          </Field>
          <FormError message={err} />
          <Button type="submit" loading={respond.isPending}>
            Send response
          </Button>
        </form>
      ) : null}
      <AdvisoryNotice>Money decisions on disputes are made by a ServiceSphere administrator, never automatically.</AdvisoryNotice>
    </div>
  );
}

export function ProviderBookingDetail({ id }: { id: string }) {
  const qc = useQueryClient();
  const booking = useQuery({
    queryKey: ["booking", id],
    queryFn: async () => (await api.get<Booking>(`/bookings/${id}`)).data,
  });
  const history = useQuery({
    queryKey: ["booking", id, "history"],
    queryFn: async () => (await api.get<BookingHistoryEntry[]>(`/bookings/${id}/history`)).data ?? [],
  });

  if (booking.isPending) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-10 w-2/3" />
        <SkeletonRows rows={4} />
      </div>
    );
  }
  if (booking.isError) {
    return (
      <div>
        <BackLink />
        <ErrorState error={booking.error} retry={() => void booking.refetch()} title="We couldn't load this booking" />
      </div>
    );
  }
  const b = booking.data;
  const tz = b.timezone || "Asia/Dhaka";
  const net = b.price_cents - b.platform_fee_cents;

  return (
    <div>
      <BackLink />
      <header className="mb-6 flex flex-wrap items-end justify-between gap-4 border-b border-line pb-5">
        <div className="min-w-0">
          <p className="eyebrow mb-2 flex flex-wrap items-center gap-2">
            <Mono>{b.reference}</Mono> · {b.category_name}
          </p>
          <h1 className="font-display text-[2.1rem] leading-[1.05] sm:text-[2.6rem]">{b.service_title}</h1>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <StatusBadge status={b.status} />
            <span className="text-sm text-muted">requested {formatRelative(b.created_at)}</span>
          </div>
        </div>
      </header>

      <div className="grid gap-5 lg:grid-cols-[1.4fr_1fr]">
        <div className="space-y-5">
          <Panel eyebrow="Appointment" title={formatDate(b.starts_at, tz)}>
            <div className="flex flex-wrap items-center gap-3">
              <CalendarClock size={18} className="text-jade" aria-hidden />
              <span className="font-mono text-lg tabular">{formatTimeRange(b.starts_at, b.ends_at, tz)}</span>
              <span className="text-xs text-muted">{tzLabel(tz)}</span>
            </div>
            <div className="mt-5 border-t border-line pt-4">
              <p className="eyebrow mb-3">What you can do now</p>
              {b.allowed_actions?.length ? (
                <BookingActions
                  booking={b}
                  role="provider"
                  onChanged={(nb) => {
                    qc.setQueryData(["booking", id], nb);
                    qc.invalidateQueries({ queryKey: ["booking", id, "history"] });
                  }}
                />
              ) : (
                <p className="text-sm text-muted">
                  {b.status === "accepted"
                    ? "Waiting for the customer to pay. The booking confirms automatically once payment succeeds."
                    : "No further actions for this booking."}
                </p>
              )}
            </div>
          </Panel>

          <Panel eyebrow="Customer" title={b.customer_name}>
            <ul className="space-y-2.5 text-sm">
              <li className="flex items-start gap-2.5">
                <User size={16} className="mt-0.5 text-muted" aria-hidden /> {b.customer_name}
              </li>
              {b.customer_phone && (
                <li className="flex items-start gap-2.5">
                  <Phone size={16} className="mt-0.5 text-muted" aria-hidden />
                  <a href={`tel:${b.customer_phone}`} className="font-mono hover:text-jade">
                    {b.customer_phone}
                  </a>
                </li>
              )}
              <li className="flex items-start gap-2.5">
                <MapPin size={16} className="mt-0.5 text-muted" aria-hidden /> {b.address || <span className="text-muted">No address given (in-store or remote service)</span>}
              </li>
              <li className="flex items-start gap-2.5">
                <StickyNote size={16} className="mt-0.5 text-muted" aria-hidden />
                {b.customer_notes ? <span className="text-ink/85">“{b.customer_notes}”</span> : <span className="text-muted">No notes from the customer</span>}
              </li>
            </ul>
            {b.cancellation_reason && (
              <p className="mt-4 rounded-xl border border-line bg-paper-2/60 px-3.5 py-2.5 text-sm">
                <span className="font-medium">Cancellation reason:</span> {b.cancellation_reason}
              </p>
            )}
          </Panel>

          {b.status === "disputed" && (
            <Panel eyebrow="Dispute" title="The customer reported a problem">
              <DisputePanel booking={b} />
            </Panel>
          )}
        </div>

        <div className="space-y-5">
          <Panel eyebrow="Money" title="Price breakdown">
            <DefinitionList
              items={[
                { label: "Service price", value: <Mono>{formatMoney(b.price_cents, b.currency)}</Mono> },
                { label: "Platform fee", value: <Mono>−{formatMoney(b.platform_fee_cents, b.currency)}</Mono> },
                { label: <span className="font-medium text-ink">Your net</span>, value: <Mono className="text-jade-deep">{formatMoney(net, b.currency)}</Mono> },
                { label: "Payment", value: b.payment_status ? <StateBadge value={b.payment_status} /> : <span className="text-muted">Not paid yet</span> },
              ]}
            />
            {b.confirmed_at && <p className="mt-3 text-xs text-muted">Confirmed {formatDateTime(b.confirmed_at, tz)}</p>}
          </Panel>
          <Panel eyebrow="History" title="Status timeline">
            {history.isPending ? (
              <SkeletonRows rows={3} />
            ) : history.isError ? (
              <ErrorState error={history.error} retry={() => void history.refetch()} />
            ) : (
              <BookingTimeline entries={history.data} timezone={tz} />
            )}
          </Panel>
        </div>
      </div>
    </div>
  );
}

function BackLink() {
  return (
    <Link href="/provider/bookings" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
      <ArrowLeft size={15} aria-hidden /> All bookings
    </Link>
  );
}
