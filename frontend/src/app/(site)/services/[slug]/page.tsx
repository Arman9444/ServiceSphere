import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { BadgeCheck, CalendarCheck, ChevronRight, Clock, MapPin, ShieldCheck, Star, Wallet } from "lucide-react";
import { serverApi } from "@/lib/api/server";
import type { Listing, ProviderProfile } from "@/lib/api/types";
import { formatDuration, formatPrice, LOCATION_LABELS, PRICE_TYPE_LABELS, tzLabel } from "@/lib/format";
import { ProviderCard } from "@/components/catalog/Cards";
import { ButtonLink } from "@/components/ui/Button";
import { SectionLabel } from "@/components/ui/Card";
import { ErrorState } from "@/components/ui/States";
import { Badge } from "@/components/ui/Badge";
import { FavoriteButton } from "@/components/discovery/FavoriteButton";
import { Reveal } from "@/components/discovery/Reveal";
import { ReviewInsightsPanel, ReviewsList } from "@/components/discovery/Reviews";
import { NextAvailable, ServiceGallery, SimilarServices } from "@/components/discovery/ServiceWidgets";

type Params = { params: Promise<{ slug: string }> };

async function loadListing(slug: string) {
  return serverApi<Listing>(`/services/${encodeURIComponent(slug)}`, { revalidate: 60 });
}

export async function generateMetadata({ params }: Params): Promise<Metadata> {
  const { slug } = await params;
  const res = await loadListing(slug);
  if (!res.ok) return { title: "Service" };
  const l = res.data;
  return {
    title: l.seo_title || `${l.title} — ${l.provider_name}`,
    description: l.seo_description || l.description.slice(0, 160),
  };
}

const LOCATION_HINT: Record<string, string> = {
  on_site: "The provider comes to the address you give when booking.",
  in_store: "You bring the item to the provider’s shop at the booked time.",
  remote: "Happens online — no address needed.",
};

export default async function ServiceDetailPage({ params }: Params) {
  const { slug } = await params;
  const res = await loadListing(slug);
  if (!res.ok) {
    if (res.status === 404 && !res.notImplemented) notFound();
    return (
      <div className="mx-auto max-w-3xl px-4 py-20">
        <ErrorState error={new Error(res.message)} title="We couldn’t load this service" />
      </div>
    );
  }
  const l = res.data;
  const providerRes = await serverApi<ProviderProfile>(`/providers/${encodeURIComponent(l.provider_slug)}`, { revalidate: 60 });
  const provider = providerRes.ok ? providerRes.data : null;
  const tz = l.provider_timezone || "Asia/Dhaka";
  const bookable = l.status === "active";

  return (
    <div className="mx-auto max-w-[1240px] px-4 pb-24 pt-8 sm:px-6">
      <nav aria-label="Breadcrumb" className="mb-6">
        <ol className="flex flex-wrap items-center gap-1 text-sm text-muted">
          <li>
            <Link href="/services" className="hover:text-ink">
              Services
            </Link>
          </li>
          <ChevronRight size={14} aria-hidden />
          <li>
            <Link href={`/services?category=${l.category_slug}`} className="hover:text-ink">
              {l.category_name}
            </Link>
          </li>
          <ChevronRight size={14} aria-hidden />
          <li aria-current="page" className="max-w-[40ch] truncate text-ink">
            {l.title}
          </li>
        </ol>
      </nav>

      <div className="grid gap-10 lg:grid-cols-[minmax(0,1.55fr)_minmax(320px,1fr)]">
        <div className="min-w-0">
          <ServiceGallery listing={l} />

          <header className="mt-8">
            <p className="eyebrow">{l.category_name}</p>
            <h1 className="mt-2 font-display text-display-md text-ink">{l.title}</h1>
            <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
              <span className="inline-flex items-center gap-1.5">
                <Star size={15} className="fill-ochre text-ochre" aria-hidden />
                {l.rating_count ? (
                  <>
                    <strong className="font-medium">{l.rating_avg.toFixed(1)}</strong>
                    <span className="text-muted">({l.rating_count} reviews)</span>
                  </>
                ) : (
                  <span className="text-muted">No reviews yet</span>
                )}
              </span>
              <span className="text-muted">·</span>
              <span className="text-muted">{l.booking_count} bookings</span>
              <span className="text-muted">·</span>
              <Link href={`/providers/${l.provider_slug}`} className="inline-flex items-center gap-1 font-medium hover:text-jade">
                {l.provider_name}
                {l.provider_verified && <BadgeCheck size={15} className="text-jade" aria-label="Verified provider" />}
              </Link>
            </div>
          </header>

          <section className="mt-8 border-t border-line pt-6" aria-labelledby="about-title">
            <SectionLabel n="01">About this service</SectionLabel>
            <h2 id="about-title" className="sr-only">
              About this service
            </h2>
            <p className="mt-4 max-w-2xl whitespace-pre-line text-[16px] leading-relaxed text-ink/90">{l.description || "The provider hasn’t added a description yet."}</p>
            {l.tags?.length > 0 && (
              <ul className="mt-4 flex flex-wrap gap-1.5" aria-label="Tags">
                {l.tags.map((t) => (
                  <li key={t}>
                    <Link href={`/services?q=${encodeURIComponent(t)}`}>
                      <Badge tone="outline">#{t}</Badge>
                    </Link>
                  </li>
                ))}
              </ul>
            )}
            <dl className="mt-6 grid gap-4 sm:grid-cols-3">
              <div className="rounded-xl border border-line bg-paper-3 p-4">
                <dt className="eyebrow flex items-center gap-1.5">
                  <Clock size={12} aria-hidden /> Duration
                </dt>
                <dd className="mt-1.5 font-display text-2xl">{formatDuration(l.duration_minutes)}</dd>
              </div>
              <div className="rounded-xl border border-line bg-paper-3 p-4">
                <dt className="eyebrow flex items-center gap-1.5">
                  <MapPin size={12} aria-hidden /> Where
                </dt>
                <dd className="mt-1.5 font-display text-2xl">{LOCATION_LABELS[l.location_type] ?? l.location_type}</dd>
                <dd className="mt-1 text-xs text-muted">{LOCATION_HINT[l.location_type]}</dd>
              </div>
              <div className="rounded-xl border border-line bg-paper-3 p-4">
                <dt className="eyebrow flex items-center gap-1.5">
                  <Wallet size={12} aria-hidden /> Pricing
                </dt>
                <dd className="mt-1.5 font-display text-2xl">{PRICE_TYPE_LABELS[l.price_type] ?? l.price_type}</dd>
                <dd className="mt-1 text-xs text-muted">{l.city ? `Serves ${l.city}` : ""}</dd>
              </div>
            </dl>
          </section>

          {provider && (
            <Reveal as="section" className="mt-10 border-t border-line pt-6">
              <SectionLabel n="02">Who does the work</SectionLabel>
              <div className="mt-4 max-w-2xl">
                <ProviderCard provider={provider} />
              </div>
            </Reveal>
          )}

          <section className="mt-10 border-t border-line pt-6" aria-labelledby="reviews-title">
            <SectionLabel n="03">Reviews</SectionLabel>
            <h2 id="reviews-title" className="mt-2 font-display text-3xl">
              What customers say about {l.provider_name}
            </h2>
            <div className="mt-6 rounded-[var(--radius-card)] border border-line bg-paper-3 p-5">
              <ReviewInsightsPanel providerId={l.provider_id} compact />
            </div>
            <h3 className="mt-8 font-display text-2xl">Reviews of this service</h3>
            <div className="mt-3">
              <ReviewsList kind="service" id={l.id} />
            </div>
          </section>
        </div>

        <aside aria-label="Book this service" className="lg:sticky lg:top-24 lg:self-start">
          <div className="rounded-[var(--radius-card)] border border-ink bg-paper-3 p-5 shadow-[var(--shadow-lift)]">
            <p className="eyebrow">Price</p>
            <p className="mt-1 font-mono text-[2rem] font-medium leading-none tabular">{formatPrice(l.price_cents, l.price_type, l.currency)}</p>
            <p className="mt-1.5 text-xs text-muted">
              {formatDuration(l.duration_minutes)} · {LOCATION_LABELS[l.location_type]}
            </p>
            <div className="mt-5 border-t border-line pt-4">
              {bookable ? <NextAvailable serviceId={l.id} slug={l.slug} timezone={tz} /> : <p className="text-sm text-muted">This service is not taking bookings right now.</p>}
            </div>
            <div className="mt-5 flex flex-wrap gap-2">
              {bookable && (
                <ButtonLink href={`/services/${l.slug}/book`} size="lg" className="flex-1" icon={<CalendarCheck size={17} aria-hidden />}>
                  Book a time
                </ButtonLink>
              )}
              <FavoriteButton kind="service" id={l.id} label={l.title} className="h-12" />
            </div>
            <ul className="mt-5 space-y-2 border-t border-line pt-4 text-[13px] text-ink/80">
              <li className="flex gap-2">
                <ShieldCheck size={15} className="mt-0.5 shrink-0 text-jade" aria-hidden />
                You pay only after {l.provider_name} accepts the request.
              </li>
              <li className="flex gap-2">
                <Clock size={15} className="mt-0.5 shrink-0 text-jade" aria-hidden />
                Times are shown in {tzLabel(tz)}.
              </li>
              <li className="flex gap-2">
                <Wallet size={15} className="mt-0.5 shrink-0 text-jade" aria-hidden />
                Cancel ≥24 h before the start for a full refund (<Link href="/help" className="underline underline-offset-2">policy</Link>).
              </li>
            </ul>
            <Link href={`/compare?ids=${l.provider_id}`} className="mt-4 inline-block text-sm font-medium text-jade hover:underline">
              Compare this provider with others →
            </Link>
          </div>
        </aside>
      </div>

      <section className="mt-16 border-t border-line pt-8" aria-labelledby="similar-title">
        <SectionLabel n="04">You might also need</SectionLabel>
        <h2 id="similar-title" className="mb-6 mt-2 font-display text-3xl">
          Similar services
        </h2>
        <SimilarServices serviceId={l.id} />
      </section>
    </div>
  );
}
