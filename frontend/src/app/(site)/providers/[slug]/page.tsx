import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { BadgeCheck, Briefcase, CalendarRange, Clock, MapPin, Scale, Star } from "lucide-react";
import { serverApi } from "@/lib/api/server";
import type { ProviderAvailability, ProviderProfile } from "@/lib/api/types";
import { formatDate, formatDuration, formatMoney } from "@/lib/format";
import { Badge } from "@/components/ui/Badge";
import { buttonClasses } from "@/components/ui/Button";
import { SectionLabel } from "@/components/ui/Card";
import { Avatar, Stars } from "@/components/ui/Misc";
import { ErrorState } from "@/components/ui/States";
import { FavoriteButton } from "@/components/discovery/FavoriteButton";
import { AvailabilitySummary, ProviderServices } from "@/components/discovery/ProviderSections";
import { Reveal } from "@/components/discovery/Reveal";
import { ReviewInsightsPanel, ReviewsList } from "@/components/discovery/Reviews";

type Params = { params: Promise<{ slug: string }> };

async function loadProvider(slug: string) {
  return serverApi<ProviderProfile>(`/providers/${encodeURIComponent(slug)}`, { revalidate: 60 });
}

export async function generateMetadata({ params }: Params): Promise<Metadata> {
  const { slug } = await params;
  const res = await loadProvider(slug);
  if (!res.ok) return { title: "Provider" };
  return {
    title: `${res.data.business_name} — ${res.data.categories?.join(", ") || "Services"} in ${res.data.city}`,
    description: res.data.bio?.slice(0, 160),
  };
}

export default async function ProviderProfilePage({ params }: Params) {
  const { slug } = await params;
  const res = await loadProvider(slug);
  if (!res.ok) {
    if (res.status === 404 && !res.notImplemented) notFound();
    return (
      <div className="mx-auto max-w-3xl px-4 py-20">
        <ErrorState error={new Error(res.message)} title="We couldn’t load this provider" />
      </div>
    );
  }
  const p = res.data;
  const avail = await serverApi<ProviderAvailability>(`/providers/${p.id}/availability`, { revalidate: 60 });
  const verified = p.verification_status === "approved";

  return (
    <div>
      <section className="border-b border-line bg-paper-2/50">
        <div className="mx-auto grid max-w-[1240px] gap-8 px-4 pb-10 pt-10 sm:px-6 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)] lg:items-end">
          <div className="min-w-0">
            <SectionLabel n="01">Provider</SectionLabel>
            <div className="mt-5 flex items-start gap-4">
              <Avatar name={p.business_name} src={p.avatar_url} size={72} className="text-2xl" />
              <div className="min-w-0">
                <h1 className="font-display text-display-md leading-none text-ink">{p.business_name}</h1>
                <p className="mt-2 text-sm text-muted">
                  Run by {p.owner_name} · {p.categories?.join(", ") || "Services"}
                </p>
                <div className="mt-3 flex flex-wrap gap-1.5">
                  {verified ? (
                    <Badge tone="jade" icon={<BadgeCheck size={13} aria-hidden />}>
                      Verified{p.verified_at ? ` since ${formatDate(p.verified_at, p.timezone).split(", ").slice(1).join(" ")}` : ""}
                    </Badge>
                  ) : (
                    <Badge tone="ochre">Not yet verified</Badge>
                  )}
                  <Badge tone="outline" icon={<MapPin size={12} aria-hidden />}>
                    {p.city}
                  </Badge>
                  {p.service_areas?.map((a) => (
                    <Badge key={a} tone="outline">
                      {a}
                    </Badge>
                  ))}
                </div>
              </div>
            </div>
            {p.bio && <p className="mt-6 max-w-2xl font-display text-[1.45rem] leading-snug text-ink/90">“{p.bio}”</p>}
            <div className="mt-6 flex flex-wrap gap-2">
              <FavoriteButton kind="provider" id={p.id} label={p.business_name} />
              <Link href={`/compare?ids=${p.id}`} className={buttonClasses("outline", "md")}>
                <Scale size={15} aria-hidden /> Compare
              </Link>
            </div>
          </div>
          <dl className="grid grid-cols-2 gap-px overflow-hidden rounded-[var(--radius-card)] border border-line bg-line">
            <div className="bg-paper-3 p-4">
              <dt className="eyebrow flex items-center gap-1.5">
                <Star size={12} aria-hidden /> Rating
              </dt>
              <dd className="mt-1.5 font-display text-3xl">{p.rating_count ? p.rating_avg.toFixed(2) : "New"}</dd>
              <dd className="mt-1 flex items-center gap-1.5 text-xs text-muted">
                <Stars value={p.rating_avg} size={11} /> {p.rating_count} reviews
              </dd>
            </div>
            <div className="bg-paper-3 p-4">
              <dt className="eyebrow flex items-center gap-1.5">
                <Briefcase size={12} aria-hidden /> Jobs done
              </dt>
              <dd className="mt-1.5 font-display text-3xl">{p.completed_bookings}</dd>
              <dd className="mt-1 text-xs text-muted">completed bookings</dd>
            </div>
            <div className="bg-paper-3 p-4">
              <dt className="eyebrow">Experience</dt>
              <dd className="mt-1.5 font-display text-3xl">{p.years_experience} yrs</dd>
            </div>
            <div className="bg-paper-3 p-4">
              <dt className="eyebrow">Starting at</dt>
              <dd className="mt-1.5 font-mono text-2xl">{p.min_price_cents !== null ? formatMoney(p.min_price_cents) : "—"}</dd>
              <dd className="mt-1 text-xs text-muted">{p.service_count} services</dd>
            </div>
          </dl>
        </div>
      </section>

      <div className="mx-auto max-w-[1240px] px-4 pb-24 sm:px-6">
        <Reveal as="section" className="mt-12">
          <SectionLabel n="02">Services</SectionLabel>
          <h2 className="mb-6 mt-2 font-display text-3xl">What {p.business_name} offers</h2>
          <ProviderServices providerId={p.id} />
        </Reveal>

        <section className="mt-14 grid gap-8 border-t border-line pt-8 lg:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)]" aria-labelledby="hours-title">
          <div>
            <SectionLabel n="03">Availability</SectionLabel>
            <h2 id="hours-title" className="mb-5 mt-2 font-display text-3xl">
              Working hours
            </h2>
            {avail.ok ? (
              <AvailabilitySummary rules={avail.data.rules ?? []} timezone={p.timezone} />
            ) : (
              <p className="text-sm text-muted">Working hours couldn’t be loaded right now.</p>
            )}
          </div>
          <div>
            <p className="eyebrow mb-3">Booking rules</p>
            <ul className="space-y-3 text-sm">
              <li className="flex gap-3 rounded-xl border border-line bg-paper-3 p-4">
                <Clock size={17} className="mt-0.5 shrink-0 text-jade" aria-hidden />
                <span>
                  <strong className="block font-medium">Book at least {formatDuration(p.min_notice_minutes)} ahead</strong>
                  <span className="text-muted">Minimum notice before a job can start.</span>
                </span>
              </li>
              <li className="flex gap-3 rounded-xl border border-line bg-paper-3 p-4">
                <CalendarRange size={17} className="mt-0.5 shrink-0 text-jade" aria-hidden />
                <span>
                  <strong className="block font-medium">Up to {p.booking_horizon_days} days in advance</strong>
                  <span className="text-muted">Start times every {p.slot_interval_minutes} minutes.</span>
                </span>
              </li>
            </ul>
          </div>
        </section>

        <section className="mt-14 border-t border-line pt-8" aria-labelledby="reviews-title">
          <SectionLabel n="04">Reputation</SectionLabel>
          <h2 id="reviews-title" className="mt-2 font-display text-3xl">
            Review insights
          </h2>
          <div className="mt-6 rounded-[var(--radius-card)] border border-line bg-paper-3 p-5 sm:p-6">
            <ReviewInsightsPanel providerId={p.id} />
          </div>
          <h3 className="mt-10 font-display text-2xl">All reviews</h3>
          <div className="mt-3">
            <ReviewsList kind="provider" id={p.id} showService />
          </div>
        </section>
      </div>
    </div>
  );
}
