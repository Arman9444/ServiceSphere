import Link from "next/link";
import { ArrowUpRight } from "lucide-react";
import type { Booking } from "@/lib/api/types";
import { formatDate, formatMoney, formatTimeRange } from "@/lib/format";
import { StatusBadge } from "./Status";

/** Compact booking row used in lists and dashboards. */
export function BookingRow({ booking, href, perspective = "customer" }: { booking: Booking; href: string; perspective?: "customer" | "provider" | "admin" }) {
  const who = perspective === "customer" ? booking.provider_name : perspective === "provider" ? booking.customer_name : `${booking.customer_name} → ${booking.provider_name}`;
  return (
    <Link
      href={href}
      className="group grid grid-cols-[auto_1fr_auto] items-center gap-4 rounded-xl border border-transparent px-3 py-3 transition-colors hover:border-line hover:bg-paper-3"
    >
      <div className="w-14 text-center">
        <p className="font-mono text-[10px] uppercase tracking-wider text-muted">{formatDate(booking.starts_at, booking.timezone).split(",")[0]}</p>
        <p className="font-display text-2xl leading-none">{new Intl.DateTimeFormat("en-GB", { day: "numeric", timeZone: booking.timezone }).format(new Date(booking.starts_at))}</p>
        <p className="text-[11px] text-muted">{new Intl.DateTimeFormat("en-GB", { month: "short", timeZone: booking.timezone }).format(new Date(booking.starts_at))}</p>
      </div>
      <div className="min-w-0">
        <p className="truncate font-medium text-ink group-hover:text-jade">{booking.service_title}</p>
        <p className="truncate text-sm text-muted">
          {who} · {formatTimeRange(booking.starts_at, booking.ends_at, booking.timezone)}
        </p>
        <p className="mt-1 flex flex-wrap items-center gap-2">
          <StatusBadge status={booking.status} short />
          <span className="font-mono text-[11px] text-muted">{booking.reference}</span>
        </p>
      </div>
      <div className="flex flex-col items-end gap-1">
        <span className="font-mono text-sm tabular">{formatMoney(booking.price_cents, booking.currency)}</span>
        <ArrowUpRight size={16} className="text-muted transition-transform group-hover:-translate-y-0.5 group-hover:translate-x-0.5 group-hover:text-jade" aria-hidden />
      </div>
    </Link>
  );
}
