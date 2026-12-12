"use client";

import { useQuery } from "@tanstack/react-query";
import { CalendarDays } from "lucide-react";
import Link from "next/link";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, isNotImplemented } from "@/lib/api/client";
import type { DaySlots, Listing, ListingImage, Recommendation } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { dayParts, formatTime, tzLabel } from "@/lib/format";
import { cn } from "@/lib/cn";
import { EngineBadge } from "@/components/ai/AI";
import { ServiceCard, ServiceCover } from "@/components/catalog/Cards";
import { Badge } from "@/components/ui/Badge";
import { ErrorState, FeatureUnavailable, Skeleton } from "@/components/ui/States";

/** Next days with free slots (GET /services/{id}/next-available), in provider time. */
export function NextAvailable({ serviceId, slug, timezone }: { serviceId: string; slug: string; timezone: string }) {
  const q = useQuery({
    queryKey: ["next-available", serviceId],
    queryFn: async () => (await api.get<DaySlots[]>(`/services/${serviceId}/next-available`, { days: 21 })).data ?? [],
  });
  return (
    <div>
      <p className="eyebrow mb-2 flex items-center gap-1.5">
        <CalendarDays size={12} aria-hidden /> Next available
      </p>
      {q.isPending ? (
        <div className="space-y-2">
          <Skeleton className="h-9" />
          <Skeleton className="h-9" />
        </div>
      ) : q.isError ? (
        <p className="text-sm text-muted">Availability couldn’t be loaded right now.</p>
      ) : !q.data.length ? (
        <p className="text-sm text-muted">No free slots in the next three weeks.</p>
      ) : (
        <ul className="space-y-1.5">
          {q.data.slice(0, 3).map((d) => {
            const parts = dayParts(d.date);
            return (
              <li key={d.date}>
                <Link
                  href={`/services/${slug}/book?date=${d.date}`}
                  className="flex items-center justify-between gap-3 rounded-xl border border-line px-3 py-2 text-sm transition-colors hover:border-jade"
                >
                  <span className="font-medium">
                    {parts.weekday} {parts.day} {parts.month}
                  </span>
                  <span className="font-mono text-xs text-muted">
                    {d.slots.slice(0, 3).map((s) => formatTime(s.start, d.timezone)).join(" · ")}
                    {d.slots.length > 3 ? ` +${d.slots.length - 3}` : ""}
                  </span>
                </Link>
              </li>
            );
          })}
        </ul>
      )}
      <p className="mt-2 text-[11px] text-muted">Times in {tzLabel(q.data?.[0]?.timezone ?? timezone)}</p>
    </div>
  );
}

/** Image gallery; seeded listings have none, so the generated cover is the hero. */
export function ServiceGallery({ listing }: { listing: Pick<Listing, "images" | "title" | "category_slug"> }) {
  const [active, setActive] = useState(0);
  const images: ListingImage[] = listing.images ?? [];
  if (!images.length) {
    return (
      <div className="aspect-[16/10] overflow-hidden rounded-[var(--radius-card)] border border-line">
        <ServiceCover listing={listing} />
      </div>
    );
  }
  const current = images[Math.min(active, images.length - 1)];
  return (
    <div>
      <div className="aspect-[16/10] overflow-hidden rounded-[var(--radius-card)] border border-line bg-paper-2">
        {/* eslint-disable-next-line @next/next/no-img-element -- uploads are served through the /uploads rewrite */}
        <img src={current.url} alt={current.alt_text || listing.title} className="h-full w-full object-cover" />
      </div>
      {images.length > 1 && (
        <ul className="mt-3 flex gap-2 overflow-x-auto" aria-label="Gallery thumbnails">
          {images.map((img, i) => (
            <li key={img.id}>
              <button
                type="button"
                onClick={() => setActive(i)}
                aria-label={`Show image ${i + 1}`}
                aria-current={i === active}
                className={cn("h-16 w-24 overflow-hidden rounded-lg border-2", i === active ? "border-jade" : "border-transparent opacity-70 hover:opacity-100")}
              >
                {/* eslint-disable-next-line @next/next/no-img-element -- uploads are served through the /uploads rewrite */}
                <img src={img.url} alt="" className="h-full w-full object-cover" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

const STRATEGY_LABEL: Record<string, string> = {
  content: "Similar content",
  collaborative: "Booked together",
  popularity: "Popular",
  hybrid: "Blended",
};

/** "Similar services" via GET /recommendations?service_id=. */
export function SimilarServices({ serviceId }: { serviceId: string }) {
  const { user } = useSession();
  const q = useQuery({
    queryKey: ["recommendations", "similar", serviceId],
    queryFn: () => api.get<Recommendation[]>("/recommendations", { service_id: serviceId, limit: 6 }),
  });
  const logged = useRef(false);

  const items = useMemo(() => q.data?.data ?? [], [q.data]);
  const engine = (q.data?.meta?.engine as string | undefined) ?? undefined;

  useEffect(() => {
    if (!user || logged.current || !items.length) return;
    logged.current = true;
    items.forEach((r, i) => {
      api.post("/recommendations/events", { service_id: r.service.id, event: "impression", strategy: r.strategy, position: i }).catch(() => undefined);
    });
  }, [user, items]);

  if (q.isPending) {
    return (
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {Array.from({ length: 3 }).map((_, i) => (
          <Skeleton key={i} className="h-64" />
        ))}
      </div>
    );
  }
  if (q.isError) {
    if (isNotImplemented(q.error)) return <FeatureUnavailable feature="Similar services" endpoint="GET /api/v1/recommendations" compact />;
    return <ErrorState error={q.error} retry={() => void q.refetch()} />;
  }
  if (!items.length) return <p className="text-sm text-muted">No similar services yet.</p>;

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-2 text-xs text-muted">
        {engine && (
          <>
            Recommended by <EngineBadge engine={engine} />
          </>
        )}
        {q.data?.meta?.cold_start ? <Badge tone="outline">Cold start: based on popularity</Badge> : null}
      </div>
      <ul className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {items.map((r, i) => (
          <li
            key={r.service.id}
            className="flex"
            onClickCapture={() => {
              if (user) api.post("/recommendations/events", { service_id: r.service.id, event: "click", strategy: r.strategy, position: i }).catch(() => undefined);
            }}
          >
            <div className="flex w-full flex-col">
              <ServiceCard
                listing={r.service}
                reasons={r.reasons}
                footer={
                  <p className="border-t border-line px-4 py-2 font-mono text-[10.5px] uppercase tracking-wider text-muted">
                    {STRATEGY_LABEL[r.strategy] ?? r.strategy} · match {Math.round(r.score * 100)}%
                  </p>
                }
              />
            </div>
          </li>
        ))}
      </ul>
    </div>
  );
}
