/**
 * Server-side fetch for Server Components (SEO pages, metadata).
 * Calls the Go API directly at API_ORIGIN (runtime env) and, when `auth` is
 * set, forwards the incoming request's cookies so the API sees the same user.
 * Never throws: returns `{ ok: false, status }` so pages can render honest
 * fallbacks (e.g. "not available on this server yet").
 */
import { cookies } from "next/headers";
import type { Envelope } from "./types";
import { buildQuery, type Query } from "./client";

export function apiOrigin(): string {
  return (process.env.API_ORIGIN ?? "http://localhost:8080").replace(/\/$/, "");
}

export type ServerResult<T> =
  | { ok: true; status: number; data: T; meta?: Envelope<T>["meta"] }
  | { ok: false; status: number; code: string; message: string; notImplemented: boolean };

export async function serverApi<T>(
  path: string,
  opts: { query?: Query; auth?: boolean; revalidate?: number } = {},
): Promise<ServerResult<T>> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (opts.auth) {
    const jar = await cookies();
    const cookieHeader = jar
      .getAll()
      .map((c) => `${c.name}=${encodeURIComponent(c.value)}`)
      .join("; ");
    if (cookieHeader) headers.Cookie = cookieHeader;
  }
  try {
    const res = await fetch(`${apiOrigin()}/api/v1${path}${buildQuery(opts.query)}`, {
      headers,
      ...(opts.auth || opts.revalidate === undefined
        ? { cache: "no-store" as const }
        : { next: { revalidate: opts.revalidate } }),
    });
    const text = await res.text();
    let parsed: unknown = null;
    try {
      parsed = text ? JSON.parse(text) : null;
    } catch {
      parsed = null;
    }
    if (!res.ok) {
      const err = (parsed as { error?: { code?: string; message?: string } } | null)?.error;
      const notImplemented = !err && (res.status === 404 || res.status === 405 || res.status === 501);
      return {
        ok: false,
        status: res.status,
        code: err?.code ?? (notImplemented ? "not_implemented" : `http_${res.status}`),
        message: err?.message ?? (notImplemented ? "Not available on this server yet." : "Request failed"),
        notImplemented,
      };
    }
    const env = (parsed ?? {}) as Envelope<T>;
    return { ok: true, status: res.status, data: env.data, meta: env.meta };
  } catch {
    return { ok: false, status: 0, code: "api_unreachable", message: "The API is not reachable.", notImplemented: false };
  }
}
