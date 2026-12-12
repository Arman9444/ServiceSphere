"use client";

import { motion, useReducedMotion } from "motion/react";
import type { BookingHistoryEntry } from "@/lib/api/types";
import { formatDateTime } from "@/lib/format";
import { statusLabel } from "./Status";
import { cn } from "@/lib/cn";

const ACTOR: Record<string, string> = { customer: "Customer", provider: "Provider", admin: "Admin", system: "System" };

/** Vertical status timeline that draws itself in (static under reduced motion). */
export function BookingTimeline({ entries: raw, timezone }: { entries: BookingHistoryEntry[] | null | undefined; timezone: string }) {
  const reduce = useReducedMotion();
  const entries = raw ?? [];
  if (!entries.length) return <p className="text-sm text-muted">No history yet.</p>;
  return (
    <ol className="relative ml-1.5">
      <motion.span
        aria-hidden
        className="absolute left-[5px] top-2 w-px origin-top bg-line-strong"
        style={{ bottom: 12 }}
        initial={reduce ? false : { scaleY: 0 }}
        animate={{ scaleY: 1 }}
        transition={{ duration: 0.7, ease: [0.22, 1, 0.36, 1] }}
      />
      {entries.map((e, i) => {
        const last = i === entries.length - 1;
        return (
          <motion.li
            key={`${e.to_status}-${e.created_at}-${i}`}
            className="relative pb-5 pl-7 last:pb-0"
            initial={reduce ? false : { opacity: 0, x: -6 }}
            animate={{ opacity: 1, x: 0 }}
            transition={{ delay: reduce ? 0 : 0.12 * i, duration: 0.35 }}
          >
            <span
              aria-hidden
              className={cn(
                "absolute left-0 top-1.5 h-[11px] w-[11px] rounded-full border-2",
                last ? "border-tangerine bg-tangerine" : "border-jade bg-paper",
              )}
            />
            <p className="text-sm font-medium text-ink">{statusLabel(e.to_status)}</p>
            <p className="mt-0.5 text-xs text-muted">
              <span className="font-mono">{formatDateTime(e.created_at, timezone)}</span> · {ACTOR[e.actor_role] ?? e.actor_role}
            </p>
            {e.reason && <p className="mt-1 text-[13px] text-ink/80">“{e.reason}”</p>}
          </motion.li>
        );
      })}
    </ol>
  );
}
