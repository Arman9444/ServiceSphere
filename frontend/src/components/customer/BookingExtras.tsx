"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CalendarClock, CreditCard, Printer, ShieldCheck } from "lucide-react";
import { useRouter } from "next/navigation";
import { useRef, useState } from "react";
import { Controller, useForm } from "react-hook-form";
import { z } from "@/lib/zod";
import { api, isApiError, isNotImplemented, newIdempotencyKey } from "@/lib/api/client";
import { applyApiErrors, errorMessage } from "@/lib/api/forms";
import type { Booking, DisputeReason, Invoice, Payment, Review, Slot } from "@/lib/api/types";
import { formatDateTime, formatMoney, formatTimeRange, tzLabel } from "@/lib/format";
import { SlotPicker } from "@/components/booking/SlotPicker";
import { Button } from "@/components/ui/Button";
import { Panel } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Select, Textarea } from "@/components/ui/Field";
import { RatingInput } from "@/components/ui/Misc";
import { FeatureUnavailable } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";

function invalidateBooking(qc: ReturnType<typeof useQueryClient>, id: string) {
  qc.invalidateQueries({ queryKey: ["booking", id] });
  qc.invalidateQueries({ queryKey: ["bookings"] });
  qc.invalidateQueries({ queryKey: ["dashboard"] });
}

/** Navigates to the gateway's checkout page, staying same-origin for the sandbox. */
function goToCheckout(url: string, router: ReturnType<typeof useRouter>) {
  try {
    const u = new URL(url, window.location.origin);
    if (u.pathname.startsWith("/pay/sandbox/")) {
      router.push(u.pathname);
      return;
    }
  } catch {
    /* fall through to a full navigation */
  }
  window.location.assign(url);
}

/** "Pay now" for accepted bookings: POST /bookings/{id}/payments with an Idempotency-Key. */
export function PayPanel({ booking, failed }: { booking: Booking; failed?: boolean }) {
  const router = useRouter();
  const qc = useQueryClient();
  const toast = useToast();
  // The same key is reused if this click is retried (network error / 5xx) so the
  // server returns the stored response instead of creating a second payment.
  const keyRef = useRef<string | null>(null);
  const pay = useMutation({
    mutationFn: async () => {
      if (!keyRef.current) keyRef.current = newIdempotencyKey();
      return (await api.post<Payment>(`/bookings/${booking.id}/payments`, {}, { idempotencyKey: keyRef.current })).data;
    },
    onSuccess: (p) => {
      keyRef.current = null;
      if (!p?.checkout_url) {
        toast.error("Checkout unavailable", "The payment gateway did not return a checkout page.");
        return;
      }
      goToCheckout(p.checkout_url, router);
    },
    onError: (e) => {
      if (isApiError(e) && e.status >= 400 && e.status < 500) keyRef.current = null;
      if (isApiError(e) && e.code === "already_paid") {
        toast.info("Already paid", "This booking already has a payment. Refreshing its status…");
        invalidateBooking(qc, booking.id);
      }
    },
  });

  return (
    <section
      aria-labelledby="pay-title"
      className="relative overflow-hidden rounded-[var(--radius-card)] border border-tangerine/50 bg-tangerine-soft/50 p-5"
    >
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="max-w-md">
          <p className="eyebrow !text-tangerine-ink">{failed ? "Payment didn’t go through" : "Provider accepted · payment due"}</p>
          <h2 id="pay-title" className="mt-1 font-display text-2xl">
            {failed ? "Try paying again" : "Pay to confirm your slot"}
          </h2>
          <p className="mt-1 text-sm text-ink/80">
            {failed
              ? "The gateway reported a failed payment. Nothing was charged. You can try again — your slot stays held while the booking is accepted."
              : `You pay only after ${booking.provider_name} accepts. Once the gateway confirms, the booking becomes confirmed automatically.`}
          </p>
        </div>
        <div className="text-right">
          <p className="font-mono text-2xl tabular">{formatMoney(booking.price_cents, booking.currency)}</p>
          <Button className="mt-2" variant="ink" icon={<CreditCard size={16} />} loading={pay.isPending} onClick={() => pay.mutate()}>
            {failed ? "Pay again" : "Pay now"}
          </Button>
        </div>
      </div>
      {pay.isError && !(isApiError(pay.error) && pay.error.code === "already_paid") && <FormError message={errorMessage(pay.error)} />}
      <p className="mt-3 inline-flex items-center gap-1.5 text-xs text-muted">
        <ShieldCheck size={13} aria-hidden /> Secured by an idempotent checkout — double clicks never charge twice.
      </p>
    </section>
  );
}

/**
 * Reschedule is not one of `allowed_actions` (it is not a status transition).
 * The button is offered for upcoming statuses; the server decides eligibility
 * (409 cannot_reschedule / too_late) and we show its message.
 */
export function RescheduleDialog({ booking, open, onClose }: { booking: Booking; open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [slot, setSlot] = useState<Slot | null>(null);
  const m = useMutation({
    mutationFn: async (s: Slot) => (await api.post<Booking>(`/bookings/${booking.id}/reschedule`, { starts_at: s.start })).data,
    onSuccess: (b) => {
      toast.success("Booking rescheduled", b ? formatDateTime(b.starts_at, b.timezone) : undefined);
      invalidateBooking(qc, booking.id);
      setSlot(null);
      onClose();
    },
  });
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="lg"
      title="Reschedule"
      description={`Currently ${formatDateTime(booking.starts_at, booking.timezone)} · ${tzLabel(booking.timezone)}`}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Keep current time
          </Button>
          <Button icon={<CalendarClock size={16} />} disabled={!slot} loading={m.isPending} onClick={() => slot && m.mutate(slot)}>
            {slot ? `Move to ${formatTimeRange(slot.start, slot.end, booking.timezone)}` : "Pick a new slot"}
          </Button>
        </>
      }
    >
      {open && (
        <div className="space-y-4">
          <p className="text-sm text-muted">Only real free slots are shown. Confirmed bookings can be moved up to 24 hours before the start.</p>
          <SlotPicker serviceId={booking.service_id} timezone={booking.timezone} value={slot} onChange={(s) => setSlot(s)} />
          {m.isError && <FormError message={errorMessage(m.error)} />}
        </div>
      )}
    </Dialog>
  );
}

function esc(s: string | number | null | undefined): string {
  return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]!);
}

function printInvoice(inv: Invoice, tz: string) {
  const w = window.open("", "_blank", "width=820,height=900");
  if (!w) return false;
  const row = (label: string, value: string, strong = false) =>
    `<tr><td>${esc(label)}</td><td class="num${strong ? " strong" : ""}">${esc(value)}</td></tr>`;
  w.document.write(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${esc(inv.number)}</title>
<style>
body{font-family:Georgia,serif;color:#0E1116;margin:48px;max-width:680px}
h1{font-weight:400;font-size:34px;margin:0 0 4px} .mono{font-family:ui-monospace,Menlo,monospace;font-size:12px;letter-spacing:.06em;text-transform:uppercase;color:#5a5e66}
table{width:100%;border-collapse:collapse;margin-top:24px;font-family:ui-monospace,Menlo,monospace;font-size:14px}
td{padding:8px 0;border-bottom:1px solid #D9D3C6} .num{text-align:right} .strong{font-weight:700}
.grid{display:flex;justify-content:space-between;gap:24px;margin-top:24px;font-family:system-ui,sans-serif;font-size:14px}
</style></head><body>
<p class="mono">ServiceSphere · Invoice</p><h1>${esc(inv.number)}</h1>
<p class="mono">Issued ${esc(formatDateTime(inv.issued_at, tz))}</p>
<div class="grid"><div><p class="mono">Billed to</p><p>${esc(inv.customer_name)}<br>${esc(inv.customer_email)}</p></div>
<div><p class="mono">Provider</p><p>${esc(inv.provider_name)}</p></div></div>
<p style="font-family:system-ui,sans-serif;font-size:14px;margin-top:16px">${esc(inv.service_title)} — scheduled ${esc(formatDateTime(inv.scheduled_for, tz))} (${esc(tzLabel(tz))})</p>
<table>
${row("Service", formatMoney(inv.subtotal_cents, inv.currency))}
${row("Paid", formatMoney(inv.paid_cents, inv.currency), true)}
${inv.refunded_cents ? row("Refunded", `−${formatMoney(inv.refunded_cents, inv.currency)}`) : ""}
${row("Net", formatMoney(inv.paid_cents - inv.refunded_cents, inv.currency), true)}
</table>
<p class="mono" style="margin-top:24px">Payment ${esc(inv.payment_status)} via ${esc(inv.payment_gateway || "—")}${inv.paid_at ? ` · ${esc(formatDateTime(inv.paid_at, tz))}` : ""}</p>
<script>window.onload=function(){window.print()}</script>
</body></html>`);
  w.document.close();
  return true;
}

/** GET /bookings/{id}/invoice — shown once money has moved. */
export function InvoicePanel({ booking }: { booking: Booking }) {
  const toast = useToast();
  const relevant = ["succeeded", "refunded", "partially_refunded"].includes(booking.payment_status ?? "");
  const q = useQuery({
    queryKey: ["booking", booking.id, "invoice"],
    queryFn: async () => (await api.get<Invoice>(`/bookings/${booking.id}/invoice`)).data,
    enabled: relevant,
    retry: false,
  });
  if (!relevant || !q.data || (q.data.paid_cents === 0 && q.data.refunded_cents === 0)) return null;
  const inv = q.data;
  const rows: [string, string][] = [
    ["Service price", formatMoney(inv.subtotal_cents, inv.currency)],
    ["Amount paid", formatMoney(inv.paid_cents, inv.currency)],
  ];
  if (inv.refunded_cents) rows.push(["Refunded", `−${formatMoney(inv.refunded_cents, inv.currency)}`]);
  return (
    <Panel
      eyebrow="Invoice"
      title={<span className="font-mono text-xl">{inv.number}</span>}
      actions={
        <Button
          size="sm"
          variant="outline"
          icon={<Printer size={14} />}
          onClick={() => {
            if (!printInvoice(inv, booking.timezone)) toast.error("Pop-up blocked", "Allow pop-ups to print the invoice.");
          }}
        >
          Print
        </Button>
      }
    >
      <table className="w-full font-mono text-sm tabular">
        <tbody>
          {rows.map(([k, v]) => (
            <tr key={k} className="border-b border-line/70">
              <td className="py-2 text-muted">{k}</td>
              <td className="py-2 text-right">{v}</td>
            </tr>
          ))}
          <tr>
            <td className="pt-3 font-semibold">Net paid</td>
            <td className="pt-3 text-right font-semibold">{formatMoney(inv.paid_cents - inv.refunded_cents, inv.currency)}</td>
          </tr>
        </tbody>
      </table>
      <p className="mt-3 text-xs text-muted">
        Issued {formatDateTime(inv.issued_at, booking.timezone)} · {inv.payment_status.replace(/_/g, " ")} via {inv.payment_gateway || "—"}
        {inv.payment_gateway === "sandbox" && " (sandbox — no real money)"}
      </p>
    </Panel>
  );
}

const reviewSchema = z.object({
  rating: z.number().int().min(1, "Choose a rating").max(5),
  comment: z.string().trim().max(2000, "Keep it under 2000 characters"),
});
type ReviewValues = z.infer<typeof reviewSchema>;

/** POST /bookings/{id}/review — once, for completed bookings. */
export function ReviewPanel({ booking }: { booking: Booking }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [unavailable, setUnavailable] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const form = useForm<ReviewValues>({ resolver: zodResolver(reviewSchema), defaultValues: { rating: 0, comment: "" } });
  const m = useMutation({
    mutationFn: async (v: ReviewValues) => (await api.post<Review>(`/bookings/${booking.id}/review`, v)).data,
    onSuccess: () => {
      toast.success("Thanks for your review", "It helps other customers choose well.");
      invalidateBooking(qc, booking.id);
    },
    onError: (e) => {
      if (isNotImplemented(e)) setUnavailable(true);
      else setFormError(applyApiErrors(e, form.setError, ["rating", "comment"]));
    },
  });

  if (unavailable) return <FeatureUnavailable compact feature="Reviews" endpoint="POST /api/v1/bookings/{id}/review" />;

  return (
    <Panel id="review" eyebrow="Your review" title={`How was ${booking.provider_name}?`}>
      <form
        className="space-y-4"
        onSubmit={form.handleSubmit((v) => {
          setFormError(null);
          m.mutate(v);
        })}
        noValidate
      >
        <div>
          <Controller
            control={form.control}
            name="rating"
            render={({ field }) => <RatingInput value={field.value} onChange={field.onChange} label="Your rating" />}
          />
          {form.formState.errors.rating && (
            <p className="mt-1 text-xs font-medium text-brick" role="alert">
              {form.formState.errors.rating.message}
            </p>
          )}
        </div>
        <Field label="What went well, what could be better?" hint="Shown publicly with your first name and initial." error={form.formState.errors.comment?.message}>
          {(p) => <Textarea {...p} {...form.register("comment")} rows={4} placeholder="Punctuality, quality of work, communication…" />}
        </Field>
        <FormError message={formError} />
        <Button type="submit" loading={m.isPending}>
          Publish review
        </Button>
      </form>
    </Panel>
  );
}

const DISPUTE_REASONS: { value: DisputeReason; label: string }[] = [
  { value: "no_show", label: "Provider didn’t show up" },
  { value: "poor_quality", label: "Poor quality of work" },
  { value: "incomplete_work", label: "Work left incomplete" },
  { value: "overcharged", label: "Overcharged" },
  { value: "damage", label: "Something was damaged" },
  { value: "other", label: "Something else" },
];

const disputeSchema = z.object({
  reason: z.enum(["no_show", "poor_quality", "incomplete_work", "overcharged", "damage", "other"], { message: "Choose a reason" }),
  details: z.string().trim().min(10, "Describe what happened (at least 10 characters)").max(3000, "Keep it under 3000 characters"),
});
type DisputeValues = z.infer<typeof disputeSchema>;

/** POST /bookings/{id}/dispute — a human admin decides any refund. */
export function DisputeDialog({ booking, open, onClose }: { booking: Booking; open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [formError, setFormError] = useState<string | null>(null);
  const form = useForm<DisputeValues>({ resolver: zodResolver(disputeSchema), defaultValues: { reason: undefined, details: "" } });
  const m = useMutation({
    mutationFn: async (v: DisputeValues) => (await api.post(`/bookings/${booking.id}/dispute`, v)).data,
    onSuccess: () => {
      toast.success("Dispute opened", "An administrator will review it. You’ll be notified of the outcome.");
      invalidateBooking(qc, booking.id);
      form.reset();
      onClose();
    },
    onError: (e) => {
      if (isNotImplemented(e)) setFormError("Disputes are not available on this server yet. Please open a support ticket instead.");
      else setFormError(applyApiErrors(e, form.setError, ["reason", "details"]));
    },
  });
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Report a problem"
      description={`${booking.reference} · ${booking.service_title}`}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button
            variant="danger"
            loading={m.isPending}
            onClick={form.handleSubmit((v) => {
              setFormError(null);
              m.mutate(v);
            })}
          >
            Open dispute
          </Button>
        </>
      }
    >
      <form className="space-y-4" noValidate onSubmit={(e) => e.preventDefault()}>
        <p className="text-sm text-muted">
          Disputes go to a person, never an algorithm. An administrator reviews both sides and decides any refund (amount paid:{" "}
          {formatMoney(booking.price_cents, booking.currency)}).
        </p>
        <Field label="What went wrong?" required error={form.formState.errors.reason?.message}>
          {(p) => (
            <Select {...p} {...form.register("reason")} defaultValue="">
              <option value="" disabled>
                Choose a reason
              </option>
              {DISPUTE_REASONS.map((r) => (
                <option key={r.value} value={r.value}>
                  {r.label}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label="Details" required hint="Dates, what was agreed, what happened. The provider can respond." error={form.formState.errors.details?.message}>
          {(p) => <Textarea {...p} {...form.register("details")} rows={5} />}
        </Field>
        <FormError message={formError} />
      </form>
    </Dialog>
  );
}
