"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Search, X } from "lucide-react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useEffect, useState } from "react";
import { api } from "@/lib/api/client";
import type { Booking } from "@/lib/api/types";
import { BookingRow } from "@/components/booking/BookingRow";
import { ButtonLink } from "@/components/ui/Button";
import { PageHeader } from "@/components/ui/Card";
import { Input } from "@/components/ui/Field";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, ErrorState, SkeletonRows } from "@/components/ui/States";
import { BOOKING_TABS, isBookingTab, TAB_STATUS, useDebounced, type BookingTab } from "./util";

const PAGE_SIZE = 10;

export function BookingsList() {
  const router = useRouter();
  const pathname = usePathname();
  const params = useSearchParams();
  const tabParam = params.get("tab");
  const tab: BookingTab = isBookingTab(tabParam) ? tabParam : "all";
  const page = Math.max(1, Number(params.get("page")) || 1);
  const urlQ = params.get("q") ?? "";
  const [text, setText] = useState(urlQ);
  const q = useDebounced(text.trim(), 300);

  const setParams = (next: Record<string, string | null>) => {
    const sp = new URLSearchParams(params.toString());
    for (const [k, v] of Object.entries(next)) {
      if (v === null || v === "" || (k === "tab" && v === "all") || (k === "page" && v === "1")) sp.delete(k);
      else sp.set(k, v);
    }
    const s = sp.toString();
    router.replace(s ? `${pathname}?${s}` : pathname, { scroll: false });
  };

  // Keep the URL in sync with the debounced search text.
  useEffect(() => {
    if (q !== urlQ) setParams({ q, page: "1" });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only react to the debounced value
  }, [q]);

  const query = useQuery({
    queryKey: ["bookings", "list", tab, urlQ, page],
    queryFn: () => api.get<Booking[]>("/bookings", { status: TAB_STATUS[tab], q: urlQ, page, page_size: PAGE_SIZE }),
    placeholderData: keepPreviousData,
  });

  const items = query.data?.data ?? [];
  const total = Number(query.data?.meta?.total ?? 0);

  return (
    <div>
      <PageHeader
        eyebrow="Bookings"
        title="Your bookings"
        description="Every booking with its live status. Times are shown in the provider’s timezone."
        actions={<ButtonLink href="/services">Book a service</ButtonLink>}
      />

      <div className="mb-4 flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <Tabs label="Filter bookings by status" value={tab} onChange={(v) => setParams({ tab: v, page: "1" })} tabs={BOOKING_TABS} className="sm:flex-1" />
        <div className="relative sm:w-72">
          <label htmlFor="booking-search" className="sr-only">
            Search bookings
          </label>
          <Search size={15} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-muted" aria-hidden />
          <Input
            id="booking-search"
            type="search"
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Reference, service or provider"
            className="pl-9 pr-9"
          />
          {text && (
            <button type="button" onClick={() => setText("")} aria-label="Clear search" className="absolute right-2.5 top-1/2 -translate-y-1/2 rounded-full p-1 text-muted hover:text-ink">
              <X size={14} />
            </button>
          )}
        </div>
      </div>

      <div aria-live="polite" aria-busy={query.isFetching} className="sr-only">
        {query.isSuccess ? `${total} booking${total === 1 ? "" : "s"} found` : ""}
      </div>

      {query.isPending ? (
        <SkeletonRows rows={5} />
      ) : query.isError ? (
        <ErrorState error={query.error} retry={() => void query.refetch()} />
      ) : items.length === 0 ? (
        <EmptyState
          title={urlQ ? "No bookings match your search" : tab === "all" ? "No bookings yet" : `No ${tab} bookings`}
          description={urlQ ? "Try a booking reference like SS-3LE4D6, a service name or a provider." : "Find a verified provider and pick a real free slot — it takes a minute."}
          action={urlQ ? undefined : <ButtonLink href="/services">Find a service</ButtonLink>}
        />
      ) : (
        <div className={query.isPlaceholderData ? "opacity-60 transition-opacity" : "transition-opacity"}>
          <ul className="divide-y divide-line/70 rounded-[var(--radius-card)] border border-line bg-paper-3/50 p-1.5">
            {items.map((b) => (
              <li key={b.id}>
                <BookingRow booking={b} href={`/bookings/${b.id}`} />
              </li>
            ))}
          </ul>
          <Pagination page={page} pageSize={PAGE_SIZE} total={total} onPage={(p) => setParams({ page: String(p) })} />
        </div>
      )}
    </div>
  );
}
