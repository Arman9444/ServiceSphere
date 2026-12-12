import Link from "next/link";
import { cn } from "@/lib/cn";

/**
 * ServiceSphere mark: a sphere drawn as three tilted orbit ellipses around a
 * core, with one tangerine node — a request finding its provider.
 */
export function LogoMark({ size = 28, className, tone = "ink" }: { size?: number; className?: string; tone?: "ink" | "paper" }) {
  const stroke = tone === "paper" ? "var(--color-paper)" : "var(--color-ink)";
  return (
    <svg viewBox="0 0 32 32" width={size} height={size} className={cn("shrink-0", className)} aria-hidden>
      <circle cx="16" cy="16" r="5.2" fill="none" stroke={stroke} strokeWidth="1.6" />
      <ellipse cx="16" cy="16" rx="13" ry="5" fill="none" stroke={stroke} strokeWidth="1.3" transform="rotate(-28 16 16)" />
      <ellipse cx="16" cy="16" rx="13" ry="5" fill="none" stroke={stroke} strokeWidth="1.3" transform="rotate(32 16 16)" opacity="0.75" />
      <ellipse cx="16" cy="16" rx="13" ry="5" fill="none" stroke="var(--color-jade)" strokeWidth="1.3" transform="rotate(90 16 16)" opacity="0.9" />
      <circle cx="26.6" cy="9.2" r="2.6" fill="var(--color-tangerine)" />
    </svg>
  );
}

export function Wordmark({ className, tone = "ink" }: { className?: string; tone?: "ink" | "paper" }) {
  return (
    <span className={cn("font-display text-[1.55rem] leading-none tracking-[-0.01em]", tone === "paper" ? "text-paper" : "text-ink", className)}>
      Service<em className="italic">Sphere</em>
    </span>
  );
}

export function Logo({
  href = "/",
  className,
  tone = "ink",
  size = 28,
}: {
  href?: string | null;
  className?: string;
  tone?: "ink" | "paper";
  size?: number;
}) {
  const inner = (
    <span className={cn("inline-flex items-center gap-2", className)}>
      <LogoMark size={size} tone={tone} />
      <Wordmark tone={tone} />
    </span>
  );
  if (!href) return inner;
  return (
    <Link href={href} aria-label="ServiceSphere home" className="inline-flex rounded-md">
      {inner}
    </Link>
  );
}
