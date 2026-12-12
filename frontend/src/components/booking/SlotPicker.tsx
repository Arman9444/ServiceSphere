"use client";

import { useQuery } from "@tanstack/react-query";
import { motion } from "motion/react";
import { ChevronLeft, ChevronRight, Clock } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { api } from "@/lib/api/client";
import type { DaySlots, Slot } from "@/lib/api/types";
import { addDaysKey, dateKeyInTz, dayParts, DEFAULT_TZ, formatTime, tzLabel } from "@/lib/format";
import { cn } from "@/lib/cn";
import { ErrorState, Skeleton } from "@/components/ui/States";

function hourIn(iso: string, tz: string): number {
  return Number(new Intl.DateTimeFormat("en-GB", { hour: "2-digit", hour12: false, timeZone: tz }).format(new Date(iso)));
}

const PERIODS = [
  { key: "morning", label: "Morning", test: (h: number) => h < 12 },
  { key: "afternoon", label: "Afternoon", test: (h: number) => h >= 12 && h < 17 },
  { key: "evening", label: "Evening", test: (h: number) => h >= 17 },
];

/**
 * Date strip → real free slots from GET /services/{id}/slots?date=.
 * Every time is shown in the provider's timezone with an explicit label.
 */
export function SlotPicker({
  serviceId,
  timezone = DEFAULT_TZ,
  horizonDays = 21,
  value,
  onChange,
  initialDate,
}: {
  serviceId: string;
  timezone?: string;
  horizonDays?: number;
  value: Slot | null;
  onChange: (slot: Slot | null, date: string) => void;
  initialDate?: string;
}) {
  const layoutGroup = useId();
  const [today] = useState(() => dateKeyInTz(new Date(), timezone));
  const [date, setDate] = useState<string | null>(initialDate ?? null);
  const stripRef = useRef<HTMLDivElement>(null);
  const days = useMemo(() => Array.from({ length: Math.max(7, Math.min(horizonDays, 60)) }, (_, i) => addDaysKey(today, i)), [today, horizonDays]);

  const next = useQuery({
    queryKey: ["next-available", serviceId],
    queryFn: async () => (await api.get<DaySlots[]>(`/services/${serviceId}/next-available`, { days: 21 })).data ?? [],
  });

  // Jump to the first day that actually has slots.
  useEffect(() => {
    if (!date && next.data) {
      // eslint-disable-next-line react-hooks/set-state-in-effect -- one-time default from server data
      setDate(next.data[0]?.date ?? today);
    }
  }, [date, next.data, today]);

  const availableDays = useMemo(() => new Set((next.data ?? []).map((d) => d.date)), [next.data]);
  const selected = date ?? today;

  const slots = useQuery({
    queryKey: ["slots", serviceId, selected],
    queryFn: async () => (await api.get<DaySlots>(`/services/${serviceId}/slots`, { date: selected })).data,
    enabled: Boolean(date),
  });

  const tz = slots.data?.timezone ?? timezone;

  const scroll = (dir: number) => stripRef.current?.scrollBy({ left: dir * 280, behavior: "smooth" });

  return (
    <div className="space-y-5">
      <div>
        <div className="mb-2 flex items-center justify-between">
          <p className="eyebrow">Choose a day</p>
          <div className="flex gap-1">
            <button type="button" onClick={() => scroll(-1)} aria-label="Earlier days" className="rounded-full border border-line p-1.5 hover:border-ink">
              <ChevronLeft size={14} />
            </button>
            <button type="button" onClick={() => scroll(1)} aria-label="Later days" className="rounded-full border border-line p-1.5 hover:border-ink">
              <ChevronRight size={14} />
            </button>
          </div>
        </div>
        <div ref={stripRef} className="scrollbar-none -mx-1 flex snap-x gap-2 overflow-x-auto px-1 pb-1" role="listbox" aria-label="Dates">
          {days.map((d) => {
            const parts = dayParts(d);
            const active = d === selected;
            const known = availableDays.has(d);
            return (
              <button
                key={d}
                type="button"
                role="option"
                aria-selected={active}
                onClick={() => {
                  setDate(d);
                  onChange(null, d);
                }}
                className={cn(
                  "relative flex w-[62px] shrink-0 snap-start flex-col items-center rounded-2xl border px-2 py-2.5 transition-colors",
                  active ? "border-ink bg-ink text-paper" : "border-line bg-paper-3 hover:border-ink/60",
                )}
              >
                <span className={cn("font-mono text-[10px] uppercase tracking-wider", active ? "text-paper/70" : "text-muted")}>
                  {d === today ? "Today" : parts.weekday}
                </span>
                <span className="font-display text-2xl leading-tight">{parts.day}</span>
                <span className={cn("text-[11px]", active ? "text-paper/70" : "text-muted")}>{parts.month}</span>
                {known && (
                  <>
                    <span aria-hidden className={cn("absolute bottom-1.5 h-1 w-1 rounded-full", active ? "bg-tangerine" : "bg-jade")} />
                    <span className="sr-only">, has free slots</span>
                  </>
                )}
              </button>
            );
          })}
        </div>
      </div>

      <div>
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <p className="eyebrow">Free slots</p>
          <p className="inline-flex items-center gap-1.5 text-xs text-muted">
            <Clock size={12} aria-hidden /> Times in {tzLabel(tz)}
          </p>
        </div>
        {!date || slots.isPending ? (
          <div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
            {Array.from({ length: 8 }).map((_, i) => (
              <Skeleton key={i} className="h-11" />
            ))}
          </div>
        ) : slots.isError ? (
          <ErrorState error={slots.error} retry={() => void slots.refetch()} />
        ) : !slots.data?.slots.length ? (
          <div className="rounded-2xl border border-dashed border-line-strong px-4 py-6 text-center text-sm text-muted">
            No free slots on this day.{" "}
            {next.data?.[0] && next.data[0].date !== selected && (
              <button type="button" className="font-medium text-jade underline underline-offset-4" onClick={() => setDate(next.data![0].date)}>
                Jump to the next available day
              </button>
            )}
          </div>
        ) : (
          <div className="space-y-4">
            {PERIODS.map((period) => {
              const list = slots.data!.slots.filter((s) => period.test(hourIn(s.start, tz)));
              if (!list.length) return null;
              return (
                <div key={period.key}>
                  <p className="mb-2 text-xs font-medium text-muted">{period.label}</p>
                  <div role="radiogroup" aria-label={`${period.label} slots`} className="grid grid-cols-3 gap-2 sm:grid-cols-4">
                    {list.map((s) => {
                      const active = value?.start === s.start;
                      return (
                        <button
                          key={s.start}
                          type="button"
                          role="radio"
                          aria-checked={active}
                          onClick={() => onChange(active ? null : s, selected)}
                          className={cn(
                            "relative h-11 rounded-xl border text-sm font-medium tabular transition-colors",
                            active ? "border-jade text-paper" : "border-line bg-paper-3 text-ink hover:border-jade/60",
                          )}
                        >
                          {active && (
                            <motion.span
                              layoutId={`slot-${layoutGroup}`}
                              className="absolute inset-0 rounded-[11px] bg-jade"
                              transition={{ type: "spring", stiffness: 500, damping: 36 }}
                            />
                          )}
                          <span className="relative">{formatTime(s.start, tz)}</span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
