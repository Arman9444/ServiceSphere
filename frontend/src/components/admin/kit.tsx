"use client";

import { Clock, Search } from "lucide-react";
import { useEffect, useId, useState, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { Button, type ButtonVariant } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Field, FormError, Input, Select, Textarea } from "@/components/ui/Field";
import { DEFAULT_TZ, formatDateTime, formatRelative, tzLabel } from "@/lib/format";

/** Debounced copy of a value (search boxes). */
export function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

export function SearchBox({
  value,
  onChange,
  placeholder = "Search…",
  label = "Search",
  className,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  label?: string;
  className?: string;
}) {
  const id = useId();
  return (
    <div className={cn("relative min-w-[200px] flex-1", className)}>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <Search size={15} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-muted" aria-hidden />
      <Input id={id} type="search" value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} className="h-10 pl-9 text-sm" />
    </div>
  );
}

export function FilterSelect({
  label,
  value,
  onChange,
  options,
  className,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
  className?: string;
}) {
  const id = useId();
  return (
    <div className={cn("min-w-[140px]", className)}>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <Select id={id} value={value} onChange={(e) => onChange(e.target.value)} className="h-10 text-sm" aria-label={label}>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </Select>
    </div>
  );
}

export function FilterBar({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn("mb-4 flex flex-wrap items-center gap-2", className)}>{children}</div>;
}

/** Admin timestamps are always rendered in the platform zone with an explicit label. */
export function AdminTime({ iso, relative, tz = DEFAULT_TZ }: { iso: string | null | undefined; relative?: boolean; tz?: string }) {
  if (!iso) return <span className="text-muted">—</span>;
  return (
    <time dateTime={iso} title={`${formatDateTime(iso, tz)} (${tzLabel(tz)})`} className="whitespace-nowrap">
      {relative ? formatRelative(iso) : formatDateTime(iso, tz)}
    </time>
  );
}

export function TzNote({ tz = DEFAULT_TZ, className }: { tz?: string; className?: string }) {
  return (
    <p className={cn("inline-flex items-center gap-1.5 text-xs text-muted", className)}>
      <Clock size={12} aria-hidden /> Times in {tzLabel(tz)}
    </p>
  );
}

/** Horizontal meter (probabilities, similarity, scores 0..1). */
export function Meter({ value, tone = "jade", label, className }: { value: number; tone?: "jade" | "tangerine" | "brick" | "ochre"; label?: string; className?: string }) {
  const pct = Math.max(0, Math.min(1, value)) * 100;
  const color = { jade: "bg-jade", tangerine: "bg-tangerine", brick: "bg-brick", ochre: "bg-ochre" }[tone];
  return (
    <span className={cn("inline-flex items-center gap-2", className)}>
      <span className="relative h-1.5 w-20 overflow-hidden rounded-full bg-paper-2" role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(pct)} aria-label={label}>
        <span className={cn("absolute inset-y-0 left-0 rounded-full", color)} style={{ width: `${pct}%` }} />
      </span>
      <span className="font-mono text-[11px] tabular text-ink">{Math.round(pct)}%</span>
    </span>
  );
}

/** Renders arbitrary JSON-ish values defensively (evidence, metadata, pool stats). */
export function KeyValue({ value, depth = 0 }: { value: unknown; depth?: number }): ReactNode {
  if (value === null || value === undefined || value === "") return <span className="text-muted">—</span>;
  if (typeof value === "boolean") return <span className="font-mono text-[12px]">{value ? "true" : "false"}</span>;
  if (typeof value === "number") return <span className="font-mono text-[12px] tabular">{Number.isInteger(value) ? value : value.toFixed(3)}</span>;
  if (typeof value === "string") return <span className="break-words">{value}</span>;
  if (Array.isArray(value)) {
    if (!value.length) return <span className="text-muted">—</span>;
    return (
      <ul className="space-y-1">
        {value.map((v, i) => (
          <li key={i} className="flex gap-2">
            <span className="mt-[7px] h-1 w-1 shrink-0 rounded-full bg-muted-2" aria-hidden />
            <div className="min-w-0">
              <KeyValue value={v} depth={depth + 1} />
            </div>
          </li>
        ))}
      </ul>
    );
  }
  if (typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>);
    if (!entries.length) return <span className="text-muted">—</span>;
    if (depth > 3) return <code className="font-mono text-[11px]">{JSON.stringify(value)}</code>;
    return (
      <dl className={cn("grid grid-cols-[minmax(90px,auto)_1fr] gap-x-3 gap-y-1 text-[13px]", depth > 0 && "rounded-lg bg-paper-2/50 p-2")}>
        {entries.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="font-mono text-[11px] uppercase tracking-wider text-muted">{k.replace(/_/g, " ")}</dt>
            <dd className="min-w-0 text-ink">
              <KeyValue value={v} depth={depth + 1} />
            </dd>
          </div>
        ))}
      </dl>
    );
  }
  return <span>{String(value)}</span>;
}

export function JsonBlock({ value }: { value: unknown }) {
  return <pre className="max-h-64 overflow-auto rounded-lg bg-ink p-3 font-mono text-[11.5px] leading-relaxed text-paper/90">{JSON.stringify(value, null, 2)}</pre>;
}

/**
 * Human decision dialog: summary + note/reason field + explicit confirm.
 * The body only mounts while open, so the note resets every time.
 */
export function ConfirmDialog({
  open,
  onClose,
  title,
  description,
  children,
  confirmLabel = "Confirm",
  variant = "primary",
  noteLabel = "Note",
  noteHint,
  noteMin = 0,
  notePlaceholder,
  pending,
  error,
  onConfirm,
  extra,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  description?: ReactNode;
  children?: ReactNode;
  confirmLabel?: string;
  variant?: ButtonVariant;
  noteLabel?: string | null;
  noteHint?: ReactNode;
  /** Minimum characters required for the note (0 = optional). */
  noteMin?: number;
  notePlaceholder?: string;
  pending?: boolean;
  error?: string | null;
  onConfirm: (note: string) => void;
  extra?: ReactNode;
}) {
  return (
    <Dialog open={open} onClose={onClose} title={title} description={description}>
      {open && (
        <ConfirmBody
          onClose={onClose}
          confirmLabel={confirmLabel}
          variant={variant}
          noteLabel={noteLabel}
          noteHint={noteHint}
          noteMin={noteMin}
          notePlaceholder={notePlaceholder}
          pending={pending}
          error={error}
          onConfirm={onConfirm}
          extra={extra}
        >
          {children}
        </ConfirmBody>
      )}
    </Dialog>
  );
}

function ConfirmBody({
  children,
  onClose,
  confirmLabel,
  variant,
  noteLabel,
  noteHint,
  noteMin = 0,
  notePlaceholder,
  pending,
  error,
  onConfirm,
  extra,
}: {
  children?: ReactNode;
  onClose: () => void;
  confirmLabel: string;
  variant: ButtonVariant;
  noteLabel?: string | null;
  noteHint?: ReactNode;
  noteMin?: number;
  notePlaceholder?: string;
  pending?: boolean;
  error?: string | null;
  onConfirm: (note: string) => void;
  extra?: ReactNode;
}) {
  const [note, setNote] = useState("");
  const tooShort = noteLabel ? note.trim().length < noteMin : false;
  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!tooShort && !pending) onConfirm(note.trim());
      }}
    >
      {children}
      {extra}
      {noteLabel && (
        <Field
          label={noteLabel}
          required={noteMin > 0}
          hint={noteHint ?? (noteMin > 0 ? `At least ${noteMin} characters. Stored in the audit log.` : "Optional. Stored in the audit log.")}
        >
          {(p) => <Textarea {...p} rows={3} maxLength={1000} value={note} onChange={(e) => setNote(e.target.value)} placeholder={notePlaceholder} />}
        </Field>
      )}
      <FormError message={error} />
      <div className="flex flex-wrap justify-end gap-2 border-t border-line pt-4">
        <Button variant="ghost" onClick={onClose} type="button">
          Cancel
        </Button>
        <Button type="submit" variant={variant} loading={pending} disabled={tooShort}>
          {confirmLabel}
        </Button>
      </div>
    </form>
  );
}

export function humanSeconds(sec: number | null | undefined): string {
  if (sec === null || sec === undefined || Number.isNaN(sec)) return "—";
  const s = Math.floor(sec);
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d) return `${d}d ${h}h`;
  if (h) return `${h}h ${m}m`;
  if (m) return `${m}m ${s % 60}s`;
  return `${s}s`;
}

export function label(s: string | null | undefined): string {
  if (!s) return "—";
  return s.replace(/_/g, " ");
}
