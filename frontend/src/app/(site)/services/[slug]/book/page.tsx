import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { ArrowLeft } from "lucide-react";
import { serverApi } from "@/lib/api/server";
import type { Listing, ProviderProfile } from "@/lib/api/types";
import { BookingFlow } from "@/components/discovery/BookingFlow";
import { SectionLabel } from "@/components/ui/Card";
import { ErrorState } from "@/components/ui/States";

type Props = {
  params: Promise<{ slug: string }>;
  searchParams: Promise<Record<string, string | string[] | undefined>>;
};

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { slug } = await params;
  const res = await serverApi<Listing>(`/services/${encodeURIComponent(slug)}`, { revalidate: 60 });
  return { title: res.ok ? `Book ${res.data.title}` : "Book a service", robots: { index: false } };
}

export default async function BookPage({ params, searchParams }: Props) {
  const { slug } = await params;
  const sp = await searchParams;
  const res = await serverApi<Listing>(`/services/${encodeURIComponent(slug)}`, { revalidate: 60 });
  if (!res.ok) {
    if (res.status === 404 && !res.notImplemented) notFound();
    return (
      <div className="mx-auto max-w-3xl px-4 py-20">
        <ErrorState error={new Error(res.message)} title="We couldn’t load this service" />
      </div>
    );
  }
  const listing = res.data;
  const provider = await serverApi<ProviderProfile>(`/providers/${encodeURIComponent(listing.provider_slug)}`, { revalidate: 60 });
  const rawDate = typeof sp.date === "string" ? sp.date : undefined;
  const initialDate = rawDate && /^\d{4}-\d{2}-\d{2}$/.test(rawDate) ? rawDate : undefined;

  return (
    <div className="mx-auto max-w-[1180px] px-4 pb-24 pt-8 sm:px-6">
      <Link href={`/services/${listing.slug}`} className="inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
        <ArrowLeft size={15} aria-hidden /> Back to {listing.title}
      </Link>
      <header className="mb-8 mt-5 border-b border-line pb-6">
        <SectionLabel n="02">Book</SectionLabel>
        <h1 className="mt-2 font-display text-display-md">
          Book <em>{listing.title}</em>
        </h1>
      </header>
      {listing.status !== "active" ? (
        <p className="rounded-xl border border-line bg-paper-3 p-6 text-muted">This service is not taking bookings right now.</p>
      ) : (
        <BookingFlow listing={listing} horizonDays={provider.ok ? provider.data.booking_horizon_days : undefined} initialDate={initialDate} />
      )}
    </div>
  );
}
