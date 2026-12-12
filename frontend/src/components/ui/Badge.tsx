import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export type Tone = "neutral" | "jade" | "tangerine" | "ochre" | "brick" | "ink" | "outline";

const tones: Record<Tone, string> = {
  neutral: "bg-paper-2 text-ink border-line",
  jade: "bg-jade-soft text-jade-deep border-jade/20",
  tangerine: "bg-tangerine-soft text-tangerine-ink border-tangerine/25",
  ochre: "bg-ochre-soft text-ochre-ink border-ochre/30",
  brick: "bg-brick-soft text-brick-ink border-brick/25",
  ink: "bg-ink text-paper border-ink",
  outline: "bg-transparent text-ink border-line-strong",
};

export function Badge({
  tone = "neutral",
  children,
  className,
  icon,
  mono,
}: {
  tone?: Tone;
  children: ReactNode;
  className?: string;
  icon?: ReactNode;
  mono?: boolean;
}) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 whitespace-nowrap rounded-full border px-2 py-0.5 text-[11.5px] font-medium leading-5",
        mono && "font-mono text-[11px] uppercase tracking-wide",
        tones[tone],
        className,
      )}
    >
      {icon}
      {children}
    </span>
  );
}

/** Small status dot + label. */
export function Dot({ tone = "jade", pulse }: { tone?: "jade" | "tangerine" | "ochre" | "brick" | "muted"; pulse?: boolean }) {
  const color = {
    jade: "bg-jade",
    tangerine: "bg-tangerine",
    ochre: "bg-ochre",
    brick: "bg-brick",
    muted: "bg-muted-2",
  }[tone];
  return (
    <span className="relative inline-flex h-2 w-2 shrink-0" aria-hidden>
      {pulse && <span className={cn("absolute inset-0 rounded-full", color)} style={{ animation: "pulse-ring 1.8s var(--ease-orbit) infinite" }} />}
      <span className={cn("relative inline-flex h-2 w-2 rounded-full", color)} />
    </span>
  );
}
