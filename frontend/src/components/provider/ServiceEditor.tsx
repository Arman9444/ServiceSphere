"use client";

import { useQuery } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";
import Link from "next/link";
import { api } from "@/lib/api/client";
import type { Listing } from "@/lib/api/types";
import { ErrorState, Skeleton } from "@/components/ui/States";
import { ServiceForm } from "./ServiceForm";

export function ServiceEditor({ id }: { id: string }) {
  const q = useQuery({
    queryKey: ["provider", "service", id],
    queryFn: async () => (await api.get<Listing>(`/provider/services/${id}`)).data,
  });
  if (q.isPending) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-10 w-1/2" />
        <div className="grid gap-6 lg:grid-cols-[1fr_360px]">
          <Skeleton className="h-[520px]" />
          <Skeleton className="h-[320px]" />
        </div>
      </div>
    );
  }
  if (q.isError) {
    return (
      <div>
        <Link href="/provider/services" className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted hover:text-ink">
          <ArrowLeft size={15} aria-hidden /> All services
        </Link>
        <ErrorState error={q.error} retry={() => void q.refetch()} title="We couldn't load this service" />
      </div>
    );
  }
  // Keyed by id; image changes refresh `listing` without resetting unsaved form edits.
  return <ServiceForm key={q.data.id} listing={q.data} />;
}
