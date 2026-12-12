"use client";

import { useQuery } from "@tanstack/react-query";
import { api, isNotImplemented } from "@/lib/api/client";
import type { Listing, WeeklyRule } from "@/lib/api/types";
import { tzLabel, WEEKDAYS } from "@/lib/format";
import { cn } from "@/lib/cn";
import { ServiceCard } from "@/components/catalog/Cards";
import { EmptyState, ErrorState, FeatureUnavailable, Skeleton } from "@/components/ui/States";

/** Services of one provider via GET /services?provider_id= (section 2). */
export function ProviderServices({ providerId }: { providerId: string }) {
  const q = useQuery({
    queryKey: ["services", "provider", providerId],
    queryFn: () => api.get<Listing[]>("/services", { provider_id: providerId, page_size: 24, sort: "popular" }),
  });
  if (q.isPending) {
    return (
      <div className="grid gap-4 sm:grid-cols-2">
        {Array.from({ length: 2 }).map((_, i) => (
          <Skeleton key={i} className="h-64" />
        ))}
      </div>
    );
  }
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable feature="Listing a provider’s services" endpoint="GET /api/v1/services?provider_id=" compact />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  const items = q.data.data ?? [];
  if (!items.length) return <EmptyState title="No services listed yet" description="This provider hasn’t published any services." />;
  return (
    <ul className="grid gap-4 sm:grid-cols-2">
      {items.map((l) => (
        <li key={l.id} className="flex">
          <div className="flex w-full flex-col">
            <ServiceCard listing={l} />
          </div>
        </li>
      ))}
    </ul>
  );
}

function toMinutes(t: string) {
  const [h, m] = t.split(":").map(Number);
  return h * 60 + (m || 0);
}

function fmtClock(t: string) {
  const [h, m] = t.split(":").map(Number);
  const suffix = h >= 12 ? "PM" : "AM";
  const hh = h % 12 === 0 ? 12 : h % 12;
  return `${hh}:${String(m || 0).padStart(2, "0")} ${suffix}`;
}

/** Weekly working hours (rules are wall-clock times in the provider's timezone). */
export function AvailabilitySummary({ rules, timezone }: { rules: WeeklyRule[]; timezone: string }) {
  const order = [6, 0, 1, 2, 3, 4, 5]; // Bangladesh week starts on Saturday
  const byDay = new Map<number, WeeklyRule[]>();
  for (const r of rules) byDay.set(r.weekday, [...(byDay.get(r.weekday) ?? []), r].sort((a, b) => toMinutes(a.start) - toMinutes(b.start)));
  const dayStart = 7 * 60;
  const dayEnd = 22 * 60;
  const span = dayEnd - dayStart;

  return (
    <div>
      <ul className="divide-y divide-line rounded-[var(--radius-card)] border border-line bg-paper-3">
        {order.map((d) => {
          const windows = byDay.get(d) ?? [];
          return (
            <li key={d} className="grid grid-cols-[92px_1fr] items-center gap-3 px-4 py-3 sm:grid-cols-[110px_minmax(0,1fr)_minmax(0,1.2fr)]">
              <span className="text-sm font-medium">{WEEKDAYS[d]}</span>
              <span className={cn("text-sm", windows.length ? "font-mono text-[13px]" : "text-muted")}>
                {windows.length ? windows.map((w) => `${fmtClock(w.start)}–${fmtClock(w.end)}`).join(", ") : "Closed"}
              </span>
              <span className="relative col-span-2 h-2 rounded-full bg-paper-2 sm:col-span-1" aria-hidden>
                {windows.map((w) => {
                  const left = ((Math.max(toMinutes(w.start), dayStart) - dayStart) / span) * 100;
                  const width = ((Math.min(toMinutes(w.end), dayEnd) - Math.max(toMinutes(w.start), dayStart)) / span) * 100;
                  return <span key={`${w.start}-${w.end}`} className="absolute inset-y-0 rounded-full bg-jade" style={{ left: `${left}%`, width: `${Math.max(width, 1)}%` }} />;
                })}
              </span>
            </li>
          );
        })}
      </ul>
      <p className="mt-2 text-xs text-muted">
        Weekly working hours in {tzLabel(timezone)} (bar shows 7 AM – 10 PM). Days off and existing bookings are already removed from the slots you see when booking.
      </p>
    </div>
  );
}
