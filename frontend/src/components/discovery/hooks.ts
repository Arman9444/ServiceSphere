"use client";

import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api } from "@/lib/api/client";
import type { Category, Favorites } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session";

/** Returns `value` after it has stopped changing for `ms`. */
export function useDebounced<T>(value: T, ms = 200): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

export function useCategories() {
  return useQuery({
    queryKey: ["categories"],
    queryFn: async () => (await api.get<Category[]>("/categories")).data ?? [],
    staleTime: 10 * 60_000,
  });
}

/** Customer favourites (only fetched for signed-in customers). */
export function useFavorites() {
  const { user } = useSession();
  const enabled = user?.role === "customer";
  const q = useQuery({
    queryKey: ["favorites"],
    queryFn: async () => (await api.get<Favorites>("/me/favorites")).data,
    enabled,
  });
  return { ...q, enabled };
}
