import type { ComponentProps, ReactNode } from "react";
import { cn } from "@/lib/cn";

export function Card({ className, lift, ...rest }: ComponentProps<"div"> & { lift?: boolean }) {
  return <div className={cn("rounded-[var(--radius-card)] border border-line bg-paper-3", lift && "card-lift", className)} {...rest} />;
}

/** Titled panel used across dashboards: mono eyebrow, serif title, thin rule. */
export function Panel({
  title,
  eyebrow,
  actions,
  children,
  className,
  bodyClassName,
  id,
}: {
  title?: ReactNode;
  eyebrow?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
  className?: string;
  bodyClassName?: string;
  id?: string;
}) {
  return (
    <section id={id} className={cn("rounded-[var(--radius-card)] border border-line bg-paper-3", className)} aria-labelledby={title && id ? `${id}-title` : undefined}>
      {(title || actions || eyebrow) && (
        <header className="flex flex-wrap items-end justify-between gap-3 border-b border-line px-5 py-4">
          <div className="min-w-0">
            {eyebrow && <p className="eyebrow mb-1">{eyebrow}</p>}
            {title && (
              <h2 id={id ? `${id}-title` : undefined} className="font-display text-[1.45rem] leading-tight text-ink">
                {title}
              </h2>
            )}
          </div>
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </header>
      )}
      <div className={cn("p-5", bodyClassName)}>{children}</div>
    </section>
  );
}

/** "01 — Discover" editorial label. */
export function SectionLabel({ n, children, className, tone = "muted" }: { n?: string | number; children: ReactNode; className?: string; tone?: "muted" | "paper" }) {
  return (
    <p className={cn("eyebrow flex items-center gap-3", tone === "paper" && "!text-paper/60", className)}>
      {n !== undefined && <span className="tabular">{String(n).padStart(2, "0")}</span>}
      {n !== undefined && <span aria-hidden className={cn("h-px w-8", tone === "paper" ? "bg-paper/40" : "bg-line-strong")} />}
      <span>{children}</span>
    </p>
  );
}

/** Page header for app screens. */
export function PageHeader({
  title,
  eyebrow,
  description,
  actions,
  className,
}: {
  title: ReactNode;
  eyebrow?: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <header className={cn("mb-6 flex flex-wrap items-end justify-between gap-4 border-b border-line pb-5", className)}>
      <div className="min-w-0 max-w-3xl">
        {eyebrow && <div className="eyebrow mb-2">{eyebrow}</div>}
        <h1 className="font-display text-[2.1rem] leading-[1.05] text-ink sm:text-[2.6rem]">{title}</h1>
        {description && <p className="mt-2 text-[15px] text-muted">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </header>
  );
}

export function Stat({
  label,
  value,
  hint,
  tone,
  className,
}: {
  label: ReactNode;
  value: ReactNode;
  hint?: ReactNode;
  tone?: "default" | "jade" | "tangerine" | "brick" | "ochre";
  className?: string;
}) {
  const accent = {
    default: "before:bg-line-strong",
    jade: "before:bg-jade",
    tangerine: "before:bg-tangerine",
    brick: "before:bg-brick",
    ochre: "before:bg-ochre",
  }[tone ?? "default"];
  return (
    <div
      className={cn(
        "relative rounded-[var(--radius-card)] border border-line bg-paper-3 px-4 py-4 before:absolute before:left-4 before:top-0 before:h-[3px] before:w-8 before:rounded-b",
        accent,
        className,
      )}
    >
      <p className="eyebrow">{label}</p>
      <p className="mt-2 font-display text-[2rem] leading-none text-ink tabular">{value}</p>
      {hint && <p className="mt-2 text-xs text-muted">{hint}</p>}
    </div>
  );
}

export function DefinitionList({ items, className }: { items: { label: ReactNode; value: ReactNode }[]; className?: string }) {
  return (
    <dl className={cn("divide-y divide-line", className)}>
      {items.map((it, i) => (
        <div key={i} className="flex items-start justify-between gap-4 py-2.5 text-sm">
          <dt className="text-muted">{it.label}</dt>
          <dd className="text-right font-medium text-ink">{it.value}</dd>
        </div>
      ))}
    </dl>
  );
}
