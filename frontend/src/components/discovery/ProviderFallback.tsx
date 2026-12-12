"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "@/lib/api/client";
import type { ProviderProfile } from "@/lib/api/types";
import { ProviderCard } from "@/components/catalog/Cards";
import { Pagination } from "@/components/ui/Misc";
import { EmptyState, ErrorState, Skeleton } from "@/components/ui/States";
import { SectionLabel } from "@/components/ui/Card";

const SORT_MAP: Record<string, string | undefined> = { rating: "rating", popular: "popular", newest: "newest" };

/**
 * Real-data fallback while service search (GET /services) is not on this server:
 * browse verified providers with the live GET /providers endpoint.
 */
export function ProviderFallback({ q, city, category, minRating, sort }: { q: string; city: string; category: string; minRating: string; sort: string }) {
  const [page, setPage] = useState(1);
  const pageSize = 12;
  const query = useQuery({
    queryKey: ["providers", "browse", q, city, category, minRating, sort, page],
    queryFn: () =>
      api.get<ProviderProfile[]>("/providers", {
        q: q || undefined,
        city: city || undefined,
        category: category || undefined,
        min_rating: minRating || undefined,
        sort: SORT_MAP[sort],
        page,
        page_size: pageSize,
      }),
  });

  return (
    <section aria-labelledby="fallback-title" className="mt-8">
      <SectionLabel n="02">Browse verified providers</SectionLabel>
      <h2 id="fallback-title" className="mt-2 font-display text-3xl">
        Meanwhile, these verified providers match your filters
      </h2>
      <p className="mt-1 text-sm text-muted">Live data from the provider directory. Open a profile to see their services and book.</p>
      <div className="mt-5" aria-live="polite">
        {query.isPending ? (
          <div className="grid gap-4 sm:grid-cols-2">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-32" />
            ))}
          </div>
        ) : query.isError ? (
          <ErrorState error={query.error} retry={() => void query.refetch()} />
        ) : !query.data.data?.length ? (
          <EmptyState title="No providers match" description="Try a different city or category, or clear the search text." />
        ) : (
          <>
            <p className="mb-3 font-mono text-xs text-muted">{query.data.meta?.total ?? query.data.data.length} providers</p>
            <div className="grid gap-4 sm:grid-cols-2">
              {query.data.data.map((p) => (
                <ProviderCard key={p.id} provider={p} />
              ))}
            </div>
            <Pagination page={page} pageSize={pageSize} total={query.data.meta?.total} onPage={setPage} />
          </>
        )}
      </div>
    </section>
  );
}
