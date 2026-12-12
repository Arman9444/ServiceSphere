import type { ReactNode } from "react";
import { cn } from "@/lib/cn";
import { isApiError, isNotImplemented } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";

export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden className={cn("skeleton rounded-lg", className)} />;
}

export function SkeletonRows({ rows = 4, className }: { rows?: number; className?: string }) {
  return (
    <div className={cn("space-y-3", className)} role="status" aria-label="Loading">
      {Array.from({ length: rows }).map((_, i) => (
        <Skeleton key={i} className="h-14 w-full" />
      ))}
    </div>
  );
}

/** Small orbit glyph used in empty / unavailable states. */
function OrbitGlyph({ tone = "jade" }: { tone?: "jade" | "tangerine" | "muted" }) {
  const node = tone === "tangerine" ? "var(--color-tangerine)" : tone === "muted" ? "var(--color-muted-2)" : "var(--color-jade)";
  return (
    <svg viewBox="0 0 64 64" className="h-14 w-14" aria-hidden>
      <ellipse cx="32" cy="32" rx="26" ry="10" fill="none" stroke="var(--color-line-strong)" transform="rotate(-24 32 32)" />
      <ellipse cx="32" cy="32" rx="26" ry="10" fill="none" stroke="var(--color-line-strong)" transform="rotate(36 32 32)" strokeDasharray="2 3" />
      <circle cx="32" cy="32" r="9" fill="none" stroke="var(--color-ink)" strokeWidth="1.2" />
      <circle cx="54" cy="22" r="3.5" fill={node} />
    </svg>
  );
}

export function EmptyState({
  title,
  description,
  action,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex flex-col items-center justify-center rounded-[var(--radius-card)] border border-dashed border-line-strong px-6 py-12 text-center", className)}>
      <OrbitGlyph tone="muted" />
      <h3 className="mt-4 font-display text-2xl text-ink">{title}</h3>
      {description && <p className="mt-1.5 max-w-md text-sm text-muted">{description}</p>}
      {action && <div className="mt-5">{action}</div>}
    </div>
  );
}

/**
 * Honest state for contract endpoints that this server has not shipped yet.
 * Never replaced with placeholder numbers.
 */
export function FeatureUnavailable({
  feature,
  endpoint,
  className,
  compact,
}: {
  feature: string;
  endpoint?: string;
  className?: string;
  compact?: boolean;
}) {
  return (
    <div
      role="note"
      className={cn(
        "relative overflow-hidden rounded-[var(--radius-card)] border border-line bg-paper-2/60",
        compact ? "px-4 py-4" : "px-6 py-10",
        className,
      )}
    >
      <div className={cn("flex gap-4", compact ? "items-center" : "flex-col items-center text-center")}>
        <OrbitGlyph tone="tangerine" />
        <div>
          <p className="eyebrow">Not on this server yet</p>
          <h3 className={cn("font-display text-ink", compact ? "text-lg" : "mt-1 text-2xl")}>{feature} is not available on this server yet</h3>
          <p className="mt-1 max-w-lg text-sm text-muted">
            The endpoint is part of the ServiceSphere API contract and is still being rolled out. Nothing is shown here rather than placeholder data.
          </p>
          {endpoint && <p className="mt-2 font-mono text-[11px] text-muted-2">{endpoint}</p>}
        </div>
      </div>
    </div>
  );
}

export function ErrorState({ error, retry, className, title = "We couldn't load this" }: { error: unknown; retry?: () => void; className?: string; title?: string }) {
  const requestId = isApiError(error) ? error.requestId : undefined;
  return (
    <div role="alert" className={cn("rounded-[var(--radius-card)] border border-brick/25 bg-brick-soft/60 px-5 py-5", className)}>
      <p className="font-display text-xl text-brick">{title}</p>
      <p className="mt-1 text-sm text-ink/80">{errorMessage(error)}</p>
      <div className="mt-3 flex flex-wrap items-center gap-3">
        {retry && (
          <button type="button" onClick={retry} className="text-sm font-medium text-ink underline underline-offset-4 hover:text-jade">
            Try again
          </button>
        )}
        {requestId && <span className="font-mono text-[11px] text-muted">request {requestId}</span>}
      </div>
    </div>
  );
}

/**
 * Renders the right state for a React Query result: loading skeleton,
 * "not on this server yet", error, or children with data.
 */
export function QueryState<T>({
  query,
  feature,
  endpoint,
  loading,
  children,
  empty,
  isEmpty,
}: {
  query: { isPending: boolean; isError: boolean; error: unknown; data: T | undefined; refetch: () => unknown };
  feature: string;
  endpoint?: string;
  loading?: ReactNode;
  children: (data: T) => ReactNode;
  empty?: ReactNode;
  isEmpty?: (data: T) => boolean;
}) {
  if (query.isPending) return <>{loading ?? <SkeletonRows rows={3} />}</>;
  if (query.isError) {
    if (isNotImplemented(query.error)) return <FeatureUnavailable feature={feature} endpoint={endpoint} />;
    return <ErrorState error={query.error} retry={() => void query.refetch()} />;
  }
  const data = query.data as T;
  if (empty && isEmpty?.(data)) return <>{empty}</>;
  return <>{children(data)}</>;
}
