"use client";

import { useQuery } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useId, useState, type KeyboardEvent, type ReactNode } from "react";
import { api } from "@/lib/api/client";
import type { ProviderProfile } from "@/lib/api/types";
import { DEFAULT_TZ } from "@/lib/format";
import { cn } from "@/lib/cn";

export const PROFILE_KEY = ["provider", "profile"] as const;

/** The signed-in provider's own profile (GET /provider/profile). */
export function useProviderProfile() {
  return useQuery({
    queryKey: PROFILE_KEY,
    queryFn: async () => (await api.get<ProviderProfile>("/provider/profile")).data,
    staleTime: 60_000,
  });
}

/** Provider timezone with the platform default as fallback. */
export function useProviderTz(): string {
  const q = useProviderProfile();
  return q.data?.timezone || DEFAULT_TZ;
}

/**
 * Chip/tag input: Enter or comma adds, Backspace on empty removes the last chip.
 * Controlled; values are trimmed and de-duplicated (case-insensitive).
 */
export function ChipInput({
  value,
  onChange,
  placeholder,
  max,
  maxLength = 40,
  id,
  invalid,
  describedBy,
  lowercase,
  label,
}: {
  value: string[];
  onChange: (v: string[]) => void;
  placeholder?: string;
  max?: number;
  maxLength?: number;
  id?: string;
  invalid?: boolean;
  describedBy?: string;
  lowercase?: boolean;
  label?: string;
}) {
  const [draft, setDraft] = useState("");
  const listId = useId();
  const full = max !== undefined && value.length >= max;

  const add = (raw: string) => {
    const parts = raw
      .split(",")
      .map((p) => (lowercase ? p.trim().toLowerCase() : p.trim()))
      .filter((p) => p && p.length <= maxLength);
    if (!parts.length) return;
    const next = [...value];
    for (const p of parts) {
      if (max !== undefined && next.length >= max) break;
      if (!next.some((x) => x.toLowerCase() === p.toLowerCase())) next.push(p);
    }
    onChange(next);
    setDraft("");
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" || e.key === ",") {
      e.preventDefault();
      add(draft);
    } else if (e.key === "Backspace" && !draft && value.length) {
      onChange(value.slice(0, -1));
    }
  };

  return (
    <div
      className={cn(
        "flex min-h-11 flex-wrap items-center gap-1.5 rounded-xl border bg-paper-3 px-2 py-1.5 transition-colors focus-within:border-jade focus-within:ring-2 focus-within:ring-jade/25",
        invalid ? "border-brick" : "border-line hover:border-line-strong",
      )}
    >
      <ul id={listId} className="contents" aria-label={label ? `${label} added` : "Added items"}>
        {value.map((v) => (
          <li key={v} className="inline-flex items-center gap-1 rounded-full border border-jade/20 bg-jade-soft py-0.5 pl-2.5 pr-1 text-[13px] text-jade-deep">
            {v}
            <button
              type="button"
              onClick={() => onChange(value.filter((x) => x !== v))}
              aria-label={`Remove ${v}`}
              className="inline-flex h-5 w-5 items-center justify-center rounded-full hover:bg-jade/15"
            >
              <X size={12} aria-hidden />
            </button>
          </li>
        ))}
      </ul>
      <input
        id={id}
        value={draft}
        disabled={full}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={onKey}
        onBlur={() => draft && add(draft)}
        placeholder={full ? `Limit of ${max} reached` : placeholder}
        aria-invalid={invalid || undefined}
        aria-describedby={[describedBy, listId].filter(Boolean).join(" ")}
        className="h-8 min-w-[8rem] flex-1 bg-transparent px-1.5 text-[15px] placeholder:text-muted-2 focus:outline-none disabled:cursor-not-allowed"
      />
    </div>
  );
}

/** Probability as a thin bar + percentage (risk tables). */
export function ProbabilityBar({ value, label }: { value: number; label?: string }) {
  const pct = Math.max(0, Math.min(1, value)) * 100;
  const tone = value >= 0.6 ? "bg-brick" : value >= 0.35 ? "bg-ochre" : "bg-jade";
  return (
    <div className="flex items-center gap-2" aria-label={label ?? `${pct.toFixed(0)} percent`}>
      <div className="h-1.5 w-20 overflow-hidden rounded-full bg-paper-2" aria-hidden>
        <div className={cn("h-full rounded-full", tone)} style={{ width: `${pct}%` }} />
      </div>
      <span className="font-mono text-xs tabular">{pct.toFixed(0)}%</span>
    </div>
  );
}

/** Mono "Predicted" tag placed next to any forecast number. */
export function PredictedTag({ className }: { className?: string }) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full border border-dashed border-tangerine/60 px-1.5 py-px font-mono text-[10px] uppercase tracking-wider text-tangerine-ink",
        className,
      )}
    >
      Predicted
    </span>
  );
}

/** Triggers a client-side CSV download. */
export function downloadCsv(filename: string, rows: (string | number | null | undefined)[][]) {
  const esc = (v: string | number | null | undefined) => {
    const s = v === null || v === undefined ? "" : String(v);
    return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
  };
  const csv = rows.map((r) => r.map(esc).join(",")).join("\r\n");
  const blob = new Blob(["﻿" + csv], { type: "text/csv;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** Responsive table wrapper: horizontal scroll on small screens. */
export function TableWrap({ children, className, label }: { children: ReactNode; className?: string; label?: string }) {
  return (
    <div className={cn("-mx-5 overflow-x-auto px-5", className)} role="region" aria-label={label} tabIndex={label ? 0 : undefined}>
      {children}
    </div>
  );
}

export const th = "whitespace-nowrap py-2 pr-4 text-left font-mono text-[10.5px] font-normal uppercase tracking-wider text-muted";
export const td = "py-2.5 pr-4 align-top text-sm";

export const TIMEZONES = [
  "Asia/Dhaka",
  "Asia/Kolkata",
  "Asia/Kathmandu",
  "Asia/Karachi",
  "Asia/Dubai",
  "Asia/Riyadh",
  "Asia/Singapore",
  "Asia/Kuala_Lumpur",
  "Europe/London",
  "UTC",
];

export const CITIES = ["Dhaka", "Chattogram", "Khulna", "Rajshahi", "Sylhet", "Barishal", "Rangpur", "Mymensingh", "Cumilla", "Gazipur", "Narayanganj"];
