"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { HeartOff } from "lucide-react";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Favorites } from "@/lib/api/types";
import { ProviderCard, ServiceCard } from "@/components/catalog/Cards";
import { ButtonLink } from "@/components/ui/Button";
import { PageHeader, SectionLabel } from "@/components/ui/Card";
import { EmptyState, ErrorState, Skeleton } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";

const KEY = ["favorites"] as const;

function RemoveButton({ onClick, label }: { onClick: () => void; label: string }) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      className="flex w-full items-center justify-center gap-1.5 border-t border-line px-4 py-2.5 text-xs font-medium text-muted transition-colors hover:bg-paper-2 hover:text-brick"
    >
      <HeartOff size={14} aria-hidden /> Remove from favourites
    </button>
  );
}

export function FavoritesView() {
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: KEY, queryFn: async () => (await api.get<Favorites>("/me/favorites")).data });

  // Optimistic removal: drop the card immediately, roll back on error.
  const remove = useMutation({
    // Path segment is plural: /me/favorites/{services|providers}/{id}
    mutationFn: ({ kind, id }: { kind: "service" | "provider"; id: string }) => api.del(`/me/favorites/${kind}s/${id}`),
    onMutate: async ({ kind, id }) => {
      await qc.cancelQueries({ queryKey: KEY });
      const prev = qc.getQueryData<Favorites>(KEY);
      if (prev) {
        qc.setQueryData<Favorites>(KEY, {
          services: kind === "service" ? prev.services.filter((s) => s.id !== id) : prev.services,
          providers: kind === "provider" ? prev.providers.filter((p) => p.id !== id) : prev.providers,
        });
      }
      return { prev };
    },
    onError: (e, _v, ctx) => {
      if (ctx?.prev) qc.setQueryData(KEY, ctx.prev);
      toast.error("Couldn’t remove favourite", errorMessage(e));
    },
    onSettled: () => qc.invalidateQueries({ queryKey: KEY }),
  });

  const services = q.data?.services ?? [];
  const providers = q.data?.providers ?? [];

  return (
    <div>
      <PageHeader eyebrow="Saved" title="Favourites" description="Services and providers you’ve saved for later." actions={<ButtonLink href="/services" variant="outline">Discover more</ButtonLink>} />
      {q.isPending ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-72" />
          ))}
        </div>
      ) : q.isError ? (
        <ErrorState error={q.error} retry={() => void q.refetch()} />
      ) : !services.length && !providers.length ? (
        <EmptyState
          title="Nothing saved yet"
          description="Tap the heart on a service or provider to keep it here."
          action={<ButtonLink href="/services">Find services</ButtonLink>}
        />
      ) : (
        <div className="space-y-10">
          <section aria-labelledby="fav-services">
            <SectionLabel n={1} className="mb-1">
              Services
            </SectionLabel>
            <h2 id="fav-services" className="mb-4 font-display text-2xl">
              Saved services <span className="font-mono text-sm text-muted">{services.length}</span>
            </h2>
            {services.length ? (
              <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                {services.map((s) => (
                  <ServiceCard
                    key={s.id}
                    listing={s}
                    footer={<RemoveButton label={`Remove ${s.title} from favourites`} onClick={() => remove.mutate({ kind: "service", id: s.id })} />}
                  />
                ))}
              </div>
            ) : (
              <p className="text-sm text-muted">No saved services.</p>
            )}
          </section>
          <section aria-labelledby="fav-providers">
            <SectionLabel n={2} className="mb-1">
              Providers
            </SectionLabel>
            <h2 id="fav-providers" className="mb-4 font-display text-2xl">
              Saved providers <span className="font-mono text-sm text-muted">{providers.length}</span>
            </h2>
            {providers.length ? (
              <div className="grid gap-4 md:grid-cols-2">
                {providers.map((p) => (
                  <div key={p.id} className="overflow-hidden rounded-[var(--radius-card)] border border-line bg-paper-3">
                    <div className="[&>article]:rounded-none [&>article]:border-0">
                      <ProviderCard provider={p} />
                    </div>
                    <RemoveButton label={`Remove ${p.business_name} from favourites`} onClick={() => remove.mutate({ kind: "provider", id: p.id })} />
                  </div>
                ))}
              </div>
            ) : (
              <p className="text-sm text-muted">No saved providers.</p>
            )}
          </section>
        </div>
      )}
    </div>
  );
}
