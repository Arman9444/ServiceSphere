"use client";

import { useQuery } from "@tanstack/react-query";
import { BadgeCheck, Plus, Search, X } from "lucide-react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useState, type ReactNode } from "react";
import { api } from "@/lib/api/client";
import type { ProviderProfile } from "@/lib/api/types";
import { formatDuration, formatMoney } from "@/lib/format";
import { cn } from "@/lib/cn";
import { Badge } from "@/components/ui/Badge";
import { SectionLabel } from "@/components/ui/Card";
import { Avatar, Stars } from "@/components/ui/Misc";
import { EmptyState, ErrorState, Skeleton } from "@/components/ui/States";
import { useDebounced } from "./hooks";

const MAX = 4;

interface Row {
  label: string;
  hint?: string;
  /** Numeric value used to find the best provider; undefined = not compared. */
  value?: (p: ProviderProfile) => number | null;
  better?: "high" | "low";
  render: (p: ProviderProfile) => ReactNode;
}

const ROWS: Row[] = [
  {
    label: "Rating",
    value: (p) => (p.rating_count ? p.rating_avg : null),
    better: "high",
    render: (p) =>
      p.rating_count ? (
        <span className="inline-flex flex-col gap-0.5">
          <span className="font-mono">{p.rating_avg.toFixed(2)}</span>
          <Stars value={p.rating_avg} size={11} />
        </span>
      ) : (
        <span className="text-muted">No reviews</span>
      ),
  },
  { label: "Reviews", value: (p) => p.rating_count, better: "high", render: (p) => <span className="font-mono">{p.rating_count}</span> },
  { label: "Completed jobs", value: (p) => p.completed_bookings, better: "high", render: (p) => <span className="font-mono">{p.completed_bookings}</span> },
  { label: "Experience", value: (p) => p.years_experience, better: "high", render: (p) => <span className="font-mono">{p.years_experience} yrs</span> },
  {
    label: "Starting price",
    value: (p) => p.min_price_cents,
    better: "low",
    render: (p) => <span className="font-mono">{p.min_price_cents !== null ? formatMoney(p.min_price_cents) : "—"}</span>,
  },
  {
    label: "Minimum notice",
    hint: "How far ahead you must book",
    value: (p) => p.min_notice_minutes,
    better: "low",
    render: (p) => formatDuration(p.min_notice_minutes),
  },
  {
    label: "Books ahead",
    hint: "How far into the future you can book",
    value: (p) => p.booking_horizon_days,
    better: "high",
    render: (p) => `${p.booking_horizon_days} days`,
  },
  {
    label: "Verification",
    render: (p) =>
      p.verification_status === "approved" ? (
        <Badge tone="jade" icon={<BadgeCheck size={12} aria-hidden />}>
          Verified
        </Badge>
      ) : (
        <Badge tone="ochre">{p.verification_status}</Badge>
      ),
  },
  { label: "Categories", render: (p) => p.categories?.join(", ") || "—" },
  { label: "City", render: (p) => p.city },
  { label: "Service areas", render: (p) => p.service_areas?.join(", ") || "—" },
];

function bestIds(row: Row, providers: ProviderProfile[]): Set<string> {
  if (!row.value || providers.length < 2) return new Set();
  const vals = providers.map((p) => ({ id: p.id, v: row.value!(p) })).filter((x): x is { id: string; v: number } => x.v !== null && x.v !== undefined);
  if (vals.length < 2) return new Set();
  const target = row.better === "low" ? Math.min(...vals.map((x) => x.v)) : Math.max(...vals.map((x) => x.v));
  if (vals.every((x) => x.v === target)) return new Set(); // all equal: nothing stands out
  return new Set(vals.filter((x) => x.v === target).map((x) => x.id));
}

export function CompareView() {
  const sp = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const ids = (sp.get("ids") ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean)
    .slice(0, MAX);

  const setIds = (next: string[]) => {
    const unique = Array.from(new Set(next)).slice(0, MAX);
    router.replace(unique.length ? `${pathname}?ids=${unique.join(",")}` : pathname, { scroll: false });
  };

  const compare = useQuery({
    queryKey: ["providers", "compare", ids.join(",")],
    queryFn: async () => (await api.get<ProviderProfile[]>("/providers/compare", { ids: ids.join(",") })).data ?? [],
    enabled: ids.length > 0,
    placeholderData: (prev) => prev,
  });
  // Keep the order the user chose.
  const providers = ids.map((id) => compare.data?.find((p) => p.id === id)).filter((p): p is ProviderProfile => Boolean(p));

  return (
    <div className="mx-auto max-w-[1240px] px-4 pb-24 pt-10 sm:px-6">
      <header className="border-b border-line pb-8">
        <SectionLabel n="01">Compare</SectionLabel>
        <h1 className="mt-3 font-display text-display-md">
          Side by side, <em className="text-jade">on the facts.</em>
        </h1>
        <p className="mt-3 max-w-2xl text-[15px] text-muted">
          Compare up to {MAX} verified providers using the numbers on their profiles. A <span className="inline-flex translate-y-[-1px] items-center"><span className="mx-1 h-2 w-2 rounded-full bg-jade" aria-hidden /></span> marks the best value in each numeric row
          — highest rating, most reviews, most jobs, most experience and longest booking window; lowest starting price and shortest notice. Ties are all marked; rows where everyone is equal are not.
        </p>
      </header>

      <AddProvider disabled={ids.length >= MAX} exclude={ids} onAdd={(id) => setIds([...ids, id])} />

      <div className="mt-8" aria-live="polite">
        {ids.length === 0 ? (
          <Suggestions onAdd={(id) => setIds([...ids, id])} />
        ) : compare.isPending ? (
          <Skeleton className="h-96" />
        ) : compare.isError ? (
          <ErrorState error={compare.error} retry={() => void compare.refetch()} />
        ) : !providers.length ? (
          <EmptyState title="Those providers couldn’t be found" description="They may no longer be listed. Add providers with the search above." />
        ) : (
          <div className="overflow-x-auto rounded-[var(--radius-card)] border border-line bg-paper-3">
            <table className="w-full min-w-[640px] border-collapse text-left text-sm">
              <caption className="sr-only">Provider comparison. Best values in each numeric row are marked “best”.</caption>
              <thead>
                <tr className="border-b border-line">
                  <th scope="col" className="sticky left-0 z-10 w-[150px] bg-paper-3 px-4 py-4 align-bottom">
                    <span className="eyebrow">Provider</span>
                  </th>
                  {providers.map((p) => (
                    <th key={p.id} scope="col" className="min-w-[170px] px-4 py-4 align-top font-normal">
                      <div className="flex items-start justify-between gap-2">
                        <Link href={`/providers/${p.slug}`} className="group flex min-w-0 items-center gap-2.5">
                          <Avatar name={p.business_name} src={p.avatar_url} size={36} />
                          <span className="min-w-0 font-display text-lg leading-tight group-hover:text-jade">{p.business_name}</span>
                        </Link>
                        <button
                          type="button"
                          onClick={() => setIds(ids.filter((x) => x !== p.id))}
                          aria-label={`Remove ${p.business_name} from comparison`}
                          className="shrink-0 rounded-full p-1 text-muted hover:bg-paper-2 hover:text-ink"
                        >
                          <X size={14} aria-hidden />
                        </button>
                      </div>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {ROWS.map((row) => {
                  const best = bestIds(row, providers);
                  return (
                    <tr key={row.label} className="border-b border-line/70 last:border-0">
                      <th scope="row" className="sticky left-0 z-10 bg-paper-3 px-4 py-3 align-top font-normal">
                        <span className="block text-ink">{row.label}</span>
                        {row.hint && <span className="block text-[11px] text-muted">{row.hint}</span>}
                      </th>
                      {providers.map((p) => {
                        const isBest = best.has(p.id);
                        return (
                          <td key={p.id} className={cn("px-4 py-3 align-top", isBest && "bg-jade-soft/40")}>
                            <span className="inline-flex items-start gap-2">
                              {isBest && <span className="mt-1.5 h-2 w-2 shrink-0 rounded-full bg-jade" aria-hidden />}
                              <span className={cn(isBest && "font-medium text-jade-deep")}>{row.render(p)}</span>
                              {isBest && <span className="sr-only">(best)</span>}
                            </span>
                          </td>
                        );
                      })}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}

function AddProvider({ disabled, exclude, onAdd }: { disabled: boolean; exclude: string[]; onAdd: (id: string) => void }) {
  const [term, setTerm] = useState("");
  const q = useDebounced(term.trim(), 250);
  const results = useQuery({
    queryKey: ["providers", "search", q],
    queryFn: async () => (await api.get<ProviderProfile[]>("/providers", { q, page_size: 6 })).data ?? [],
    enabled: q.length >= 2,
  });
  const list = (results.data ?? []).filter((p) => !exclude.includes(p.id));
  return (
    <div className="mt-6 max-w-xl">
      <label htmlFor="compare-search" className="eyebrow mb-2 block">
        Add a provider {disabled ? `(maximum ${MAX} reached)` : ""}
      </label>
      <div className="relative">
        <Search size={16} className="pointer-events-none absolute left-4 top-1/2 -translate-y-1/2 text-muted" aria-hidden />
        <input
          id="compare-search"
          type="search"
          disabled={disabled}
          value={term}
          onChange={(e) => setTerm(e.target.value)}
          placeholder="Search providers by name…"
          className="h-11 w-full rounded-full border border-line bg-paper-3 pl-10 pr-4 text-[15px] focus:border-jade focus:outline-none focus:ring-2 focus:ring-jade/25 disabled:opacity-50"
        />
      </div>
      {q.length >= 2 && !disabled && (
        <ul className="mt-2 divide-y divide-line rounded-2xl border border-line bg-paper-3" aria-label="Matching providers">
          {results.isPending && <li className="px-4 py-3 text-sm text-muted">Searching…</li>}
          {results.isSuccess && !list.length && <li className="px-4 py-3 text-sm text-muted">No matching providers.</li>}
          {list.map((p) => (
            <li key={p.id} className="flex items-center justify-between gap-3 px-4 py-2.5">
              <span className="min-w-0">
                <span className="block truncate text-sm font-medium">{p.business_name}</span>
                <span className="block truncate text-xs text-muted">
                  {p.categories?.join(", ")} · {p.city}
                </span>
              </span>
              <button
                type="button"
                onClick={() => {
                  onAdd(p.id);
                  setTerm("");
                }}
                className="inline-flex shrink-0 items-center gap-1 rounded-full border border-ink px-3 py-1 text-xs font-medium hover:bg-ink hover:text-paper"
              >
                <Plus size={12} aria-hidden /> Add
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function Suggestions({ onAdd }: { onAdd: (id: string) => void }) {
  const top = useQuery({
    queryKey: ["providers", "top"],
    queryFn: async () => (await api.get<ProviderProfile[]>("/providers", { sort: "rating", page_size: 8 })).data ?? [],
  });
  return (
    <div>
      <EmptyState title="Pick providers to compare" description="Search above, or start with some of the highest-rated verified providers below." />
      {top.data && (
        <ul className="mt-6 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          {top.data.map((p) => (
            <li key={p.id}>
              <button
                type="button"
                onClick={() => onAdd(p.id)}
                className="card-lift flex w-full items-center gap-3 rounded-[var(--radius-card)] border border-line bg-paper-3 p-3 text-left"
              >
                <Avatar name={p.business_name} size={36} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium">{p.business_name}</span>
                  <span className="block truncate text-xs text-muted">{p.categories?.join(", ")}</span>
                </span>
                <Plus size={16} className="text-jade" aria-hidden />
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
