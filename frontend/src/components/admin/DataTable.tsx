"use client";

import type { KeyboardEvent, ReactNode } from "react";
import { cn } from "@/lib/cn";
import { Skeleton } from "@/components/ui/States";

export interface Column<T> {
  key: string;
  header: ReactNode;
  cell: (row: T) => ReactNode;
  className?: string;
  align?: "left" | "right" | "center";
  /** Mono + tabular numerals (refs, money, ids). */
  mono?: boolean;
  /** Hide below the md breakpoint to keep mobile tables readable. */
  hideOnMobile?: boolean;
}

/**
 * Dense, responsive ops table: horizontal scroll on narrow screens, sticky
 * header, mono columns for references and money, optional clickable rows
 * (keyboard accessible).
 */
export function DataTable<T>({
  columns,
  rows,
  rowKey,
  onRowClick,
  rowLabel,
  loading,
  empty,
  caption,
  className,
  maxHeight,
  rowClassName,
}: {
  columns: Column<T>[];
  rows: T[] | undefined;
  rowKey: (row: T) => string;
  onRowClick?: (row: T) => void;
  rowLabel?: (row: T) => string;
  loading?: boolean;
  empty?: ReactNode;
  caption?: string;
  className?: string;
  maxHeight?: number;
  rowClassName?: (row: T) => string | undefined;
}) {
  const alignClass = (a?: Column<T>["align"]) => (a === "right" ? "text-right" : a === "center" ? "text-center" : "text-left");

  if (!loading && rows && rows.length === 0 && empty) return <>{empty}</>;

  return (
    // The wrapper scrolls (wide tables on small screens, maxHeight); it must be reachable by
    // keyboard so the hidden columns/rows can be scrolled into view without a mouse.
    <div
      className={cn("relative overflow-auto rounded-[var(--radius-card)] border border-line bg-paper-3", className)}
      style={maxHeight ? { maxHeight } : undefined}
      tabIndex={0}
      role="region"
      aria-label={caption ?? "Table"}
    >
      <table className="w-full min-w-[640px] border-collapse text-sm">
        {caption && <caption className="sr-only">{caption}</caption>}
        <thead className="sticky top-0 z-[1] bg-paper-2/95 backdrop-blur-sm">
          <tr>
            {columns.map((c) => (
              <th
                key={c.key}
                scope="col"
                className={cn(
                  "whitespace-nowrap border-b border-line px-3 py-2.5 font-mono text-[10.5px] font-normal uppercase tracking-[0.1em] text-muted",
                  alignClass(c.align),
                  c.hideOnMobile && "hidden md:table-cell",
                )}
              >
                {c.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {loading &&
            Array.from({ length: 5 }).map((_, i) => (
              <tr key={`sk-${i}`} className="border-b border-line/70">
                {columns.map((c) => (
                  <td key={c.key} className={cn("px-3 py-3", c.hideOnMobile && "hidden md:table-cell")}>
                    <Skeleton className="h-4 w-full max-w-[160px]" />
                  </td>
                ))}
              </tr>
            ))}
          {!loading &&
            rows?.map((row) => {
              const clickable = Boolean(onRowClick);
              const onKey = (e: KeyboardEvent<HTMLTableRowElement>) => {
                if (clickable && (e.key === "Enter" || e.key === " ")) {
                  e.preventDefault();
                  onRowClick?.(row);
                }
              };
              return (
                <tr
                  key={rowKey(row)}
                  onClick={clickable ? () => onRowClick?.(row) : undefined}
                  onKeyDown={clickable ? onKey : undefined}
                  tabIndex={clickable ? 0 : undefined}
                  aria-label={clickable && rowLabel ? rowLabel(row) : undefined}
                  className={cn(
                    "border-b border-line/70 align-top last:border-0",
                    clickable && "cursor-pointer transition-colors hover:bg-paper-2/60 focus-visible:bg-paper-2/60",
                    rowClassName?.(row),
                  )}
                >
                  {columns.map((c) => (
                    <td
                      key={c.key}
                      className={cn(
                        "px-3 py-2.5 text-ink",
                        alignClass(c.align),
                        c.mono && "font-mono text-[12.5px] tabular",
                        c.hideOnMobile && "hidden md:table-cell",
                        c.className,
                      )}
                    >
                      {c.cell(row)}
                    </td>
                  ))}
                </tr>
              );
            })}
        </tbody>
      </table>
    </div>
  );
}
