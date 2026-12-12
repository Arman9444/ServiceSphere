/**
 * The one typed API client for the browser.
 *
 * - Talks to same-origin `/api/v1/*` (rewritten to the Go API by next.config.ts).
 * - Unwraps the `{data, meta}` envelope; turns `{error: {...}}` into ApiError.
 * - Sends `X-CSRF-Token` (value of the readable `ss_csrf` cookie) on every non-GET.
 * - On 401 it calls `POST /auth/refresh` once (shared between concurrent calls)
 *   and retries the original request. The contract names the code `token_expired`;
 *   the live server also answers `token_invalid` / `unauthorized` when the
 *   short-lived access cookie has lapsed, so any 401 outside the auth endpoints
 *   triggers one refresh attempt.
 * - A plain-text 404/405/501 (router-level "no such route") becomes
 *   `ApiError.code === "not_implemented"` so screens can show an honest
 *   "not available on this server yet" state instead of faking data.
 */
import type { Envelope, Meta } from "./types";

export const API_BASE = "/api/v1";
export const CSRF_COOKIE = "ss_csrf";
export const CSRF_HEADER = "X-CSRF-Token";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly fields?: Record<string, string>;
  readonly requestId?: string;

  constructor(opts: { status: number; code: string; message: string; fields?: Record<string, string>; requestId?: string }) {
    super(opts.message);
    this.name = "ApiError";
    this.status = opts.status;
    this.code = opts.code;
    this.fields = opts.fields;
    this.requestId = opts.requestId;
  }

  /** The endpoint is not mounted on this server (contract section 2 still landing). */
  get notImplemented(): boolean {
    return this.code === "not_implemented";
  }

  get unauthorized(): boolean {
    return this.status === 401;
  }
}

export function isApiError(e: unknown): e is ApiError {
  return e instanceof ApiError;
}

export function isNotImplemented(e: unknown): boolean {
  return isApiError(e) && e.notImplemented;
}

export type Query = Record<string, string | number | boolean | null | undefined | (string | number)[]>;

export interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  query?: Query;
  body?: unknown;
  headers?: Record<string, string>;
  /** Sent as `Idempotency-Key` (booking creation, payment initiation). */
  idempotencyKey?: string;
  signal?: AbortSignal;
  /** Skip the refresh-and-retry dance (used by auth endpoints themselves). */
  noRefresh?: boolean;
}

export interface ClientDeps {
  baseUrl?: string;
  fetch?: typeof fetch;
  getCookie?: (name: string) => string | undefined;
  onSessionExpired?: () => void;
}

export function buildQuery(query?: Query): string {
  if (!query) return "";
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === "") continue;
    if (Array.isArray(value)) {
      if (value.length) params.set(key, value.join(","));
    } else {
      params.set(key, String(value));
    }
  }
  const s = params.toString();
  return s ? `?${s}` : "";
}

export function readCookie(name: string, cookieString?: string): string | undefined {
  const source = cookieString ?? (typeof document !== "undefined" ? document.cookie : "");
  for (const part of source.split(";")) {
    const [k, ...rest] = part.trim().split("=");
    if (k === name) return decodeURIComponent(rest.join("="));
  }
  return undefined;
}

/** Generates an idempotency key (crypto.randomUUID with a fallback for old browsers). */
export function newIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `${Date.now().toString(16)}-${Math.random().toString(16).slice(2)}-${Math.random().toString(16).slice(2)}`;
}

const AUTH_NO_REFRESH = ["/auth/login", "/auth/register", "/auth/refresh", "/auth/forgot-password", "/auth/reset-password", "/auth/csrf"];

async function toApiError(res: Response): Promise<ApiError> {
  const text = await res.text().catch(() => "");
  let parsed: unknown = null;
  try {
    parsed = text ? JSON.parse(text) : null;
  } catch {
    parsed = null;
  }
  const err = (parsed as { error?: { code?: string; message?: string; fields?: Record<string, string>; request_id?: string } } | null)?.error;
  if (err && typeof err === "object") {
    return new ApiError({
      status: res.status,
      code: err.code || `http_${res.status}`,
      message: err.message || res.statusText || "Request failed",
      fields: err.fields ?? undefined,
      requestId: err.request_id,
    });
  }
  if (res.status === 404 || res.status === 405 || res.status === 501) {
    return new ApiError({
      status: res.status,
      code: "not_implemented",
      message: "This feature is not available on this server yet.",
    });
  }
  if (res.status === 502 || res.status === 503 || res.status === 504) {
    return new ApiError({ status: res.status, code: "api_unreachable", message: "The ServiceSphere API is not reachable right now." });
  }
  return new ApiError({ status: res.status, code: `http_${res.status}`, message: text.slice(0, 200) || res.statusText || "Request failed" });
}

export function createApiClient(deps: ClientDeps = {}) {
  const base = deps.baseUrl ?? API_BASE;
  const doFetch: typeof fetch = (...args) => (deps.fetch ?? globalThis.fetch)(...args);
  const getCookie = deps.getCookie ?? ((n: string) => readCookie(n));
  let refreshing: Promise<boolean> | null = null;
  let csrfFetching: Promise<void> | null = null;

  async function ensureCsrf(): Promise<string | undefined> {
    let token = getCookie(CSRF_COOKIE);
    if (token) return token;
    if (!csrfFetching) {
      csrfFetching = doFetch(`${base}/auth/csrf`, { credentials: "same-origin" })
        .then(() => undefined)
        .catch(() => undefined)
        .finally(() => {
          csrfFetching = null;
        });
    }
    await csrfFetching;
    token = getCookie(CSRF_COOKIE);
    return token;
  }

  async function refresh(): Promise<boolean> {
    if (!refreshing) {
      refreshing = (async () => {
        try {
          const csrf = await ensureCsrf();
          const res = await doFetch(`${base}/auth/refresh`, {
            method: "POST",
            credentials: "same-origin",
            headers: csrf ? { [CSRF_HEADER]: csrf } : {},
          });
          return res.ok;
        } catch {
          return false;
        } finally {
          // allow a later refresh once this one has settled
          setTimeout(() => {
            refreshing = null;
          }, 0);
        }
      })();
    }
    return refreshing;
  }

  async function send(path: string, opts: RequestOptions, isFormData: boolean): Promise<Response> {
    const method = opts.method ?? "GET";
    const headers: Record<string, string> = { Accept: "application/json", ...(opts.headers ?? {}) };
    let body: BodyInit | undefined;
    if (opts.body !== undefined) {
      if (isFormData) {
        body = opts.body as FormData;
      } else {
        headers["Content-Type"] = "application/json";
        body = JSON.stringify(opts.body);
      }
    }
    if (method !== "GET") {
      const csrf = await ensureCsrf();
      if (csrf) headers[CSRF_HEADER] = csrf;
    }
    if (opts.idempotencyKey) headers["Idempotency-Key"] = opts.idempotencyKey;
    return doFetch(`${base}${path}${buildQuery(opts.query)}`, {
      method,
      headers,
      body,
      credentials: "same-origin",
      signal: opts.signal,
    });
  }

  async function raw(path: string, opts: RequestOptions = {}, isFormData = false): Promise<Response> {
    let res = await send(path, opts, isFormData);
    const canRefresh = !opts.noRefresh && !AUTH_NO_REFRESH.some((p) => path.startsWith(p));
    if (res.status === 401 && canRefresh) {
      const ok = await refresh();
      if (ok) {
        res = await send(path, opts, isFormData);
      } else {
        deps.onSessionExpired?.();
      }
    }
    return res;
  }

  async function request<T>(path: string, opts: RequestOptions = {}, isFormData = false): Promise<Envelope<T>> {
    const res = await raw(path, opts, isFormData);
    if (!res.ok) throw await toApiError(res);
    if (res.status === 204) return { data: undefined as T };
    const text = await res.text();
    if (!text) return { data: undefined as T };
    let parsed: unknown;
    try {
      parsed = JSON.parse(text);
    } catch {
      throw new ApiError({ status: res.status, code: "bad_response", message: "The server sent an unreadable response." });
    }
    const env = parsed as { data?: T; meta?: Meta };
    return { data: env.data as T, meta: env.meta };
  }

  return {
    request,
    raw,
    refresh,
    ensureCsrf,
    get: <T>(path: string, query?: Query, opts: Omit<RequestOptions, "method" | "query"> = {}) =>
      request<T>(path, { ...opts, method: "GET", query }),
    post: <T>(path: string, body?: unknown, opts: Omit<RequestOptions, "method" | "body"> = {}) =>
      request<T>(path, { ...opts, method: "POST", body: body ?? {} }),
    put: <T>(path: string, body?: unknown, opts: Omit<RequestOptions, "method" | "body"> = {}) =>
      request<T>(path, { ...opts, method: "PUT", body: body ?? {} }),
    patch: <T>(path: string, body?: unknown, opts: Omit<RequestOptions, "method" | "body"> = {}) =>
      request<T>(path, { ...opts, method: "PATCH", body: body ?? {} }),
    del: <T>(path: string, opts: Omit<RequestOptions, "method"> = {}) => request<T>(path, { ...opts, method: "DELETE" }),
    upload: <T>(path: string, form: FormData, opts: Omit<RequestOptions, "method" | "body"> = {}) =>
      request<T>(path, { ...opts, method: "POST", body: form }, true),
  };
}

export type ApiClient = ReturnType<typeof createApiClient>;

/** Listeners notified when refresh fails (session is gone). */
const expiredListeners = new Set<() => void>();
export function onSessionExpired(fn: () => void): () => void {
  expiredListeners.add(fn);
  return () => expiredListeners.delete(fn);
}

/** Default browser client. */
export const api: ApiClient = createApiClient({
  onSessionExpired: () => expiredListeners.forEach((fn) => fn()),
});
