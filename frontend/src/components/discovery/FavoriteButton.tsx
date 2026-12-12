"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Heart } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { api } from "@/lib/api/client";
import { errorMessage } from "@/lib/api/forms";
import type { Favorites } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";
import { useToast } from "@/components/ui/Toast";
import { cn } from "@/lib/cn";
import { useFavorites } from "./hooks";

/**
 * Save / unsave a service or provider (customers only).
 * PUT|DELETE /me/favorites/{services|providers}/{id} (plural path segment, as the Go handler expects).
 */
export function FavoriteButton({ kind, id, label, className }: { kind: "service" | "provider"; id: string; label: string; className?: string }) {
  const { user, status } = useSession();
  const pathname = usePathname();
  const fav = useFavorites();
  const qc = useQueryClient();
  const toast = useToast();

  const saved = Boolean(
    kind === "service" ? fav.data?.services?.some((s) => s.id === id) : fav.data?.providers?.some((p) => p.id === id),
  );

  const toggle = useMutation({
    mutationFn: async (next: boolean) => {
      const path = `/me/favorites/${kind === "service" ? "services" : "providers"}/${id}`;
      if (next) await api.put(path);
      else await api.del(path);
      return next;
    },
    onMutate: async (next) => {
      await qc.cancelQueries({ queryKey: ["favorites"] });
      const prev = qc.getQueryData<Favorites>(["favorites"]);
      if (prev) {
        qc.setQueryData<Favorites>(["favorites"], {
          services: kind === "service" && !next ? prev.services.filter((s) => s.id !== id) : prev.services,
          providers: kind === "provider" && !next ? prev.providers.filter((p) => p.id !== id) : prev.providers,
        });
      }
      return { prev };
    },
    onError: (e, _next, ctx) => {
      if (ctx?.prev) qc.setQueryData(["favorites"], ctx.prev);
      toast.error("Couldn’t update favourites", errorMessage(e));
    },
    onSuccess: (next) => toast.success(next ? "Saved to favourites" : "Removed from favourites", label),
    onSettled: () => qc.invalidateQueries({ queryKey: ["favorites"] }),
  });

  const base = cn(
    "inline-flex h-10 items-center gap-2 rounded-full border px-4 text-sm font-medium transition-colors",
    className,
  );

  if (status === "loading") return <span className={cn(base, "skeleton w-28 border-transparent")} aria-hidden />;
  if (!user) {
    return (
      <Link href={`/login?next=${encodeURIComponent(pathname)}`} className={cn(base, "border-line hover:border-ink")}>
        <Heart size={16} aria-hidden /> Save
      </Link>
    );
  }
  if (user.role !== "customer") return null;

  return (
    <button
      type="button"
      aria-pressed={saved}
      disabled={fav.isPending || toggle.isPending}
      onClick={() => toggle.mutate(!saved)}
      className={cn(base, saved ? "border-tangerine/50 bg-tangerine-soft text-tangerine-ink" : "border-line hover:border-ink", "disabled:opacity-60")}
    >
      <Heart size={16} aria-hidden className={saved ? "fill-tangerine text-tangerine" : ""} />
      {saved ? "Saved" : "Save"}
    </button>
  );
}
