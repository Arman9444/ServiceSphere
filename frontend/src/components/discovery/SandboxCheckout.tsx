"use client";

import { useMutation, useQuery } from "@tanstack/react-query";
import { CircleCheckBig, FlaskConical, ShieldAlert, XCircle } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Payment, SandboxSession } from "@/lib/api/types";
import { formatDateTime, formatMoney } from "@/lib/format";
import { LogoMark } from "@/components/brand/Logo";
import { Button, ButtonLink } from "@/components/ui/Button";
import { FormError } from "@/components/ui/Field";
import { ErrorState, Skeleton } from "@/components/ui/States";
import { StateBadge } from "@/components/booking/Status";

/**
 * Sandbox checkout (the page the sandbox gateway's checkout_url points to).
 * GET session → GET payment (for the booking) → POST …/complete → back to the booking,
 * which polls until the webhook confirms it.
 */
export function SandboxCheckout({ sessionId }: { sessionId: string }) {
  const router = useRouter();
  const [outcome, setOutcome] = useState<"succeed" | "fail" | null>(null);

  const session = useQuery({
    queryKey: ["sandbox-session", sessionId],
    queryFn: async () => (await api.get<SandboxSession>(`/payments/sandbox/sessions/${encodeURIComponent(sessionId)}`)).data,
  });
  const payment = useQuery({
    queryKey: ["payment", session.data?.payment_id],
    queryFn: async () => (await api.get<Payment>(`/payments/${session.data!.payment_id}`)).data,
    enabled: Boolean(session.data?.payment_id),
  });

  const complete = useMutation({
    mutationFn: async (o: "succeed" | "fail") => {
      await api.post(`/payments/sandbox/sessions/${encodeURIComponent(sessionId)}/complete`, { outcome: o });
      return o;
    },
    onSuccess: (o) => {
      const bookingId = payment.data?.booking_id;
      if (bookingId) router.replace(`/bookings/${bookingId}?payment=${o === "succeed" ? "success" : "failed"}`);
    },
  });

  if (session.isPending) {
    return (
      <Frame>
        <Skeleton className="h-8 w-40" />
        <Skeleton className="mt-6 h-16 w-60" />
        <Skeleton className="mt-6 h-24" />
      </Frame>
    );
  }
  if (session.isError) {
    return (
      <Frame>
        <ErrorState error={session.error} title="This checkout session couldn’t be opened" />
        <ButtonLink href="/bookings" variant="outline" className="mt-5">
          Go to my bookings
        </ButtonLink>
      </Frame>
    );
  }

  const s = session.data;
  const open = s.status === "open";
  const bookingId = payment.data?.booking_id;

  return (
    <Frame>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span className="inline-flex items-center gap-2">
          <LogoMark size={22} />
          <span className="font-mono text-[11px] uppercase tracking-[0.16em] text-muted">ServiceSphere Pay · sandbox</span>
        </span>
        <StateBadge value={s.status} />
      </div>

      <div className="mt-5 flex items-start gap-3 rounded-xl border-2 border-dashed border-tangerine bg-tangerine-soft/60 px-4 py-3" role="note">
        <FlaskConical size={20} className="mt-0.5 shrink-0 text-tangerine-ink" aria-hidden />
        <p className="text-sm text-ink">
          <strong className="block font-display text-xl font-normal leading-tight">Sandbox payment — no real money moves.</strong>
          This page simulates a payment gateway for development and demos. Choose an outcome to see how the booking reacts.
        </p>
      </div>

      <dl className="mt-6">
        <dt className="eyebrow">Amount</dt>
        <dd className="mt-1 font-mono text-[2.6rem] font-medium leading-none tabular">{formatMoney(s.amount_cents, s.currency)}</dd>
      </dl>
      <dl className="mt-5 divide-y divide-line border-y border-line text-sm">
        <div className="flex justify-between gap-4 py-2.5">
          <dt className="text-muted">Booking</dt>
          <dd className="font-mono">{payment.data?.booking_reference ?? (payment.isPending ? "…" : "—")}</dd>
        </div>
        <div className="flex justify-between gap-4 py-2.5">
          <dt className="text-muted">Description</dt>
          <dd className="text-right">{s.description}</dd>
        </div>
        {payment.data && (
          <div className="flex justify-between gap-4 py-2.5">
            <dt className="text-muted">Provider</dt>
            <dd className="text-right">{payment.data.provider_name}</dd>
          </div>
        )}
        <div className="flex justify-between gap-4 py-2.5">
          <dt className="text-muted">Session</dt>
          <dd className="truncate font-mono text-xs">{s.id}</dd>
        </div>
        <div className="flex justify-between gap-4 py-2.5">
          <dt className="text-muted">Created</dt>
          <dd className="font-mono text-xs">{formatDateTime(s.created_at)}</dd>
        </div>
      </dl>

      {open ? (
        <>
          <div className="mt-6 grid gap-2 sm:grid-cols-2">
            <Button
              size="lg"
              loading={complete.isPending && outcome === "succeed"}
              disabled={complete.isPending || complete.isSuccess || !bookingId}
              onClick={() => {
                setOutcome("succeed");
                complete.mutate("succeed");
              }}
              icon={<CircleCheckBig size={17} aria-hidden />}
            >
              Pay successfully
            </Button>
            <Button
              size="lg"
              variant="outline"
              loading={complete.isPending && outcome === "fail"}
              disabled={complete.isPending || complete.isSuccess || !bookingId}
              onClick={() => {
                setOutcome("fail");
                complete.mutate("fail");
              }}
              icon={<XCircle size={17} aria-hidden />}
            >
              Simulate failure
            </Button>
          </div>
          {complete.isSuccess && (
            <p className="mt-3 text-sm text-muted" role="status">
              Processing… taking you back to your booking.
            </p>
          )}
          {complete.isError && <FormError message={errorMessage(complete.error)} />}
          {payment.isError && <FormError message="We couldn’t find the booking for this payment." />}
        </>
      ) : (
        <div className="mt-6 rounded-xl border border-line bg-paper-2/60 p-4 text-sm" role="status">
          <p className="flex items-center gap-2 font-medium">
            <ShieldAlert size={16} aria-hidden /> This checkout is already {s.status}.
          </p>
          <p className="mt-1 text-muted">No further action is possible here. Check the booking for its current status.</p>
          {bookingId && (
            <ButtonLink href={`/bookings/${bookingId}`} variant="ink" size="sm" className="mt-3">
              Open booking
            </ButtonLink>
          )}
        </div>
      )}
    </Frame>
  );
}

function Frame({ children }: { children: React.ReactNode }) {
  return (
    <div className="mx-auto max-w-lg px-4 py-12 sm:py-16">
      <div className="rounded-[20px] border border-ink bg-paper-3 p-6 shadow-[var(--shadow-float)] sm:p-8">{children}</div>
      <p className="mt-4 text-center text-xs text-muted">Payments are confirmed by the gateway webhook, usually within a few seconds.</p>
    </div>
  );
}
