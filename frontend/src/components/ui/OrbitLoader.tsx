import { cn } from "@/lib/cn";

/**
 * Orbiting-dots loader (the "thinking" motif). CSS-only; the global
 * reduced-motion rule freezes it into a static three-dot mark.
 */
export function OrbitLoader({
  size = 18,
  tone = "ink",
  label,
  className,
}: {
  size?: number;
  tone?: "ink" | "paper" | "jade";
  label?: string;
  className?: string;
}) {
  const color = tone === "paper" ? "bg-paper" : tone === "jade" ? "bg-jade" : "bg-ink";
  const dot = Math.max(3, Math.round(size / 5));
  return (
    <span
      role={label ? "status" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cn("relative inline-block shrink-0", className)}
      style={{ width: size, height: size }}
    >
      <span className="absolute inset-0 rounded-full border border-current opacity-20" />
      {[0, 1, 2].map((i) => (
        <span
          key={i}
          className="absolute left-1/2 top-1/2"
          style={{
            animation: `orbit-dot ${1.1 + i * 0.25}s linear infinite`,
            animationDelay: `${-i * 0.35}s`,
            marginLeft: -dot / 2,
            marginTop: -dot / 2,
          }}
        >
          <span
            className={cn("block rounded-full", i === 0 ? "bg-tangerine" : color)}
            style={{ width: dot, height: dot, transform: `translateX(${size / 2 - dot}px)` }}
          />
        </span>
      ))}
    </span>
  );
}

/** Three dots orbiting — used for the assistant's "thinking" state. */
export function ThinkingDots({ label = "Thinking" }: { label?: string }) {
  return (
    <span className="inline-flex items-center gap-2 text-sm text-muted" role="status">
      <OrbitLoader size={20} />
      <span>{label}…</span>
    </span>
  );
}
