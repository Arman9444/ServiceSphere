import Link from "next/link";
import { BadgeCheck, Clock, MapPin, Star } from "lucide-react";
import type { Listing, ProviderProfile } from "@/lib/api/types";
import { formatDuration, formatMoney, formatPrice, LOCATION_LABELS } from "@/lib/format";
import { CategoryIcon } from "@/lib/categories";
import { Badge } from "@/components/ui/Badge";
import { Avatar } from "@/components/ui/Misc";
import { cn } from "@/lib/cn";

/** Image or a generated ink/jade cover with the category glyph (no stock imagery). */
export function ServiceCover({ listing, className, icon }: { listing: Pick<Listing, "images" | "title" | "category_slug">; className?: string; icon?: string }) {
  const img = listing.images?.[0];
  if (img) {
    return (
      // eslint-disable-next-line @next/next/no-img-element -- uploaded files are served via the /uploads rewrite
      <img src={img.url} alt={img.alt_text || listing.title} className={cn("h-full w-full object-cover", className)} loading="lazy" />
    );
  }
  return (
    <div className={cn("relative flex h-full w-full items-center justify-center overflow-hidden bg-ink text-paper", className)} aria-hidden>
      <svg viewBox="0 0 200 120" className="absolute inset-0 h-full w-full opacity-60" preserveAspectRatio="xMidYMid slice">
        <ellipse cx="100" cy="60" rx="92" ry="26" fill="none" stroke="#F4F1EA" strokeOpacity="0.18" transform="rotate(-14 100 60)" />
        <ellipse cx="100" cy="60" rx="80" ry="30" fill="none" stroke="#4fb58f" strokeOpacity="0.35" transform="rotate(20 100 60)" />
        <circle cx="168" cy="40" r="4" fill="#FF6B35" />
      </svg>
      <span className="relative inline-flex h-12 w-12 items-center justify-center rounded-full border border-paper/30 bg-ink-2">
        <CategoryIcon name={icon ?? iconForSlug(listing.category_slug)} size={22} />
      </span>
    </div>
  );
}

const SLUG_ICON: Record<string, string> = {
  "ac-repair": "snowflake",
  electrical: "zap",
  plumbing: "droplets",
  cleaning: "sparkles",
  "laptop-repair": "laptop",
  "phone-repair": "smartphone",
  "appliance-repair": "refrigerator",
  painting: "paintbrush",
  "pest-control": "bug",
  tutoring: "graduation-cap",
  beauty: "scissors",
  moving: "truck",
};

export function iconForSlug(slug?: string): string | undefined {
  return slug ? SLUG_ICON[slug] : undefined;
}

export function ServiceCard({ listing, reasons, footer }: { listing: Listing; reasons?: string[]; footer?: React.ReactNode }) {
  return (
    <article className="card-lift group flex flex-col overflow-hidden rounded-[var(--radius-card)] border border-line bg-paper-3">
      <Link href={`/services/${listing.slug}`} className="flex flex-1 flex-col focus-visible:outline-offset-[-2px]">
        <div className="aspect-[16/9] overflow-hidden">
          <ServiceCover listing={listing} className="transition-transform duration-500 group-hover:scale-[1.03]" />
        </div>
        <div className="flex flex-1 flex-col gap-2 p-4">
          <div className="flex items-center justify-between gap-2">
            <p className="eyebrow truncate">{listing.category_name}</p>
            {listing.rating_count > 0 ? (
              <span className="inline-flex items-center gap-1 text-xs font-medium">
                <Star size={12} className="fill-ochre text-ochre" aria-hidden />
                {listing.rating_avg.toFixed(1)}
                <span className="text-muted">({listing.rating_count})</span>
              </span>
            ) : (
              <span className="text-xs text-muted">New</span>
            )}
          </div>
          <h3 className="font-display text-[1.35rem] leading-tight text-ink group-hover:text-jade">{listing.title}</h3>
          <p className="flex items-center gap-1 text-sm text-muted">
            {listing.provider_name}
            {listing.provider_verified && <BadgeCheck size={14} className="text-jade" aria-label="Verified provider" />}
          </p>
          {reasons && reasons.length > 0 && (
            <ul className="mt-1 space-y-1 border-l-2 border-tangerine/60 pl-2.5 text-xs text-ink/75">
              {reasons.slice(0, 2).map((r) => (
                <li key={r}>{r}</li>
              ))}
            </ul>
          )}
          <div className="mt-auto flex items-end justify-between gap-2 pt-3">
            <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted">
              <span className="inline-flex items-center gap-1">
                <Clock size={12} aria-hidden /> {formatDuration(listing.duration_minutes)}
              </span>
              <span className="inline-flex items-center gap-1">
                <MapPin size={12} aria-hidden /> {listing.city || LOCATION_LABELS[listing.location_type]}
              </span>
            </div>
            <span className="font-mono text-[15px] font-medium tabular text-ink">{formatPrice(listing.price_cents, listing.price_type, listing.currency)}</span>
          </div>
        </div>
      </Link>
      {footer}
    </article>
  );
}

export function ProviderCard({ provider, compact }: { provider: ProviderProfile; compact?: boolean }) {
  return (
    <article className="card-lift group rounded-[var(--radius-card)] border border-line bg-paper-3 p-4">
      <Link href={`/providers/${provider.slug}`} className="flex gap-3.5">
        <Avatar name={provider.business_name} src={provider.avatar_url} size={compact ? 40 : 48} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <h3 className="truncate font-display text-xl leading-tight group-hover:text-jade">{provider.business_name}</h3>
            {provider.verification_status === "approved" && <BadgeCheck size={16} className="shrink-0 text-jade" aria-label="Verified" />}
          </div>
          <p className="truncate text-sm text-muted">
            {provider.categories?.join(", ") || "Services"} · {provider.city}
          </p>
          <div className="mt-2 flex flex-wrap items-center gap-2 text-xs">
            <span className="inline-flex items-center gap-1 font-medium">
              <Star size={12} className="fill-ochre text-ochre" aria-hidden />
              {provider.rating_count ? provider.rating_avg.toFixed(2) : "New"}
              <span className="font-normal text-muted">({provider.rating_count})</span>
            </span>
            <Badge tone="outline">{provider.completed_bookings} jobs done</Badge>
            {provider.min_price_cents !== null && <Badge tone="outline">from {formatMoney(provider.min_price_cents)}</Badge>}
          </div>
          {!compact && provider.bio && <p className="mt-2 line-clamp-2 text-sm text-ink/80">{provider.bio}</p>}
        </div>
      </Link>
    </article>
  );
}
