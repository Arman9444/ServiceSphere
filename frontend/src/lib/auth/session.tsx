"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { api, isApiError, onSessionExpired, readCookie } from "@/lib/api/client";
import type { AuthUser, MeResponse } from "@/lib/api/types";

export const ME_KEY = ["auth", "me"] as const;

async function fetchMe(): Promise<MeResponse | null> {
  // No session marker at all → anonymous visitor; skip a guaranteed 401.
  if (typeof document !== "undefined" && !readCookie("ss_csrf")) return null;
  try {
    const res = await api.get<MeResponse>("/auth/me");
    return res.data;
  } catch (e) {
    if (isApiError(e) && (e.status === 401 || e.status === 403)) return null;
    throw e;
  }
}

/**
 * Current user via GET /auth/me (with one silent refresh when the access
 * cookie has lapsed — handled by the API client).
 */
export function useSession(): {
  user: AuthUser | null;
  sessionId: string | null;
  status: "loading" | "authenticated" | "anonymous" | "error";
  refetch: () => void;
} {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ME_KEY,
    queryFn: fetchMe,
    staleTime: 60_000,
    retry: false,
  });

  useEffect(() => onSessionExpired(() => qc.setQueryData(ME_KEY, null)), [qc]);

  const status = q.isPending ? "loading" : q.isError ? "error" : q.data ? "authenticated" : "anonymous";
  return {
    user: q.data?.user ?? null,
    sessionId: q.data?.session_id ?? null,
    status,
    refetch: () => void q.refetch(),
  };
}

export function useSignOut() {
  const qc = useQueryClient();
  return async (everywhere = false) => {
    try {
      await api.post(everywhere ? "/auth/logout-all" : "/auth/logout");
    } catch {
      // Even if the server call fails, drop local state.
    }
    qc.setQueryData(ME_KEY, null);
    qc.removeQueries({ predicate: (query) => query.queryKey[0] !== "auth" });
  };
}
