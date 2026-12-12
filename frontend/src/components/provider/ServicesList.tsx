"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Clock, ExternalLink, PencilLine, Plus, Star, Trash2 } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Listing } from "@/lib/api/types";
import { formatDuration, formatPrice, LOCATION_LABELS } from "@/lib/format";
import { ServiceCover } from "@/components/catalog/Cards";
import { StateBadge } from "@/components/booking/Status";
import { Button, ButtonLink, IconButton } from "@/components/ui/Button";
import { PageHeader } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { FormError, Switch } from "@/components/ui/Field";
import { Segmented } from "@/components/ui/Misc";
import { EmptyState, ErrorState, Skeleton } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { useProviderProfile } from "./shared";
import { VerificationBanner } from "./Dashboard";

export const SERVICES_KEY = ["provider", "services"] as const;

type Filter = "all" | "active" | "paused" | "draft" | "suspended";

function ServiceTile({ s, onDelete }: { s: Listing; onDelete: (s: Listing) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const toggle = useMutation({
    mutationFn: (status: "active" | "paused") => api.patch<Listing>(`/provider/services/${s.id}`, { status }),
    onSuccess: (res) => {
      toast.success(res.data.status === "active" ? "Service is live" : "Service paused", s.title);
      qc.invalidateQueries({ queryKey: SERVICES_KEY });
    },
    onError: (e) => toast.error("Couldn’t change status", errorMessage(e)),
  });
  const suspended = s.status === "suspended";
  return (
    <article className="flex flex-col overflow-hidden rounded-[var(--radius-card)] border border-line bg-paper-3">
      <div className="relative aspect-[16/8] overflow-hidden">
        <ServiceCover listing={s} />
        <div className="absolute left-3 top-3">
          <StateBadge value={s.status} />
        </div>
        {s.images.length > 0 && <span className="absolute bottom-2 right-2 rounded-full bg-ink/75 px-2 py-0.5 font-mono text-[10.5px] text-paper">{s.images.length} photo{s.images.length > 1 ? "s" : ""}</span>}
      </div>
      <div className="flex flex-1 flex-col gap-2 p-4">
        <p className="eyebrow truncate">{s.category_name}</p>
        <h3 className="font-display text-[1.35rem] leading-tight">
          <Link href={`/provider/services/${s.id}`} className="hover:text-jade">
            {s.title}
          </Link>
        </h3>
        <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted">
          <span className="inline-flex items-center gap-1">
            <Clock size={12} aria-hidden /> {formatDuration(s.duration_minutes)}
          </span>
          <span>{LOCATION_LABELS[s.location_type] ?? s.location_type}</span>
          <span className="inline-flex items-center gap-1">
            <Star size={12} className="fill-ochre text-ochre" aria-hidden /> {s.rating_count ? `${s.rating_avg.toFixed(1)} (${s.rating_count})` : "No reviews"}
          </span>
          <span>{s.booking_count} bookings</span>
        </div>
        {suspended && s.moderation_note && (
          <p className="rounded-lg border border-brick/25 bg-brick-soft/60 px-3 py-2 text-[13px] text-brick">
            Suspended by moderation: {s.moderation_note}
          </p>
        )}
        <div className="mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
          <span className="font-mono text-[15px] tabular">{formatPrice(s.price_cents, s.price_type, s.currency)}</span>
          <div className="flex items-center gap-1">
            {!suspended && s.status !== "draft" && (
              <Switch
                checked={s.status === "active"}
                disabled={toggle.isPending}
                onChange={(on) => toggle.mutate(on ? "active" : "paused")}
                label={<span className="sr-only">{s.status === "active" ? `Pause ${s.title}` : `Activate ${s.title}`}</span>}
              />
            )}
            {s.status === "active" && (
              <Link href={`/services/${s.slug}`} className="inline-flex h-9 w-9 items-center justify-center rounded-full hover:bg-paper-2" aria-label={`View public page of ${s.title}`} title="View public page">
                <ExternalLink size={16} />
              </Link>
            )}
            <Link href={`/provider/services/${s.id}`} className="inline-flex h-9 w-9 items-center justify-center rounded-full hover:bg-paper-2" aria-label={`Edit ${s.title}`} title="Edit">
              <PencilLine size={16} />
            </Link>
            <IconButton label={`Delete ${s.title}`} onClick={() => onDelete(s)} className="hover:text-brick">
              <Trash2 size={16} />
            </IconButton>
          </div>
        </div>
      </div>
    </article>
  );
}

export function ProviderServicesList() {
  const qc = useQueryClient();
  const toast = useToast();
  const profile = useProviderProfile();
  const [filter, setFilter] = useState<Filter>("all");
  const [toDelete, setToDelete] = useState<Listing | null>(null);
  const [delErr, setDelErr] = useState<string | null>(null);

  const list = useQuery({
    queryKey: SERVICES_KEY,
    queryFn: async () => (await api.get<Listing[]>("/provider/services")).data ?? [],
  });

  const del = useMutation({
    mutationFn: (id: string) => api.del(`/provider/services/${id}`),
    onSuccess: () => {
      toast.success("Service deleted", toDelete?.title);
      setToDelete(null);
      qc.invalidateQueries({ queryKey: SERVICES_KEY });
    },
    onError: (e) => setDelErr(errorMessage(e)),
  });

  const counts = (list.data ?? []).reduce<Record<string, number>>((acc, s) => ({ ...acc, [s.status]: (acc[s.status] ?? 0) + 1 }), {});
  const shown = (list.data ?? []).filter((s) => filter === "all" || s.status === filter);

  return (
    <div>
      <PageHeader
        eyebrow="Catalogue"
        title="Your services"
        description="What customers can book. Only active services from verified providers appear in search."
        actions={
          <ButtonLink href="/provider/services/new" icon={<Plus size={16} />}>
            New service
          </ButtonLink>
        }
      />
      {profile.data && <VerificationBanner status={profile.data.verification_status} />}

      {list.isPending ? (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-72" />
          ))}
        </div>
      ) : list.isError ? (
        <ErrorState error={list.error} retry={() => void list.refetch()} />
      ) : !list.data.length ? (
        <EmptyState
          title="No services yet"
          description="Create your first service: a clear title, an honest price and duration. You can draft the description with AI and edit it before saving."
          action={
            <ButtonLink href="/provider/services/new" icon={<Plus size={16} />}>
              Create a service
            </ButtonLink>
          }
        />
      ) : (
        <>
          <Segmented
            label="Filter services by status"
            size="sm"
            value={filter}
            onChange={setFilter}
            className="mb-4 max-w-full overflow-x-auto"
            options={[
              { value: "all", label: `All · ${list.data.length}` },
              { value: "active", label: `Active · ${counts.active ?? 0}` },
              { value: "paused", label: `Paused · ${counts.paused ?? 0}` },
              { value: "draft", label: `Drafts · ${counts.draft ?? 0}` },
              ...(counts.suspended ? [{ value: "suspended" as Filter, label: `Suspended · ${counts.suspended}` }] : []),
            ]}
          />
          {shown.length ? (
            <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
              {shown.map((s) => (
                <ServiceTile
                  key={s.id}
                  s={s}
                  onDelete={(x) => {
                    setDelErr(null);
                    setToDelete(x);
                  }}
                />
              ))}
            </div>
          ) : (
            <EmptyState title="Nothing with this status" />
          )}
        </>
      )}

      <Dialog
        open={Boolean(toDelete)}
        onClose={() => setToDelete(null)}
        title="Delete this service?"
        description={toDelete?.title}
        size="sm"
        footer={
          <>
            <Button variant="ghost" onClick={() => setToDelete(null)}>
              Keep it
            </Button>
            <Button variant="danger" loading={del.isPending} onClick={() => toDelete && del.mutate(toDelete.id)}>
              Delete
            </Button>
          </>
        }
      >
        <p className="text-sm text-ink/80">
          It disappears from search and can no longer be booked. Existing bookings are not affected. If you only want a break, pause it instead.
        </p>
        <FormError message={delErr} />
      </Dialog>
    </div>
  );
}
