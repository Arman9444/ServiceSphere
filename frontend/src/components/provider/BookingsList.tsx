"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useEffect, useState } from "react";
import { api } from "@/lib/api/client";
import type { Booking } from "@/lib/api/types";
import { tzLabel } from "@/lib/format";
import { BookingRow } from "@/components/booking/BookingRow";
import { PageHeader } from "@/components/ui/Card";
import { Input } from "@/components/ui/Field";
import { Pagination, Tabs } from "@/components/ui/Misc";
import { EmptyState, ErrorState, SkeletonRows } from "@/components/ui/States";
import { useProviderTz } from "./shared";

type TabKey = "requests" | "upcoming" | "completed" | "closed" | "disputed" | "all";

const TABS: { value: TabKey; label: string; status?: string; upcoming?: boolean; empty: string }[] = [
  { value: "requests", label: "Requests", status: "pending", empty: "No requests waiting for an answer." },
  { value: "upcoming", label: "Upcoming", status: "accepted,confirmed,in_progress", upcoming: true, empty: "Nothing scheduled." },
  { value: "completed", label: "Completed", status: "completed", empty: "No completed jobs yet." },
  { value: "closed", label: "Closed", status: "cancelled,rejected,expired", empty: "No cancelled, rejected or expired bookings." },
  { value: "disputed", label: "Disputed", status: "disputed", empty: "No disputes — good news." },
  { value: "all", label: "All", empty: "No bookings yet." },
];

const PAGE_SIZE = 15;

export function ProviderBookingsList() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const tz = useProviderTz();

  const tab = (TABS.find((t) => t.value === params.get("tab"))?.value ?? "requests") as TabKey;
  const page = Math.max(1, Number(params.get("page") ?? 1) || 1);
  const q = params.get("q") ?? "";
  const [search, setSearch] = useState(q);

  const update = (next: Partial<{ tab: TabKey; page: number; q: string }>) => {
    const sp = new URLSearchParams(params.toString());
    if (next.tab !== undefined) sp.set("tab", next.tab);
    if (next.q !== undefined) {
      if (next.q) sp.set("q", next.q);
      else sp.delete("q");
    }
    if (next.page !== undefined) {
      if (next.page > 1) sp.set("page", String(next.page));
      else sp.delete("page");
    }
    router.replace(`${pathname}?${sp.toString()}`, { scroll: false });
  };

  // Debounced search → URL.
  useEffect(() => {
    if (search === q) return;
    const t = setTimeout(() => {
      const sp = new URLSearchParams(params.toString());
      if (search) sp.set("q", search);
      else sp.delete("q");
      sp.delete("page");
      router.replace(`${pathname}?${sp.toString()}`, { scroll: false });
    }, 350);
    return () => clearTimeout(t);
  }, [search, q, params, pathname, router]);

  const def = TABS.find((t) => t.value === tab)!;
  const list = useQuery({
    queryKey: ["bookings", "provider", "list", tab, q, page],
    queryFn: () =>
      api.get<Booking[]>("/bookings", {
        status: def.status,
        q: q || undefined,
        page,
        page_size: PAGE_SIZE,
        from: def.upcoming ? new Date(Date.now() - 24 * 3_600_000).toISOString() : undefined,
      }),
    placeholderData: keepPreviousData,
  });

  return (
    <div>
      <PageHeader eyebrow="Bookings" title="Your schedule" description={`Accept requests, start and complete jobs. All times in ${tzLabel(tz)}.`} />
      <div className="mb-4 flex flex-col gap-3 md:flex-row md:items-end md:justify-between">
        <Tabs label="Booking status" value={tab} onChange={(v) => update({ tab: v, page: 1 })} tabs={TABS.map((t) => ({ value: t.value, label: t.label }))} className="md:flex-1" />
        <div className="relative md:w-72">
          <Search size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-muted" aria-hidden />
          <label htmlFor="booking-search" className="sr-only">
            Search bookings
          </label>
          <Input id="booking-search" type="search" value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Reference, service or customer" className="pl-10" />
        </div>
      </div>

      <div aria-live="polite" aria-busy={list.isFetching}>
        {list.isPending ? (
          <SkeletonRows rows={5} />
        ) : list.isError ? (
          <ErrorState error={list.error} retry={() => void list.refetch()} />
        ) : !list.data.data.length ? (
          <EmptyState title={q ? "No matches" : "Nothing here"} description={q ? `No bookings match “${q}”.` : def.empty} />
        ) : (
          <>
            <ul className="divide-y divide-line/70 rounded-[var(--radius-card)] border border-line bg-paper-3/40 p-1.5">
              {list.data.data.map((b) => (
                <li key={b.id}>
                  <BookingRow booking={b} href={`/provider/bookings/${b.id}`} perspective="provider" />
                </li>
              ))}
            </ul>
            <Pagination page={page} pageSize={PAGE_SIZE} total={list.data.meta?.total} onPage={(p) => update({ page: p })} />
          </>
        )}
      </div>
    </div>
  );
}
