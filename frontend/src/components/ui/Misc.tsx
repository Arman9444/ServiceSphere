"use client";

import { motion } from "motion/react";
import { ChevronLeft, ChevronRight, Star } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { initials } from "@/lib/format";

/** Segmented control with a shared-layout "pill" that glides between options. */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  label,
  size = "md",
  className,
}: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: ReactNode }[];
  label: string;
  size?: "sm" | "md";
  className?: string;
}) {
  const id = useId();
  return (
    <div role="radiogroup" aria-label={label} className={cn("inline-flex rounded-full border border-line bg-paper-2/70 p-1", className)}>
      {options.map((o) => {
        const active = o.value === value;
        return (
          <button
            key={o.value}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => onChange(o.value)}
            className={cn(
              "relative rounded-full font-medium transition-colors",
              size === "sm" ? "px-3 py-1 text-xs" : "px-4 py-1.5 text-sm",
              active ? "text-paper" : "text-ink/70 hover:text-ink",
            )}
          >
            {active && (
              <motion.span
                layoutId={`seg-${id}`}
                className="absolute inset-0 rounded-full bg-ink"
                transition={{ type: "spring", stiffness: 420, damping: 34 }}
              />
            )}
            <span className="relative">{o.label}</span>
          </button>
        );
      })}
    </div>
  );
}

/** Underlined tabs (filters for lists). */
export function Tabs<T extends string>({
  value,
  onChange,
  tabs,
  label,
  className,
}: {
  value: T;
  onChange: (v: T) => void;
  tabs: { value: T; label: ReactNode; count?: number }[];
  label: string;
  className?: string;
}) {
  const id = useId();
  return (
    <div role="tablist" aria-label={label} className={cn("scrollbar-none -mx-1 flex gap-1 overflow-x-auto border-b border-line px-1", className)}>
      {tabs.map((t) => {
        const active = t.value === value;
        return (
          <button
            key={t.value}
            role="tab"
            type="button"
            aria-selected={active}
            onClick={() => onChange(t.value)}
            className={cn("relative whitespace-nowrap px-3 pb-2.5 pt-1.5 text-sm transition-colors", active ? "font-medium text-ink" : "text-muted hover:text-ink")}
          >
            {t.label}
            {t.count !== undefined && <span className="ml-1.5 font-mono text-[11px] text-muted">{t.count}</span>}
            {active && <motion.span layoutId={`tab-${id}`} className="absolute inset-x-2 -bottom-px h-[2px] rounded-full bg-jade" />}
          </button>
        );
      })}
    </div>
  );
}

export function Pagination({
  page,
  pageSize,
  total,
  onPage,
  className,
}: {
  page: number;
  pageSize: number;
  total: number | undefined;
  onPage: (p: number) => void;
  className?: string;
}) {
  if (!total || total <= pageSize) return null;
  const pages = Math.ceil(total / pageSize);
  return (
    <nav aria-label="Pagination" className={cn("mt-5 flex items-center justify-between gap-3 text-sm", className)}>
      <p className="font-mono text-xs text-muted">
        {(page - 1) * pageSize + 1}–{Math.min(page * pageSize, total)} of {total}
      </p>
      <div className="flex items-center gap-1">
        <button
          type="button"
          disabled={page <= 1}
          onClick={() => onPage(page - 1)}
          className="inline-flex h-8 items-center gap-1 rounded-full border border-line px-3 hover:border-ink disabled:opacity-40"
        >
          <ChevronLeft size={14} aria-hidden /> Prev
        </button>
        <span className="px-2 font-mono text-xs" aria-current="page">
          {page}/{pages}
        </span>
        <button
          type="button"
          disabled={page >= pages}
          onClick={() => onPage(page + 1)}
          className="inline-flex h-8 items-center gap-1 rounded-full border border-line px-3 hover:border-ink disabled:opacity-40"
        >
          Next <ChevronRight size={14} aria-hidden />
        </button>
      </div>
    </nav>
  );
}

export function Stars({ value, size = 14, className, showValue }: { value: number; size?: number; className?: string; showValue?: boolean }) {
  const rounded = Math.round(value * 2) / 2;
  return (
    <span className={cn("inline-flex items-center gap-1", className)} aria-label={value ? `${value.toFixed(1)} out of 5` : "No ratings yet"} role="img">
      <span className="inline-flex" aria-hidden>
        {[1, 2, 3, 4, 5].map((i) => (
          <Star
            key={i}
            size={size}
            className={i <= rounded ? "fill-ochre text-ochre" : i - 0.5 === rounded ? "fill-ochre/50 text-ochre" : "text-line-strong"}
            strokeWidth={1.5}
          />
        ))}
      </span>
      {showValue && <span className="text-sm font-medium tabular text-ink">{value ? value.toFixed(1) : "New"}</span>}
    </span>
  );
}

export function RatingInput({ value, onChange, label = "Rating" }: { value: number; onChange: (v: number) => void; label?: string }) {
  const [hover, setHover] = useState(0);
  const shown = hover || value;
  return (
    <div role="radiogroup" aria-label={label} className="inline-flex gap-1" onMouseLeave={() => setHover(0)}>
      {[1, 2, 3, 4, 5].map((i) => (
        <button
          key={i}
          type="button"
          role="radio"
          aria-checked={value === i}
          aria-label={`${i} star${i > 1 ? "s" : ""}`}
          onMouseEnter={() => setHover(i)}
          onClick={() => onChange(i)}
          className="rounded p-0.5"
        >
          <Star size={26} strokeWidth={1.4} className={i <= shown ? "fill-ochre text-ochre" : "text-line-strong"} />
        </button>
      ))}
    </div>
  );
}

export function Avatar({ name, src, size = 36, className }: { name: string; src?: string | null; size?: number; className?: string }) {
  if (src) {
    // eslint-disable-next-line @next/next/no-img-element -- user uploads served via /uploads rewrite
    return <img src={src} alt="" width={size} height={size} className={cn("rounded-full object-cover", className)} style={{ width: size, height: size }} />;
  }
  return (
    <span
      aria-hidden
      className={cn("inline-flex shrink-0 items-center justify-center rounded-full bg-ink font-mono text-paper", className)}
      style={{ width: size, height: size, fontSize: Math.max(10, size / 2.8) }}
    >
      {initials(name)}
    </span>
  );
}

/** Mono money/reference text. */
export function Mono({ children, className }: { children: ReactNode; className?: string }) {
  return <span className={cn("font-mono text-[0.92em] tabular", className)}>{children}</span>;
}

export function Kbd({ children }: { children: ReactNode }) {
  return <kbd className="rounded border border-line bg-paper-2 px-1.5 py-0.5 font-mono text-[11px] text-muted">{children}</kbd>;
}
