"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { AnimatePresence, motion } from "motion/react";
import { BadgeCheck, BookOpenText, CalendarPlus, Check, CircleAlert, Clock, Hourglass, ShieldQuestion, X } from "lucide-react";
import Link from "next/link";
import { useEffect, useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { AssistantAction, AssistantCard, Booking, Citation, Listing, ProviderProfile, Slot } from "@/lib/api/types";
import { formatDate, formatDateTime, formatMoney, formatTime, titleCase, tzLabel } from "@/lib/format";
import { BookingRow } from "@/components/booking/BookingRow";
import { ProviderCard, ServiceCard } from "@/components/catalog/Cards";
import { Button } from "@/components/ui/Button";
import { OrbitLoader } from "@/components/ui/OrbitLoader";
import { cn } from "@/lib/cn";

export interface ToolChip {
  name: string;
  status: "running" | "done" | "error";
  summary?: string;
}

/** Tool names as the server's assistant registers them (internal/ai/assistant/tools.go). */
const TOOL_LABEL: Record<string, string> = {
  search_services: "Searching services",
  get_service_details: "Reading service details",
  search_providers: "Searching providers",
  compare_providers: "Comparing providers",
  check_availability: "Checking free slots",
  get_booking_details: "Opening your booking",
  get_customer_bookings: "Looking up your bookings",
  get_service_recommendations: "Finding recommendations",
  create_booking: "Preparing a booking proposal",
  cancel_booking: "Preparing a cancellation",
  search_knowledge: "Checking our policies",
};

export function ToolChips({ tools }: { tools: ToolChip[] }) {
  if (!tools.length) return null;
  return (
    <ul className="mb-2 flex flex-wrap gap-1.5" aria-label="Assistant tools">
      <AnimatePresence initial={false}>
        {tools.map((t) => (
          <motion.li
            key={t.name}
            layout
            initial={{ opacity: 0, scale: 0.95 }}
            animate={{ opacity: 1, scale: 1 }}
            className={cn(
              "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs",
              t.status === "running" && "border-tangerine/40 bg-tangerine-soft/60 text-ink",
              t.status === "done" && "border-jade/25 bg-jade-soft/60 text-jade-deep",
              t.status === "error" && "border-brick/30 bg-brick-soft text-brick-ink",
            )}
            title={t.summary}
          >
            {t.status === "running" ? <OrbitLoader size={12} /> : t.status === "done" ? <Check size={12} aria-hidden /> : <CircleAlert size={12} aria-hidden />}
            <span>{TOOL_LABEL[t.name] ?? titleCase(t.name)}</span>
            {t.summary && t.status !== "running" && <span className="hidden max-w-[32ch] truncate text-muted sm:inline">· {t.summary}</span>}
            <span className="sr-only">{t.status === "running" ? "in progress" : t.status === "done" ? "done" : "failed"}</span>
          </motion.li>
        ))}
      </AnimatePresence>
    </ul>
  );
}

/** Card payloads come from tools; normalise arrays defensively. */
function asArray<T>(data: unknown, ...keys: string[]): T[] {
  if (Array.isArray(data)) return data as T[];
  if (data && typeof data === "object") {
    for (const k of [...keys, "items", "data"]) {
      const v = (data as Record<string, unknown>)[k];
      if (Array.isArray(v)) return v as T[];
    }
  }
  return [];
}

function isBooking(x: unknown): x is Booking {
  return Boolean(x && typeof x === "object" && "reference" in x && "starts_at" in x);
}

function SlotsCard({ data, onPick, disabled }: { data: unknown; onPick: (text: string) => void; disabled?: boolean }) {
  const d = (data ?? {}) as { service_id?: string; service_title?: string; provider_name?: string; date?: string; requested_date?: string; timezone?: string; slots?: Slot[] | null };
  const tz = d.timezone || "Asia/Dhaka";
  const slots = d.slots ?? [];
  const dayOf = (key: string) => formatDate(`${key}T12:00:00Z`, "UTC");
  if (!slots.length) return <p className="text-sm text-muted">No free slots{d.date ? ` on ${dayOf(d.date)}` : " on that day"}.</p>;
  const day = d.date ? dayOf(d.date) : formatDate(slots[0].start, tz);
  const moved = Boolean(d.requested_date && d.date && d.requested_date !== d.date);
  return (
    <div className="rounded-2xl border border-line bg-paper-3 p-3.5">
      <p className="flex flex-wrap items-baseline justify-between gap-2">
        <span className="font-medium">
          Free slots · {day}
          {d.service_title ? <span className="text-muted"> · {d.service_title}</span> : null}
        </span>
        <span className="text-xs text-muted">{tzLabel(tz)}</span>
      </p>
      {moved && <p className="mt-1 text-xs text-ochre-ink">Nothing free on {dayOf(d.requested_date!)} — showing the nearest day with openings.</p>}
      <div className="mt-2.5 flex flex-wrap gap-2">
        {slots.slice(0, 12).map((s) => (
          <button
            key={s.start}
            type="button"
            disabled={disabled}
            onClick={() => onPick(`Book the ${formatTime(s.start, tz)} slot on ${formatDate(s.start, tz)}.`)}
            className="h-9 rounded-xl border border-line bg-paper px-3 font-mono text-sm tabular transition-colors hover:border-jade hover:bg-jade hover:text-paper disabled:opacity-50"
          >
            {formatTime(s.start, tz)}
          </button>
        ))}
      </div>
      <p className="mt-2 text-xs text-muted">Picking a time asks the assistant to prepare a booking — you’ll confirm before anything is created.</p>
    </div>
  );
}

function ComparisonCard({ data }: { data: unknown }) {
  const rows = asArray<ProviderProfile>(data, "providers");
  if (!rows.length) return null;
  return (
    <div className="overflow-x-auto rounded-2xl border border-line bg-paper-3">
      <table className="w-full min-w-[520px] text-left text-sm">
        <caption className="sr-only">Provider comparison</caption>
        <thead>
          <tr className="border-b border-line">
            {["Provider", "Rating", "Jobs done", "From", "Experience", "Verified"].map((h) => (
              <th key={h} scope="col" className="px-3 py-2 font-mono text-[11px] font-normal uppercase tracking-wider text-muted">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((p) => (
            <tr key={p.id ?? p.slug} className="border-b border-line/60 last:border-0">
              <th scope="row" className="px-3 py-2 font-medium">
                <Link href={`/providers/${p.slug}`} className="hover:text-jade hover:underline">
                  {p.business_name}
                </Link>
              </th>
              <td className="px-3 py-2 tabular">{p.rating_count ? `${p.rating_avg?.toFixed(2)} (${p.rating_count})` : "New"}</td>
              <td className="px-3 py-2 tabular">{p.completed_bookings ?? "—"}</td>
              <td className="px-3 py-2 font-mono tabular">{p.min_price_cents != null ? formatMoney(p.min_price_cents) : "—"}</td>
              <td className="px-3 py-2 tabular">{p.years_experience != null ? `${p.years_experience} yrs` : "—"}</td>
              <td className="px-3 py-2">{p.verification_status === "approved" ? <BadgeCheck size={16} className="text-jade" aria-label="Verified" /> : "—"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Knowledge-base sources behind a policy answer; the reply text cites them as [n]. */
function CitationsCard({ data }: { data: unknown }) {
  const rows = asArray<Citation>(data, "citations", "sources");
  if (!rows.length) return null;
  return (
    <div className="rounded-2xl border border-line bg-paper-3 p-3.5">
      <p className="eyebrow inline-flex items-center gap-1.5">
        <BookOpenText size={12} aria-hidden /> Sources
      </p>
      <ol className="mt-2 space-y-2.5">
        {rows.map((c, i) => (
          <li key={`${c.document_id}-${c.n ?? i}`} className="flex gap-2.5 text-sm">
            <span className="mt-0.5 inline-flex h-5 min-w-5 shrink-0 items-center justify-center rounded bg-jade-soft px-1 font-mono text-[10.5px] text-jade-deep">{c.n ?? i + 1}</span>
            <div className="min-w-0">
              <p className="font-medium">
                {c.title}
                {c.heading ? <span className="font-normal text-muted"> · {c.heading}</span> : null}
              </p>
              {c.snippet && <p className="mt-0.5 line-clamp-3 text-[13px] text-ink/75">{c.snippet}</p>}
            </div>
          </li>
        ))}
      </ol>
      <p className="mt-2.5 text-xs text-muted">
        Full policies are on the{" "}
        <Link href="/help" className="font-medium text-jade underline underline-offset-4">
          help page
        </Link>
        .
      </p>
    </div>
  );
}

export function CardView({ card, onPick, disabled }: { card: AssistantCard; onPick: (text: string) => void; disabled?: boolean }) {
  switch (card.type) {
    case "services": {
      // Search results are listings; recommendation results are {service, score, strategy, reasons}.
      const list = asArray<Listing | { service: Listing; reasons?: string[] | null }>(card.data, "services")
        .map((x) => ("service" in x ? { listing: x.service, reasons: x.reasons ?? undefined } : { listing: x, reasons: x.relevance?.reasons }))
        .filter((x) => x.listing?.id);
      if (!list.length) return null;
      return (
        <div className="grid gap-3 sm:grid-cols-2">
          {list.slice(0, 4).map((s) => (
            <ServiceCard key={s.listing.id} listing={s.listing} reasons={s.reasons} />
          ))}
        </div>
      );
    }
    case "citations":
      return <CitationsCard data={card.data} />;
    case "providers": {
      const list = asArray<ProviderProfile>(card.data, "providers");
      return (
        <div className="grid gap-3">
          {list.slice(0, 4).map((p) => (
            <ProviderCard key={p.id} provider={p} compact />
          ))}
        </div>
      );
    }
    case "slots":
      return <SlotsCard data={card.data} onPick={onPick} disabled={disabled} />;
    case "booking":
      return isBooking(card.data) ? (
        <div className="rounded-2xl border border-line bg-paper-3 p-1">
          <BookingRow booking={card.data} href={`/bookings/${card.data.id}`} />
        </div>
      ) : null;
    case "bookings": {
      const list = asArray<Booking>(card.data, "bookings").filter(isBooking);
      if (!list.length) return <p className="text-sm text-muted">No bookings found.</p>;
      return (
        <ul className="divide-y divide-line/70 rounded-2xl border border-line bg-paper-3 p-1">
          {list.slice(0, 6).map((b) => (
            <li key={b.id}>
              <BookingRow booking={b} href={`/bookings/${b.id}`} />
            </li>
          ))}
        </ul>
      );
    }
    case "comparison":
      return <ComparisonCard data={card.data} />;
    default:
      return null;
  }
}

function useNow(intervalMs: number, active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(t);
  }, [intervalMs, active]);
  return now;
}

function paramRows(params: Record<string, unknown>): { label: string; value: string }[] {
  const rows: { label: string; value: string }[] = [];
  const tz = typeof params.timezone === "string" ? params.timezone : "Asia/Dhaka";
  for (const [k, v] of Object.entries(params ?? {})) {
    if (v === null || v === undefined || v === "" || k === "timezone") continue;
    if (k.endsWith("_id") || k === "id" || k === "idempotency_key") continue;
    if (typeof v !== "string" && typeof v !== "number") continue;
    let value = String(v);
    if (k.endsWith("_cents") && typeof v === "number") value = formatMoney(v);
    else if ((k.endsWith("_at") || k === "start" || k === "end") && typeof v === "string") value = `${formatDateTime(v, tz)} (${tzLabel(tz)})`;
    rows.push({ label: titleCase(k.replace(/_cents$/, "").replace(/_at$/, "")), value });
  }
  return rows;
}

type ActionState =
  | { kind: "idle" }
  | { kind: "executed"; booking: Booking | null }
  | { kind: "cancelled" }
  | { kind: "expired" }
  | { kind: "error"; message: string };

/** Actions reloaded from history carry their final server status; only `pending` is still actionable. */
function initialActionState(action: AssistantAction): ActionState {
  switch (action.status) {
    case "confirmed":
      return { kind: "executed", booking: null };
    case "cancelled":
      return { kind: "cancelled" };
    case "expired":
      return { kind: "expired" };
    case "failed":
      return { kind: "error", message: "This action could not be completed." };
    default:
      return { kind: "idle" };
  }
}

/**
 * Confirmation card for assistant actions that change data. Nothing is created
 * or cancelled until the customer presses Confirm; the server re-validates.
 */
export function ActionCard({ action }: { action: AssistantAction }) {
  const qc = useQueryClient();
  const [state, setState] = useState<ActionState>(() => initialActionState(action));
  const expiresAt = action.expires_at ? new Date(action.expires_at).getTime() : null;
  const now = useNow(1000, state.kind === "idle" && expiresAt !== null);
  const remaining = expiresAt ? Math.max(0, Math.floor((expiresAt - now) / 1000)) : null;
  const expired = remaining !== null && remaining <= 0;

  const confirm = useMutation({
    mutationFn: async () => (await api.post<{ status: string; result: Booking | null }>(`/assistant/actions/${action.id}/confirm`)).data,
    onSuccess: (r) => {
      setState({ kind: "executed", booking: r?.result ?? null });
      qc.invalidateQueries({ queryKey: ["bookings"] });
      qc.invalidateQueries({ queryKey: ["dashboard"] });
    },
    onError: (e) => setState({ kind: "error", message: errorMessage(e) }),
  });
  const cancel = useMutation({
    mutationFn: () => api.post(`/assistant/actions/${action.id}/cancel`),
    onSuccess: () => setState({ kind: "cancelled" }),
    onError: (e) => setState({ kind: "error", message: errorMessage(e) }),
  });

  const creating = action.kind === "create_booking";
  const title = creating ? "Confirm this booking?" : action.kind === "cancel_booking" ? "Confirm this cancellation?" : "Confirm this action?";
  const rows = paramRows(action.params ?? {});

  return (
    <section
      aria-label={title}
      className={cn(
        "rounded-2xl border-2 p-4",
        state.kind === "executed" ? "border-jade/40 bg-jade-soft/40" : state.kind === "idle" ? "border-dashed border-tangerine/60 bg-paper-3" : "border-line bg-paper-2/50",
      )}
    >
      <div className="flex items-start gap-3">
        <span className={cn("mt-0.5 inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full", creating ? "bg-ink text-tangerine" : "bg-brick-soft text-brick")}>
          {creating ? <CalendarPlus size={16} aria-hidden /> : <ShieldQuestion size={16} aria-hidden />}
        </span>
        <div className="min-w-0 flex-1">
          <p className="eyebrow">Proposed action · needs your confirmation</p>
          <h3 className="mt-0.5 font-display text-xl leading-tight">{title}</h3>
          <p className="mt-1 text-sm text-ink/85">{action.summary}</p>
          {rows.length > 0 && (
            <dl className="mt-3 grid gap-x-4 gap-y-1.5 text-sm sm:grid-cols-[auto_1fr]">
              {rows.map((r) => (
                <div key={r.label} className="contents">
                  <dt className="text-muted">{r.label}</dt>
                  <dd className="font-medium">{r.value}</dd>
                </div>
              ))}
            </dl>
          )}

          {state.kind === "idle" && (
            <>
              <p className="mt-3 text-xs text-muted">Nothing happens until you press Confirm. Availability and price are re-checked on the server.</p>
              <div className="mt-3 flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  variant={creating ? "primary" : "danger"}
                  icon={<Check size={15} />}
                  disabled={expired || cancel.isPending}
                  loading={confirm.isPending}
                  onClick={() => confirm.mutate()}
                >
                  Confirm
                </Button>
                <Button size="sm" variant="ghost" icon={<X size={15} />} disabled={confirm.isPending} loading={cancel.isPending} onClick={() => cancel.mutate()}>
                  Don’t do it
                </Button>
                {remaining !== null && (
                  <span className={cn("inline-flex items-center gap-1 font-mono text-[11px]", expired ? "text-brick" : "text-muted")}>
                    {expired ? <Hourglass size={12} aria-hidden /> : <Clock size={12} aria-hidden />}
                    {expired ? "Proposal expired — ask again" : `Expires in ${Math.floor(remaining / 60)}:${String(remaining % 60).padStart(2, "0")}`}
                  </span>
                )}
              </div>
            </>
          )}
          {state.kind === "executed" && (
            <div className="mt-3" role="status">
              <p className="flex items-center gap-1.5 text-sm font-medium text-jade-deep">
                <Check size={15} aria-hidden /> Done.{" "}
                {creating ? "Your booking request was sent to the provider — you pay after they accept." : "The booking was updated."}
              </p>
              {state.booking ? (
                <div className="mt-2 rounded-xl border border-line bg-paper p-1">
                  <BookingRow booking={state.booking} href={`/bookings/${state.booking.id}`} />
                </div>
              ) : (
                <Link href="/bookings" className="mt-1 inline-block text-sm font-medium text-jade underline underline-offset-4">
                  See my bookings
                </Link>
              )}
            </div>
          )}
          {state.kind === "cancelled" && (
            <p className="mt-3 text-sm text-muted" role="status">
              Okay — nothing was changed.
            </p>
          )}
          {state.kind === "expired" && (
            <p className="mt-3 inline-flex items-center gap-1.5 text-sm text-muted" role="status">
              <Hourglass size={14} aria-hidden /> This proposal expired without being confirmed — nothing was changed.
            </p>
          )}
          {state.kind === "error" && (
            <div className="mt-3 rounded-xl border border-brick/30 bg-brick-soft/60 px-3 py-2 text-sm text-brick" role="alert">
              {state.message} Ask the assistant for another time if the slot is gone.
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
