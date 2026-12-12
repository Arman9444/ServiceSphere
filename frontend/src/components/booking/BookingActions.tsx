"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Ban, Check, CircleCheckBig, Flag, Play, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Booking, BookingStatus, Role } from "@/lib/api/types";
import { formatMoney } from "@/lib/format";
import { Button, type ButtonVariant } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Textarea } from "@/components/ui/Field";
import { useToast } from "@/components/ui/Toast";

/**
 * Renders exactly the transitions the API lists in `booking.allowed_actions`.
 * The state machine lives on the server; this file only maps a target status
 * to a label and an endpoint.
 */
const ACTION_UI: Partial<Record<BookingStatus, { label: (r: Role) => string; variant: ButtonVariant; icon: ReactNode; needsReason?: "required" | "optional" }>> = {
  accepted: { label: () => "Accept request", variant: "primary", icon: <Check size={16} /> },
  rejected: { label: () => "Reject", variant: "outline", icon: <X size={16} />, needsReason: "optional" },
  in_progress: { label: () => "Start job", variant: "ink", icon: <Play size={15} /> },
  completed: { label: (r) => (r === "admin" ? "Mark completed" : "Mark job completed"), variant: "primary", icon: <CircleCheckBig size={16} /> },
  cancelled: { label: () => "Cancel booking", variant: "outline", icon: <Ban size={15} />, needsReason: "required" },
  disputed: { label: () => "Report a problem", variant: "outline", icon: <Flag size={15} /> },
};

/** Client-side preview of the published cancellation policy. The server computes the real refund. */
export function refundPreview(b: Booking, role: Role, now = new Date()): { percent: number; text: string } {
  const paid = b.status === "confirmed" && b.payment_status === "succeeded";
  if (!paid) return { percent: 0, text: "Nothing has been charged yet, so there is nothing to refund." };
  if (role !== "customer") return { percent: 100, text: `The customer receives a full refund of ${formatMoney(b.price_cents, b.currency)}.` };
  const hours = (new Date(b.starts_at).getTime() - now.getTime()) / 3_600_000;
  if (hours >= 24) return { percent: 100, text: `More than 24 hours before the start: full refund of ${formatMoney(b.price_cents, b.currency)}.` };
  return {
    percent: 50,
    text: `Less than 24 hours before the start: 50% refund (${formatMoney(Math.floor(b.price_cents / 2), b.currency)}).`,
  };
}

export function BookingActions({
  booking,
  role,
  onChanged,
  onDispute,
  size = "md",
  exclude = [],
}: {
  booking: Booking;
  role: Role;
  onChanged?: (b: Booking) => void;
  /** Called for the "disputed" action (needs its own form). */
  onDispute?: () => void;
  size?: "sm" | "md";
  exclude?: BookingStatus[];
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const [pending, setPending] = useState<BookingStatus | null>(null);
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string | null>(null);

  const mutation = useMutation({
    mutationFn: async ({ to, reason }: { to: BookingStatus; reason?: string }) => {
      if (to === "cancelled") return (await api.post<Booking>(`/bookings/${booking.id}/cancel`, { reason: reason ?? "" })).data;
      return (await api.post<Booking>(`/bookings/${booking.id}/status`, { status: to, reason: reason || undefined })).data;
    },
    onSuccess: (b, vars) => {
      toast.success(vars.to === "cancelled" ? "Booking cancelled" : `Booking ${ACTION_UI[vars.to]?.label(role).toLowerCase() ?? "updated"}`, b?.reference);
      setPending(null);
      setReason("");
      qc.invalidateQueries({ queryKey: ["booking", booking.id] });
      qc.invalidateQueries({ queryKey: ["bookings"] });
      qc.invalidateQueries({ queryKey: ["dashboard"] });
      if (b) onChanged?.(b);
    },
    onError: (e) => setError(errorMessage(e)),
  });

  const actions = (booking.allowed_actions ?? []).filter((a) => ACTION_UI[a] && !exclude.includes(a));
  if (!actions.length) return null;

  const start = (to: BookingStatus) => {
    setError(null);
    if (to === "disputed") {
      onDispute?.();
      return;
    }
    if (ACTION_UI[to]?.needsReason) {
      setPending(to);
      return;
    }
    mutation.mutate({ to });
  };

  const dialogUi = pending ? ACTION_UI[pending] : null;
  const preview = pending === "cancelled" ? refundPreview(booking, role) : null;

  return (
    <>
      <div className="flex flex-wrap gap-2">
        {actions.map((a) => {
          const ui = ACTION_UI[a]!;
          if (a === "disputed" && !onDispute) return null;
          return (
            <Button
              key={a}
              size={size}
              variant={ui.variant}
              icon={ui.icon}
              loading={mutation.isPending && mutation.variables?.to === a}
              disabled={mutation.isPending}
              onClick={() => start(a)}
            >
              {ui.label(role)}
            </Button>
          );
        })}
      </div>
      {error && !pending && <FormError message={error} />}
      <Dialog
        open={Boolean(pending)}
        onClose={() => setPending(null)}
        title={dialogUi?.label(role) ?? ""}
        description={`${booking.reference} · ${booking.service_title}`}
        footer={
          <>
            <Button variant="ghost" onClick={() => setPending(null)}>
              Keep booking
            </Button>
            <Button
              variant={pending === "cancelled" ? "danger" : "primary"}
              loading={mutation.isPending}
              disabled={dialogUi?.needsReason === "required" && reason.trim().length < 3}
              onClick={() => pending && mutation.mutate({ to: pending, reason: reason.trim() })}
            >
              Confirm
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {preview && (
            <div className="rounded-xl border border-line bg-paper-2/60 p-4">
              <p className="eyebrow">Refund estimate</p>
              <p className="mt-1 font-display text-3xl">{preview.percent}%</p>
              <p className="mt-1 text-sm text-ink/80">{preview.text}</p>
              <p className="mt-2 text-xs text-muted">
                Policy: ≥24 h before start → 100%, &lt;24 h → 50%, provider/admin cancellation → 100%. The server calculates the final amount.
              </p>
            </div>
          )}
          <Field label="Reason" required={dialogUi?.needsReason === "required"} hint="Shared with the other party.">
            {(p) => <Textarea {...p} value={reason} onChange={(e) => setReason(e.target.value)} rows={3} maxLength={500} />}
          </Field>
          <FormError message={error} />
        </div>
      </Dialog>
    </>
  );
}
